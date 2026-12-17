package workspace

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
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
		if key == "GIT_TEMPLATE_DIR" {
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

// checkoutBase runs with the mirror lock held. Bases are never reset or
// deleted: on refresh the old checkout is preserved among staged clones.
// This also preserves unexpected edits, stashes, nested repos or Git locks.
func (m Maker) checkoutBase(ctx context.Context, repo, source, stage string) string {
	if !m.checkoutCacheable(ctx, source) {
		return ""
	}
	head, err := m.checkoutGit(ctx, source, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil { // An empty mirror keeps the original clone semantics.
		return ""
	}
	parent := filepath.Join(m.Root, checkoutBaseDir)
	if os.MkdirAll(parent, 0o700) != nil {
		return ""
	}
	base := filepath.Join(parent, MirrorKey(repo))
	if st, err := os.Lstat(base); err == nil {
		if !st.IsDir() {
			return ""
		}
		if actual, err := m.checkoutGit(ctx, base, "rev-parse", "--verify", "HEAD^{commit}"); err == nil && actual == head {
			if m.cleanCheckoutBase(ctx, base) {
				return base
			}
			return "" // Never copy an edited base, even at the right commit.
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return ""
	}
	tmp, err := os.MkdirTemp(stage, "base-")
	if err != nil {
		return ""
	}
	cmd := gitCommand(ctx, "clone", "--quiet", "--", source, tmp)
	cmd.Env = m.gitEnv()
	if cmd.Run() != nil {
		return ""
	}
	actual, err := m.checkoutGit(ctx, tmp, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil || actual != head || !m.cleanCheckoutBase(ctx, tmp) {
		return ""
	}
	if _, err := os.Lstat(base); err == nil {
		// The fresh directory provides a unique name without overwriting
		// any earlier checkout. Neither path is under workspaces/.
		old := tmp + "-previous"
		if renameNoReplace(base, old) != nil {
			return ""
		}
	}
	if renameNoReplace(tmp, base) != nil {
		return ""
	}
	return base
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
