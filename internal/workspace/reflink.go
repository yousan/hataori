package workspace

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

const checkoutBaseDir = "state/workspace-bases"

var reflinkProbes sync.Map

func (m Maker) canReflink(stage string) bool {
	if m.reflinkProbe != nil {
		return m.reflinkProbe(stage)
	}
	st, err := os.Stat(stage)
	if err != nil {
		return false
	}
	dev, ino, ok := identity(st)
	if !ok {
		return false
	}
	// Include the staging directory's identity: a remount/replacement must
	// not inherit a positive result from a different filesystem.
	key := [2]uint64{dev, ino}
	probe, _ := reflinkProbes.LoadOrStore(key, sync.OnceValue(func() bool {
		return probeReflink(stage)
	}))
	return probe.(func() bool)()
}

func probeReflink(stage string) bool {
	dir, err := os.MkdirTemp(stage, "reflink-probe-")
	if err != nil {
		return false
	}
	// This call owns both scratch files; no checkout is ever placed here.
	defer os.RemoveAll(dir)
	source := filepath.Join(dir, "source")
	if os.WriteFile(source, make([]byte, 4096), 0o600) != nil {
		return false
	}
	return copyReflinkFile(filepath.Join(dir, "copy"), source, 0o600) == nil
}

// copyReflinkFile never falls back to a byte copy: unsupported filesystems
// must use the original git clone, and a partial copy must not be published.
func copyReflinkFile(dst, src string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm())
	if err != nil {
		return err
	}
	if err = cloneFileBlocks(out, in); err == nil {
		err = out.Chmod(mode.Perm())
	}
	closeErr := out.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func (m Maker) checkoutGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := gitCommand(ctx, append([]string{"-C", dir}, args...)...)
	cmd.Env = append(m.gitEnv(), "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// checkoutCacheable excludes configured checkout side effects and index
// extensions that are specific to one checkout. Such repositories keep git's
// ordinary path, including running their filters/hooks for each new workspace.
func (m Maker) checkoutCacheable(ctx context.Context, source string) bool {
	for _, entry := range m.gitEnv() {
		key, _, _ := strings.Cut(entry, "=")
		if key == "GIT_TEMPLATE_DIR" || key == "GIT_ATTR_SOURCE" || key == "GIT_CONFIG" {
			return false
		}
	}
	config, err := m.checkoutGit(ctx, source, "config", "--null", "--list")
	if err != nil {
		return false
	}
	for _, entry := range strings.Split(config, "\x00") {
		key, _, _ := strings.Cut(entry, "\n")
		key = strings.ToLower(key)
		if strings.HasPrefix(key, "filter.") || strings.HasPrefix(key, "include") ||
			key == "core.hookspath" || key == "init.templatedir" ||
			key == "core.sparsecheckout" || key == "core.fsmonitor" ||
			key == "core.splitindex" || key == "index.sparse" {
			return false
		}
	}
	return true
}

// checkoutBase runs with the mirror lock held. Obsolete bases use the same
// complete removal proof and trash retention as workspaces. An unprovable
// base is left alone, and subsequent workspaces use ordinary cloning.
func (m Maker) checkoutBase(ctx context.Context, repo, source, stage string) string {
	if !m.checkoutCacheable(ctx, source) {
		return ""
	}
	head, err := m.checkoutGit(ctx, source, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil { // An empty mirror keeps the original clone semantics.
		return ""
	}
	config, err := m.checkoutConfig(ctx, source)
	if err != nil {
		return ""
	}
	parent := filepath.Join(m.Root, checkoutBaseDir)
	if os.MkdirAll(parent, 0o700) != nil {
		return ""
	}
	// Staging, bases and published workspaces must share a device.
	ps, perr := os.Stat(parent)
	ss, serr := os.Stat(stage)
	if perr != nil || serr != nil {
		return ""
	}
	pd, _, pok := identity(ps)
	sd, _, sok := identity(ss)
	if !pok || !sok || pd != sd {
		return ""
	}
	base := filepath.Join(parent, MirrorKey(repo))
	if st, err := os.Lstat(base); err == nil {
		if !st.IsDir() {
			return ""
		}
		actual, headErr := m.checkoutGit(ctx, base, "rev-parse", "--verify", "HEAD^{commit}")
		storedConfig, configErr := m.checkoutGit(ctx, base, "config", "--get", "hataori.baseConfig")
		storedTree, treeErr := m.checkoutGit(ctx, base, "config", "--get", "hataori.baseTree")
		tree, err := checkoutSignature(ctx, base)
		if err != nil || treeErr != nil || tree != storedTree {
			return "" // Also detects changed modes and empty untracked directories.
		}
		if headErr == nil && actual == head && configErr == nil && storedConfig == config {
			if m.checkoutCacheable(ctx, base) && m.cleanCheckoutBase(ctx, base) {
				return base
			}
			return ""
		}
		// Retire before creating another base, so failed proofs cannot
		// accumulate full checkouts on each subsequent attempt.
		if m.BaseRemover == nil {
			return ""
		}
		remover := m.BaseRemover(m)
		if remover.Maker.Root != m.Root || remover.retireCheckoutBase(ctx, repo, base) != nil {
			return ""
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return ""
	}
	tmp, err := os.MkdirTemp(stage, "base-")
	if err != nil {
		return ""
	}
	// No placement callback exposes a base under construction. Only this
	// call's temporary clone is removed; a published base has been renamed.
	defer os.RemoveAll(tmp)
	cmd := gitCommand(ctx, "clone", "--quiet", "--no-checkout", "--", source, tmp)
	cmd.Env = m.gitEnv()
	if cmd.Run() != nil {
		return ""
	}
	// A Git installation may have active default template hooks without
	// naming a template directory in configuration. Inspect before checkout.
	if checkoutHasHooks(tmp) || !m.checkoutCacheable(ctx, tmp) {
		return ""
	}
	if _, err := m.checkoutGit(ctx, tmp, "checkout", "--quiet", "--force"); err != nil {
		return ""
	}
	actual, err := m.checkoutGit(ctx, tmp, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil || actual != head || !m.cleanCheckoutBase(ctx, tmp) {
		return ""
	}
	// Removal must prove the original remote has the objects independently,
	// rather than treating the instance's own mirror as their backup.
	if _, err := m.checkoutGit(ctx, tmp, "remote", "set-url", "origin", repo); err != nil {
		return ""
	}
	tree, err := checkoutSignature(ctx, tmp)
	if err != nil {
		return ""
	}
	for key, value := range map[string]string{"hataori.baseConfig": config, "hataori.baseTree": tree} {
		if _, err := m.checkoutGit(ctx, tmp, "config", "--local", key, value); err != nil {
			return ""
		}
	}
	if renameNoReplace(tmp, base) != nil {
		return ""
	}
	return base
}

func (r Remover) retireCheckoutBase(ctx context.Context, repo, base string) error {
	root, err := filepath.EvalSymlinks(r.Maker.Root)
	if err != nil {
		return err
	}
	parent := filepath.Join(root, checkoutBaseDir)
	physical, err := filepath.EvalSymlinks(parent)
	if err != nil || physical != parent {
		return errors.New("checkout base parent changed")
	}
	abs, err := filepath.Abs(base)
	if err != nil || abs != filepath.Join(parent, MirrorKey(repo)) {
		return errors.New("invalid checkout base location")
	}
	st, err := os.Lstat(abs)
	if err != nil || !st.IsDir() {
		return errors.New("checkout base replaced")
	}
	_, err = r.removeToTrash(ctx, abs, root)
	return err
}

// Git config values alone miss edits to global/system attributes. Hash their
// actual contents too; older Git versions without these variables safely fall
// back to ordinary cloning.
func (m Maker) checkoutConfig(ctx context.Context, source string) (string, error) {
	config, err := m.checkoutGit(ctx, source, "config", "--null", "--list")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	// Mirror maintenance adds these after the initial bare clone. Neither
	// setting affects checkout bytes; including them would rebuild a matching
	// base on its second use.
	for _, entry := range strings.Split(config, "\x00") {
		key, _, _ := strings.Cut(entry, "\n")
		if key != "gc.pruneexpire" && key != "transfer.hiderefs" {
			fmt.Fprintf(h, "%q", entry)
		}
	}
	env := m.gitEnv()
	slices.Sort(env)
	fmt.Fprintf(h, "%q", env)
	for _, variable := range []string{"GIT_ATTR_GLOBAL", "GIT_ATTR_SYSTEM"} {
		path, err := m.checkoutGit(ctx, source, "var", variable)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%q", path)
		if path == "" {
			continue
		}
		// Relative attributes resolve against each checkout, not the daemon.
		// Keep their path-dependent semantics on the ordinary clone route.
		if !filepath.IsAbs(path) {
			return "", errors.New("relative checkout attributes")
		}
		data, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		fmt.Fprintf(h, "%q %t", data, err == nil)
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

// A base is private, but a clean git status alone does not prove it is the
// original checkout: Git ignores permission bits and empty directories.
func checkoutSignature(ctx context.Context, base string) (string, error) {
	h := sha256.New()
	err := filepath.WalkDir(base, func(path string, entry fs.DirEntry, walkErr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(base, path)
		if err != nil || rel == "." {
			return err
		}
		if rel == ".git" {
			return filepath.SkipDir
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%q %v %d ", rel, info.Mode(), info.Size())
		if entry.Type()&os.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			fmt.Fprintf(h, "%q", link)
			return err
		}
		if info.IsDir() {
			return nil
		}
		if !info.Mode().IsRegular() {
			return errors.New("unsupported base file")
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		_, err = io.Copy(h, f)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		return closeErr
	})
	if err != nil {
		return "", err
	}
	index, err := os.ReadFile(filepath.Join(base, ".git", "index"))
	if err != nil {
		return "", err
	}
	h.Write(index)
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (m Maker) cleanCheckoutBase(ctx context.Context, base string) bool {
	status, err := m.checkoutGit(ctx, base, "status", "--porcelain", "--untracked-files=all", "--ignored")
	if err != nil || status != "" {
		return false
	}
	files, err := m.checkoutGit(ctx, base, "ls-files", "-v", "-z")
	if err != nil {
		return false
	}
	for _, file := range strings.Split(files, "\x00") {
		if file != "" && !strings.HasPrefix(file, "H ") {
			return false // Skip-worktree/assume-unchanged must not hide edits.
		}
	}
	return true
}

// copyCheckout checks the actual clone's HEAD, not just the mirror's HEAD.
// A stale base uses a normal checkout before any files have been copied.
func (m Maker) copyCheckout(ctx context.Context, base, dst string) (bool, error) {
	want, err := m.checkoutGit(ctx, dst, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return false, nil
	}
	actual, err := m.checkoutGit(ctx, base, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil || actual != want {
		return false, nil
	}
	fromMetadata, ferr := m.checkoutMetadata(ctx, base)
	toMetadata, terr := m.checkoutMetadata(ctx, dst)
	if ferr != nil || terr != nil || fromMetadata != toMetadata {
		return false, nil
	}
	// A daemon restarted with a different umask must not inherit old modes.
	// Git creates these paths using the current clone's creation permissions.
	for _, rel := range []string{".git", ".git/config"} {
		from, ferr := os.Stat(filepath.Join(base, rel))
		to, terr := os.Stat(filepath.Join(dst, rel))
		if ferr != nil || terr != nil || from.Mode().Perm() != to.Mode().Perm() {
			return false, nil
		}
	}
	copyFile := m.reflinkCopy
	if copyFile == nil {
		copyFile = copyReflinkFile
	}
	err = filepath.WalkDir(base, func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(base, path)
		if err != nil || rel == "." {
			return err
		}
		if rel == ".git" {
			return filepath.SkipDir
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		switch {
		case entry.IsDir():
			return os.Mkdir(target, info.Mode().Perm())
		case entry.Type()&os.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			return copyFile(target, path, info.Mode())
		default:
			return errors.New("unsupported checkout file")
		}
	})
	if err != nil {
		return false, err
	}
	if err := copyFile(filepath.Join(dst, ".git", "index"), filepath.Join(base, ".git", "index"), 0o600); err != nil {
		return false, err
	}
	// Cached stat data belongs to the base's inodes, not the new files.
	_, err = m.checkoutGit(ctx, dst, "update-index", "--refresh")
	return err == nil, err
}

// finishCheckout falls back only before a copy begins. A partial copy is an
// error, left in staging rather than mixed with a subsequent Git checkout.
func (m Maker) finishCheckout(ctx context.Context, base, dst string) error {
	copied, err := m.copyCheckout(ctx, base, dst)
	if err != nil || copied {
		return err
	}
	_, err = m.checkoutGit(ctx, dst, "checkout", "--quiet", "--force")
	return err
}

// Only these hooks run while populating/refreshing a checkout. An unreadable
// hook is treated as active, so Git retains responsibility on its normal path.
func checkoutHasHooks(dir string) bool {
	for _, hook := range []string{"post-checkout", "post-index-change"} {
		st, err := os.Stat(filepath.Join(dir, ".git", "hooks", hook))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || st.Mode().Perm()&0o111 != 0 {
			return true
		}
	}
	return false
}

// Templates can also supply local checkout settings and info/attributes.
// Compare what each clone actually received before sharing checkout bytes.
func (m Maker) checkoutMetadata(ctx context.Context, dir string) (string, error) {
	config, err := m.checkoutGit(ctx, dir, "config", "--null", "--list")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	for _, entry := range strings.Split(config, "\x00") {
		key, _, _ := strings.Cut(entry, "\n")
		if key == "remote.origin.url" || key == "hataori.baseconfig" || key == "hataori.basetree" {
			continue
		}
		fmt.Fprintf(h, "%q", entry)
	}
	data, err := os.ReadFile(filepath.Join(dir, ".git", "info", "attributes"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	fmt.Fprintf(h, "%q %t", data, err == nil)
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
