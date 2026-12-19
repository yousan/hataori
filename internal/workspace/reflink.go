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
	"time"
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

// ForceReflink returns m with the reflink probe answering yes and copy used in
// place of the file system's clone, so tests in other packages reach checkout
// bases on any file system. Production code never calls it.
func (m Maker) ForceReflink(copy func(dst, src string, mode os.FileMode) error) Maker {
	m.reflinkProbe = func(string) bool { return true }
	m.reflinkCopy = copy
	return m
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

func (m Maker) checkoutGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := gitCommand(ctx, append([]string{"-C", dir}, args...)...)
	cmd.Env = append(m.gitEnv(), "GIT_OPTIONAL_LOCKS=0")
	out, err := cmd.Output()
	return strings.TrimSuffix(string(out), "\n"), err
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

// maxCheckoutBases bounds the checkouts kept per mirror: the current one and
// one that is waiting to be retired. When both are taken, new workspaces use
// ordinary cloning rather than adding another full checkout.
const maxCheckoutBases = 3

// retiringPrefix marks a base that new workspaces no longer use. Only the
// daemon's retirement pass touches it, and only through the removal proof.
const retiringPrefix = "retiring-"

func (m Maker) logBase(msg string, args ...any) {
	if m.Log != nil {
		m.Log.Info("checkout base: "+msg, args...)
	}
}

// checkoutBase runs with the mirror lock held. Each base lives at a path made
// from its mirror, start commit and checkout configuration, so a new commit
// gets a new base next to the old one instead of waiting for the old one to be
// proven removable. Obsolete bases are retired later, outside workspace
// creation, by RetireBases. A base that cannot be used or built leaves the
// ordinary clone path.
func (m Maker) checkoutBase(ctx context.Context, repo, source, stage string) string {
	if !m.checkoutCacheable(ctx, source) {
		return ""
	}
	head, err := m.checkoutGit(ctx, source, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil || len(head) < 16 { // An empty mirror keeps the original clone semantics.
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
	key := MirrorKey(repo)
	base := filepath.Join(parent, key+"-"+head[:16]+"-"+config[:16])
	if st, err := os.Lstat(base); err == nil {
		if !st.IsDir() {
			return ""
		}
		if m.reusableCheckoutBase(ctx, base, head, config) {
			return base
		}
		m.logBase("existing base not reusable; using an ordinary clone", "base", filepath.Base(base))
		return ""
	} else if !errors.Is(err, os.ErrNotExist) {
		return ""
	}
	if checkoutBaseCount(parent, key) >= maxCheckoutBases {
		m.logBase("too many bases for this mirror; using an ordinary clone", "key", key)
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

// reusableCheckoutBase checks the cheap facts first and reads the whole tree
// only for a base that would actually be copied.
func (m Maker) reusableCheckoutBase(ctx context.Context, base, head, config string) bool {
	actual, err := m.checkoutGit(ctx, base, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil || actual != head {
		return false
	}
	storedConfig, err := m.checkoutGit(ctx, base, "config", "--get", "hataori.baseConfig")
	if err != nil || storedConfig != config {
		return false
	}
	storedTree, err := m.checkoutGit(ctx, base, "config", "--get", "hataori.baseTree")
	if err != nil || !m.checkoutCacheable(ctx, base) {
		return false
	}
	tree, err := checkoutSignature(ctx, base) // Also detects changed modes and empty untracked directories.
	if err != nil || tree != storedTree {
		return false
	}
	return m.cleanCheckoutBase(ctx, base)
}

// checkoutBaseCount counts the bases of one mirror, including those waiting
// for retirement.
func checkoutBaseCount(parent, key string) int {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return maxCheckoutBases
	}
	n := 0
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), key+"-") || strings.HasPrefix(e.Name(), retiringPrefix+key+"-") {
			n++
		}
	}
	return n
}

// RetireBases moves checkout bases that new workspaces no longer use into
// trash, through the complete removal proof. Per mirror the newest base stays.
// Older ones are first renamed out of the creation path while the mirror lock
// is held for an instant, so a creation never waits for a proof and never
// copies from a base being removed; the proof then runs without the lock. A
// base that cannot be proven stays where it is, as a retiring entry, and is
// tried again on the next pass. It returns the names it retired.
func (r Remover) RetireBases(ctx context.Context) ([]string, error) {
	root, err := filepath.EvalSymlinks(r.Maker.Root)
	if err != nil {
		return nil, fmt.Errorf("workspace: retire bases: %w", err)
	}
	parent := filepath.Join(root, checkoutBaseDir)
	physical, err := filepath.EvalSymlinks(parent)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil || physical != parent {
		return nil, errors.New("workspace: retire bases: checkout base parent changed")
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		return nil, fmt.Errorf("workspace: retire bases: %w", err)
	}
	type candidate struct {
		name string
		mod  time.Time
	}
	byKey := map[string][]candidate{}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, retiringPrefix) || len(name) < 65 || name[64] != '-' || !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		byKey[name[:64]] = append(byKey[name[:64]], candidate{name, info.ModTime()})
	}
	var errs []error
	for key, bases := range byKey {
		if len(bases) < 2 {
			continue
		}
		slices.SortFunc(bases, func(a, b candidate) int {
			if c := a.mod.Compare(b.mod); c != 0 {
				return c
			}
			return strings.Compare(a.name, b.name)
		})
		lockCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		lock, err := lockMirrorKey(lockCtx, filepath.Join(r.Maker.Root, "state", "mirrors-tmp"), key)
		cancel()
		if err != nil {
			errs = append(errs, fmt.Errorf("mirror %s busy: %w", key, err))
			continue
		}
		for _, b := range bases[:len(bases)-1] {
			from := filepath.Join(parent, b.name)
			if err := renameNoReplace(from, filepath.Join(parent, retiringPrefix+b.name)); err != nil {
				errs = append(errs, fmt.Errorf("retire %s: %w", b.name, err))
			}
		}
		unlockMirror(lock)
	}
	entries, err = os.ReadDir(parent)
	if err != nil {
		return nil, errors.Join(append(errs, err)...)
	}
	var retired []string
	for _, e := range entries {
		name := e.Name()
		if !strings.HasPrefix(name, retiringPrefix) || !e.IsDir() {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		if _, err := r.removeToTrash(ctx, filepath.Join(parent, name), root); err != nil {
			errs = append(errs, fmt.Errorf("base %s kept: %w", name, err))
			continue
		}
		retired = append(retired, name)
	}
	return retired, errors.Join(errs...)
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
