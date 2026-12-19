package workspace

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"index/suffixarray"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
)

// TrashDir is where removed workspaces go, relative to the instance root.
const TrashDir = "trash"

// scratchDir holds a check's own files, the scratch repositories it fetches
// into above all, relative to the instance root.
const scratchDir = "state/removal"

// trashStamp starts the name of every entry the removal puts in trash: the
// time it was moved there. The purge deletes nothing else.
const trashStamp = "20060102T150405Z"

// DefaultCheckTimeout bounds one removal check when Remover.Timeout is 0.
const DefaultCheckTimeout = 2 * time.Minute

// Reason says why a workspace may not be removed.
type Reason string

// The reasons a removal is refused.
const (
	NotWorkspace  Reason = "not a workspace"
	Unreadable    Reason = "unreadable directory"
	GitError      Reason = "git error"
	Timeout       Reason = "timeout"
	Modified      Reason = "modified file"
	Staged        Reason = "staged file"
	Untracked     Reason = "untracked file"
	Hidden        Reason = "file hidden from git status"
	Ignored       Reason = "ignored file not listed as disposable"
	Worktree      Reason = "linked worktree"
	UnpushedRef   Reason = "unpushed commit on a branch"
	DetachedHEAD  Reason = "unpushed commit at a detached HEAD"
	Stash         Reason = "stash"
	RemoteGone    Reason = "commit the remote no longer has"
	OtherRef      Reason = "unpushed commit on a ref"
	ReflogOnly    Reason = "commit only in a reflog"
	OtherObject   Reason = "unpushed tag, tree or blob"
	Stopped       Reason = "stopped rebase, am, cherry-pick or revert"
	RemoteIsLocal Reason = "remote is another workspace"
	RemoteInRoot  Reason = "remote under a hataori root"
	// RemoteUnresolved is a local remote address that cannot be resolved
	// the way git resolves it.
	RemoteUnresolved Reason = "local remote address that cannot be resolved"
	InUse            Reason = "process using the directory"
	UnknownUse       Reason = "cannot tell whether a process uses the directory"
)

// Refusal is why a workspace may not be removed. Every error Check and
// Remove return is a *Refusal.
type Refusal struct {
	Reason Reason
	// Repo is where it was found, relative to the workspace: "" for the
	// workspace's own repository, else a submodule, a nested repository or
	// the git directory of a submodule with no checkout.
	Repo string
	// Kind names what Repo is: "", "submodule", "nested repository",
	// "nested bare repository" or "submodule without checkout".
	Kind   string
	Detail string
}

func (r *Refusal) Error() string {
	s := "workspace: removal refused: " + string(r.Reason)
	if r.Repo != "" {
		s += " in " + r.Kind + " " + r.Repo
	}
	if r.Detail != "" {
		s += ": " + r.Detail
	}
	return s
}

// RemovalRefused returns the parts of r, for the core's removal_refused
// event (core.RemovalRefusal).
func (r *Refusal) RemovalRefused() (reason, repo, kind, detail string) {
	return string(r.Reason), r.Repo, r.Kind, r.Detail
}

var _ core.RemovalRefusal = (*Refusal)(nil)
var _ core.Remover = Remover{}

// Remover removes workspaces of one instance: it proves that a workspace
// holds nothing that exists nowhere else (design, section 4.6), moves a
// proven one into trash/, and purges trash/. It is the only code in
// hataori that deletes user data.
type Remover struct {
	// Maker gives the instance root and the daemon's environment.
	Maker Maker
	// Disposable lists the patterns of ignored files that are not work
	// (the config's cleanup.disposable). A pattern without a slash matches
	// any path segment; one with a slash matches the path from the top of
	// the repository, or a leading part of it. Both use path.Match.
	Disposable []string
	// UnreadableIgnore names Linux commands that the operator guarantees
	// never work in workspaces. It applies only to unreadable own-user files.
	UnreadableIgnore []string
	// OtherRoots are the other hataori roots on this host. A remote under
	// any of them, or under Maker.Root, does not count.
	OtherRoots []string
	// AuthorizeProof optionally requires operator-classified independence for
	// every proof URL, including nested repositories and effective rewrites.
	// It is nil for existing local cleanup; workers require it.
	AuthorizeProof func(context.Context, string, string) error
	// Retention is how long an entry stays in trash before the purge
	// deletes it. The purge refuses to run with zero.
	Retention time.Duration
	// Timeout bounds one check, every git and lsof run included; zero
	// means DefaultCheckTimeout. It has to cover fetching the full history
	// of every ref of every remote into an empty repository (section 4.6).
	Timeout time.Duration
	// Now is the clock; time.Now when nil.
	Now func() time.Time

	// objectLimit replaces objectEntryLimit when not 0, for tests.
	objectLimit int
	// inProcessCheck, when set, is called in the process check with the
	// instance's lock held, for tests.
	inProcessCheck func()
}

func (r Remover) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// Remove checks the workspace at dir and, when nothing in it would be
// lost, renames it into trash/ inside the instance root and returns where
// it went. The rename never replaces anything and never crosses file
// systems. Nothing else changes.
func (r Remover) Remove(ctx context.Context, dir string) (string, error) {
	abs, root, err := r.place(dir)
	if err != nil {
		return "", err
	}
	return r.removeToTrash(ctx, abs, root)
}

// removeToTrash shares the complete proof and identity checks between user
// workspaces and the private checkout cache. Callers validate the location.
func (r Remover) removeToTrash(ctx context.Context, abs, root string) (string, error) {
	before, err := os.Lstat(abs)
	if err != nil {
		return "", &Refusal{Reason: NotWorkspace, Detail: err.Error()}
	}
	// The process check's lock is held until the workspace is in trash: the
	// files this instance holds open in it while it is checked, or that it
	// moves, are not seen by another removal's process check.
	release, err := r.check(ctx, abs, root, true)
	if err != nil {
		return "", err
	}
	defer release()
	trash, err := realDir(filepath.Join(root, TrashDir), true)
	if err != nil {
		return "", &Refusal{Reason: NotWorkspace, Detail: err.Error()}
	}
	// The directory checked is the one renamed: one put in its place
	// meanwhile is refused. What changes inside it after the check is
	// still in trash for the retention.
	after, err := os.Lstat(abs)
	if err != nil || !os.SameFile(before, after) {
		return "", &Refusal{Reason: NotWorkspace, Detail: abs + " was replaced during the check"}
	}
	var b [4]byte
	rand.Read(b[:])
	name := r.now().UTC().Format(trashStamp) + "-" + hex.EncodeToString(b[:]) + "-" + Segment(filepath.Base(abs))
	// First under a name the purge never takes: a directory that turns out
	// not to be the checked one and cannot be put back stays there.
	pending := filepath.Join(trash, pendingPrefix+name)
	if err := renameNoReplace(abs, pending); err != nil {
		return "", &Refusal{Reason: NotWorkspace, Detail: "rename into trash: " + err.Error()}
	}
	// A directory swapped in between the last look and the rename is put
	// back where it was.
	if moved, err := os.Lstat(pending); err != nil || !os.SameFile(before, moved) {
		if err := renameNoReplace(pending, abs); err != nil {
			return "", &Refusal{Reason: NotWorkspace, Detail: abs + " was replaced during the removal and is left at " + pending}
		}
		return "", &Refusal{Reason: NotWorkspace, Detail: abs + " was replaced during the removal"}
	}
	to := filepath.Join(trash, name)
	if err := renameNoReplace(pending, to); err != nil {
		return "", &Refusal{Reason: NotWorkspace, Detail: "the workspace is at " + pending + ": " + err.Error()}
	}
	return to, nil
}

// pendingPrefix starts the name of a workspace on its way into trash.
const pendingPrefix = "pending-"

// realDir returns dir when it is a directory itself, not a link to one,
// making it first when make is set.
func realDir(dir string, make bool) (string, error) {
	if make {
		if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	}
	return dir, nil
}

// trashPrefix is the start of the names Remove gives: the time and eight
// hex digits.
var trashPrefix = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z-[0-9a-f]{8}-`)

// trashName reports whether name is one Remove gives: trashPrefix, then
// what Segment writes for the base name of a directory.
func trashName(name string) bool {
	loc := trashPrefix.FindStringIndex(name)
	return loc != nil && segmentWritten(name[loc[1]:])
}

// segmentWritten reports whether Segment returns s for a base name: at
// most 255 bytes, none of them NUL or '/', and not empty, "." or "..". A
// segment of at most maxSegment bytes is the one its unescaped bytes give.
// A longer one was cut: the first 40 bytes of what Segment wrote, which
// may end inside an escape, "%" and 24 hex digits of a hash.
func segmentWritten(s string) bool {
	if raw, ok := unescapeSegment(s); ok && baseName(raw) && Segment(raw) == s {
		return true
	}
	const cut = 40
	if len(s) != cut+1+24 || s[cut] != '%' || !lowerHex(s[cut+1:]) {
		return false
	}
	p := s[:cut]
	if strings.Contains(p, "%2E") {
		// Only dots, all escaped: the input is one of these, so its hash
		// is known. A name has at most 255 bytes.
		for n := maxSegment/3 + 1; n <= 255; n++ {
			if Segment(strings.Repeat(".", n)) == s {
				return true
			}
		}
		return false
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		if c != '%' {
			if !segmentKeeps(c) {
				return false
			}
			continue
		}
		rest := p[i+1:]
		if len(rest) < 2 { // an escape the cut ends inside
			return len(rest) == 0 || upperHex(rest[0])
		}
		b, err := strconv.ParseUint(rest[:2], 16, 8)
		if err != nil || !upperHex(rest[0]) || !upperHex(rest[1]) || segmentKeeps(byte(b)) || b == 0 || b == '/' {
			return false
		}
		i += 2
	}
	return true
}

// baseName reports whether s can be the base name of a directory.
func baseName(s string) bool {
	return s != "" && s != "." && s != ".." && len(s) <= 255 && !strings.ContainsAny(s, "\x00/")
}

// unescapeSegment undoes Segment's %XX escapes.
func unescapeSegment(s string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			b.WriteByte(s[i])
			continue
		}
		if i+3 > len(s) || !upperHex(s[i+1]) || !upperHex(s[i+2]) {
			return "", false
		}
		v, err := strconv.ParseUint(s[i+1:i+3], 16, 8)
		if err != nil {
			return "", false
		}
		b.WriteByte(byte(v))
		i += 2
	}
	return b.String(), true
}

func upperHex(c byte) bool { return c >= '0' && c <= '9' || c >= 'A' && c <= 'F' }

// trashMu keeps a Restore from taking an entry out of trash/ while the
// purge deletes it, which would put a half-deleted directory back.
var trashMu sync.Mutex

var _ core.Restorer = Remover{}

// Restore takes the workspace that Remove moved to entry back to dir, the
// place it was removed from, for a reopen (design, section 5.1). It is a
// rename that never replaces anything: a dir that exists in any form is
// refused and left as it is, and so is a dir outside the instance's
// workspaces directory. entry must be one Remove made, directly in
// <root>/trash/; one that is not there any more, as after the purge,
// returns an error that wraps fs.ErrNotExist, and nothing changes. It
// waits for a purge that runs, and the purge for it.
func (r Remover) Restore(ctx context.Context, entry, dir string, placed func(core.Placement) error) error {
	trashMu.Lock()
	defer trashMu.Unlock()
	if r.Maker.Root == "" {
		return errors.New("workspace: restore: no instance root")
	}
	root, err := filepath.EvalSymlinks(r.Maker.Root)
	if err != nil {
		return fmt.Errorf("workspace: restore: %w", err)
	}
	trash, err := realDir(filepath.Join(root, TrashDir), false)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("workspace: restore: no trash directory: %w", fs.ErrNotExist)
	}
	if err != nil {
		return fmt.Errorf("workspace: restore: %w", err)
	}
	entry = filepath.Clean(entry)
	if filepath.Dir(entry) != trash || !trashName(filepath.Base(entry)) {
		return fmt.Errorf("workspace: restore: %s is not an entry the removal made in %s", entry, trash)
	}
	before, err := os.Lstat(entry)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("workspace: restore: %s is no longer in trash: %w", entry, fs.ErrNotExist)
	}
	if err != nil {
		return fmt.Errorf("workspace: restore: %w", err)
	}
	if !before.IsDir() {
		return fmt.Errorf("workspace: restore: %s is not a directory", entry)
	}
	target, err := r.placeBack(root, dir)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if placed != nil {
		// A rename keeps them: they identify the workspace at its place.
		dev, ino, ok := identity(before)
		if !ok {
			return fmt.Errorf("workspace: restore: %s has no device and inode", entry)
		}
		if err := placed(core.Placement{Dir: dir, Dev: dev, Inode: ino}); err != nil {
			return fmt.Errorf("workspace: restore: %w (the entry stays in trash)", err)
		}
	}
	// The parent looked at is the one renamed into: one that became a
	// link meanwhile is refused.
	if p, err := filepath.EvalSymlinks(filepath.Dir(target)); err != nil || p != filepath.Dir(target) {
		return fmt.Errorf("workspace: restore: %s changed during the restore", filepath.Dir(target))
	}
	if err := renameNoReplace(entry, target); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: %s", ErrExists, target)
		}
		return fmt.Errorf("workspace: restore: %w", err)
	}
	if after, err := os.Lstat(target); err != nil || !os.SameFile(before, after) {
		// Renamed, so the entry was the directory looked at; what is at
		// target now is not, and is left as it is.
		return fmt.Errorf("workspace: restore: %s was replaced during the restore", target)
	}
	return nil
}

// Trashed returns the entry in trash of the workspace of thread that was at
// dir, found by its name, or "" when there is none. Only a workspace at
// Path, named by the thread's number, is looked for: no other thread's
// entry has that name. More than one is an error: which one is it cannot be
// told.
func (r Remover) Trashed(thread control.ThreadID, dir string) (string, error) {
	if filepath.Clean(dir) != filepath.Clean(Path(r.Maker.Root, thread)) {
		return "", nil
	}
	root, err := filepath.EvalSymlinks(r.Maker.Root)
	if err != nil {
		return "", fmt.Errorf("workspace: %w", err)
	}
	trash, err := realDir(filepath.Join(root, TrashDir), false)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("workspace: %w", err)
	}
	entries, err := os.ReadDir(trash)
	if err != nil {
		return "", fmt.Errorf("workspace: %w", err)
	}
	found := ""
	for _, e := range entries {
		name := e.Name()
		loc := trashPrefix.FindStringIndex(name)
		if loc == nil || !trashName(name) || name[loc[1]:] != Segment(filepath.Base(dir)) {
			continue
		}
		if found != "" {
			return "", fmt.Errorf("workspace: %s and %s are both of thread %d", filepath.Base(found), name, thread)
		}
		found = filepath.Join(trash, name)
	}
	return found, nil
}

// Remake makes the workspace of thread again at dir, its place, with a new
// clone of repo, for a reopen of a thread whose workspace is gone (design,
// section 5.1). A dir that exists in any form is refused and left as it
// is, also one that appears during the clone, and so is a dir outside the
// instance's workspaces directory.
func (r Remover) Remake(ctx context.Context, thread control.ThreadID, repo, dir string, placed func(core.Placement) error) error {
	if r.Maker.Root == "" {
		return errors.New("workspace: remake: no instance root")
	}
	if thread <= 0 {
		return fmt.Errorf("workspace: no thread %d", thread)
	}
	root, err := filepath.EvalSymlinks(r.Maker.Root)
	if err != nil {
		return fmt.Errorf("workspace: remake: %w", err)
	}
	target, err := r.placeBack(root, dir)
	if err != nil {
		return err
	}
	var at func(core.Placement) error
	if placed != nil {
		// Named by dir, as the thread records it, not by its resolved path.
		at = func(p core.Placement) error { p.Dir = dir; return placed(p) }
	}
	_, err = r.Maker.cloneTo(ctx, repo, target, at)
	return err
}

// placeBack returns where dir is, its parent resolved, made when it is
// not there: strictly inside the instance's workspaces directory, and not
// there in any form.
func (r Remover) placeBack(root, dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("workspace: %w", err)
	}
	ws := filepath.Join(root, Dir)
	// The parent is made only inside the workspaces directory, as a clone
	// makes it, and resolved before it is compared.
	parent := filepath.Dir(abs)
	if p, err := filepath.EvalSymlinks(parent); err == nil {
		parent = p
	} else if errors.Is(err, fs.ErrNotExist) {
		rel, ok := below(r.Maker.Root, parent)
		real := filepath.Join(root, rel)
		if !ok || !within(real, ws) && real != ws {
			return "", fmt.Errorf("workspace: %s is not inside the instance's workspaces directory", dir)
		}
		if err := mkdirNoFollow(ws, real); err != nil {
			return "", err
		}
		if parent, err = filepath.EvalSymlinks(real); err != nil {
			return "", fmt.Errorf("workspace: %w", err)
		}
	} else {
		return "", fmt.Errorf("workspace: %w", err)
	}
	target := filepath.Join(parent, filepath.Base(abs))
	if !within(target, ws) {
		return "", fmt.Errorf("workspace: %s is not inside the instance's workspaces directory", dir)
	}
	if _, err := os.Lstat(target); err == nil {
		return "", fmt.Errorf("%w: %s", ErrExists, target)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("workspace: %w", err)
	}
	return target, nil
}

// mkdirNoFollow makes dir and the directories between ws and it, one at a
// time, refusing any that is a link or no directory: nothing is made
// outside ws through a link.
func mkdirNoFollow(ws, dir string) error {
	rel, err := filepath.Rel(ws, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("workspace: %s is not inside %s", dir, ws)
	}
	p := ws
	for _, part := range append([]string{""}, strings.Split(rel, string(filepath.Separator))...) {
		if part != "" && part != "." {
			p = filepath.Join(p, part)
		}
		st, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			if err := os.Mkdir(p, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
				return fmt.Errorf("workspace: %w", err)
			}
			st, err = os.Lstat(p)
		}
		if err != nil {
			return fmt.Errorf("workspace: %w", err)
		}
		if !st.IsDir() {
			return fmt.Errorf("workspace: %s is not a directory", p)
		}
	}
	return nil
}

// below returns p relative to base, and whether p is base or below it.
func below(base, p string) (string, bool) {
	abs, err := filepath.Abs(base)
	if err != nil {
		return "", false
	}
	rel, err := filepath.Rel(abs, p)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return rel, true
}

// Purge deletes the entries of trash/ that were moved there longer than
// Retention ago, by the time in their names, and returns them. An entry
// whose name the removal did not make is left alone. An entry that cannot
// be deleted is named in the error, and the others are still deleted.
func (r Remover) Purge() ([]string, error) {
	if r.Retention <= 0 {
		return nil, errors.New("workspace: purge: no retention set")
	}
	trashMu.Lock()
	defer trashMu.Unlock()
	root, err := filepath.EvalSymlinks(r.Maker.Root)
	if err != nil {
		return nil, fmt.Errorf("workspace: purge: %w", err)
	}
	trash, err := realDir(filepath.Join(root, TrashDir), false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("workspace: purge: %w", err)
	}
	// Everything below goes through the directory opened here, which a
	// later swap of the path does not change, and never out of it.
	seen, err := os.Lstat(trash)
	if err != nil {
		return nil, fmt.Errorf("workspace: purge: %w", err)
	}
	tr, err := os.OpenRoot(trash)
	if err != nil {
		return nil, fmt.Errorf("workspace: purge: %w", err)
	}
	defer tr.Close()
	if opened, err := tr.Stat("."); err != nil || !os.SameFile(seen, opened) {
		return nil, fmt.Errorf("workspace: purge: %s changed while it was opened", trash)
	}
	dir, err := tr.Open(".")
	if err != nil {
		return nil, fmt.Errorf("workspace: purge: %w", err)
	}
	entries, err := dir.ReadDir(-1)
	dir.Close()
	if err != nil {
		return nil, fmt.Errorf("workspace: purge: %w", err)
	}
	now := r.now()
	var (
		purged []string
		failed []error
	)
	for _, e := range entries {
		name := e.Name()
		if !trashName(name) {
			continue
		}
		// The name has the time in whole seconds, rounded down: the entry
		// may have been moved up to a second later.
		moved, err := time.Parse(trashStamp, name[:len(trashStamp)])
		if err != nil || now.Sub(moved.Add(time.Second)) <= r.Retention {
			continue
		}
		p := filepath.Join(trash, name)
		// One that cannot be deleted does not keep the others from it.
		if err := tr.RemoveAll(name); err != nil {
			failed = append(failed, fmt.Errorf("workspace: purge: %s: %w", p, err))
			continue
		}
		purged = append(purged, p)
	}
	return purged, errors.Join(failed...)
}

// Check answers whether the workspace at dir may be removed: nil when
// every step of section 4.6 is proven at this moment, else a *Refusal
// naming the first step that is not. A step that cannot be answered
// refuses. It changes nothing in dir.
func (r Remover) Check(ctx context.Context, dir string) error {
	abs, root, err := r.place(dir)
	if err != nil {
		return err
	}
	_, err = r.check(ctx, abs, root, false)
	return err
}

// check checks the workspace abs of the instance root. With keep set and no
// error, the instance's process-check lock is still held when it returns,
// until release is called; release is never nil.
func (r Remover) check(ctx context.Context, abs, root string, keep bool) (release func(), err error) {
	timeout := r.Timeout
	if timeout == 0 {
		timeout = DefaultCheckTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c := &checker{r: r, ctx: ctx, top: abs, root: root, keep: keep}
	err = c.run()
	if c.noTree != "" {
		os.Remove(c.noTree)
	}
	release = func() {}
	if c.unlock != nil {
		if err == nil {
			release = c.unlock
		} else {
			c.unlock()
		}
	}
	if err == nil {
		return release, nil
	}
	return release, r.refusal(ctx, c, err, timeout)
}

// refusal is the error a check that failed with err returns.
func (r Remover) refusal(ctx context.Context, c *checker, err error, timeout time.Duration) error {
	if ctx.Err() != nil {
		ref := &Refusal{Reason: Timeout, Detail: ctx.Err().Error()}
		// A slow remote is told apart from a stuck local step.
		if f := c.fetching; f != nil {
			ref.Repo, ref.Kind = f.Repo, f.Kind
			ref.Detail = f.Detail + ": " + ref.Detail + "; the check's limit is " + timeout.String()
		}
		return ref
	}
	var ref *Refusal
	if errors.As(err, &ref) {
		return ref
	}
	return &Refusal{Reason: GitError, Detail: err.Error()}
}

// place resolves dir and the root, and refuses a dir that is not a
// directory strictly inside the root's workspaces directory.
func (r Remover) place(dir string) (abs, root string, err error) {
	refuse := func(detail string) (string, string, error) {
		return "", "", &Refusal{Reason: NotWorkspace, Detail: detail}
	}
	if r.Maker.Root == "" {
		return refuse("no instance root")
	}
	if root, err = filepath.EvalSymlinks(r.Maker.Root); err != nil {
		return refuse(err.Error())
	}
	if abs, err = filepath.Abs(dir); err != nil {
		return refuse(err.Error())
	}
	st, err := os.Lstat(abs)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return "", "", &Refusal{Reason: Unreadable, Detail: err.Error()}
		}
		return refuse(err.Error())
	}
	if !st.IsDir() {
		return refuse(dir + " is not a directory")
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return refuse(err.Error())
	}
	abs = filepath.Join(parent, filepath.Base(abs))
	if !within(abs, filepath.Join(root, Dir)) {
		return refuse(dir + " is not inside the instance's workspaces directory")
	}
	return abs, root, nil
}

// within reports whether p is strictly inside dir. Both are clean.
func within(p, dir string) bool {
	return strings.HasPrefix(p, dir+string(filepath.Separator))
}

// checker is one check of one workspace.
type checker struct {
	r    Remover
	ctx  context.Context
	top  string // the workspace, resolved
	root string // the instance root, resolved
	n    int    // scratch repositories made
	// noTree is an empty directory, made when it is first needed (emptyTree).
	noTree string
	// parts are the git directories find found that have a common directory:
	// those of linked worktrees, what is left of one, and repositories with a
	// commondir.
	parts []string
	// procRoot replaces /proc in Linux process-policy tests.
	procRoot string
	// trees and gitDirs are the work trees and the git directories find
	// returned; the git directory of a work tree is its .git.
	trees, gitDirs map[string]bool
	// fetching names the remote whose refs ask is fetching, nil when none:
	// a timeout during that fetch says so.
	fetching *Refusal
	// keep has processes leave the instance's process-check lock held, and
	// unlock is what releases it then.
	keep   bool
	unlock func()
}

// processLocks has one lock per instance root, a channel with room for one.
// The process check of one removal does not run while another's does: each
// opens, reads and closes files and runs lsof, and another's lsof would find
// those short-lived files of this process gone before it could look at them.
var processLocks sync.Map

// lockProcesses waits for the process-check lock of the instance root, or
// for the check's context to end.
func (c *checker) lockProcesses() (unlock func(), err error) {
	v, ok := processLocks.Load(c.root)
	if !ok {
		v, _ = processLocks.LoadOrStore(c.root, make(chan struct{}, 1))
	}
	lock := v.(chan struct{})
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-c.ctx.Done():
		return nil, c.ctx.Err()
	}
}

// repo is a repository found in the workspace.
type repo struct {
	dir    string // its work tree, or its git directory when gitDir
	gitDir bool   // a git directory with no work tree here
	rel    string // relative to the workspace
	kind   string
}

func (c *checker) run() error {
	repos, err := c.find()
	if err != nil {
		return err
	}
	c.trees, c.gitDirs = map[string]bool{}, map[string]bool{}
	for _, rp := range repos {
		if rp.gitDir {
			c.gitDirs[rp.dir] = true
		} else {
			c.trees[rp.dir] = true
			c.gitDirs[filepath.Join(rp.dir, ".git")] = true
		}
	}
	// Every work tree first: a dirty file is the most common reason, and
	// asking the remotes is the slowest step.
	readers := make([]*reader, len(repos))
	for i, rp := range repos {
		g, err := c.open(rp)
		if err != nil {
			return err
		}
		readers[i] = g
		step1 := c.files
		if rp.gitDir {
			step1 = c.leftover
		}
		if err := step1(g, rp); err != nil {
			return err
		}
	}
	// Those of a repository's linked worktrees refused above. No other is one
	// that git makes, and nothing here looks at what its HEAD and the refs of
	// its common directory, which may be a repository only with it, name.
	if len(c.parts) > 0 {
		r := &Refusal{Reason: Worktree, Detail: "a git directory with a commondir"}
		if rel, _ := filepath.Rel(c.top, c.parts[0]); rel != ".git" && rel != "." {
			r.Repo, r.Kind = rel, "nested bare repository"
		}
		return r
	}
	for i, rp := range repos {
		if err := c.commits(readers[i], rp); err != nil {
			return err
		}
	}
	return c.processes()
}

func (c *checker) refuse(rp repo, reason Reason, detail string) error {
	return &Refusal{Reason: reason, Repo: rp.rel, Kind: rp.kind, Detail: detail}
}

// find walks the whole workspace, git directories included, and returns
// every repository in it: the workspace's own, each directory below it that
// has a .git or is a git directory itself (a bare repository), and each git
// directory under the modules of another, whether checked out or not. A
// directory it cannot read refuses.
func (c *checker) find() ([]repo, error) {
	var repos, last []repo
	var gitDirs, roots []string // each before what is in it; those that modules does not add
	err := filepath.WalkDir(c.top, func(p string, d fs.DirEntry, err error) error {
		if err == nil {
			err = c.ctx.Err()
		}
		if err != nil {
			return c.unreadable(p, err)
		}
		if p == c.top {
			if isGitDir(p) {
				return c.unreadable(p, errors.New("workspace top is also a git directory"))
			}
			return c.part(p, nil)
		}
		dir := filepath.Dir(p)
		rel, _ := filepath.Rel(c.top, dir)
		switch {
		case d.Name() == ".git" && rel == ".":
			repos = append(repos, repo{dir: dir})
		case d.Name() == ".git" && d.IsDir():
			repos = append(repos, repo{dir: dir, rel: rel, kind: "nested repository"})
		case d.Name() == ".git":
			repos = append(repos, repo{dir: dir, rel: rel, kind: "submodule"})
		case d.Type()&fs.ModeSymlink != 0:
			st, err := os.Stat(p)
			if missing(err) {
				return nil
			} else if err != nil {
				return c.unreadable(p, err)
			}
			if !st.IsDir() {
				return nil
			}
			// A Git directory outside the walk may take its objects or
			// refs from inside it. Do not traverse links; refuse the Git
			// directory, including one with only HEAD and commondir.
			if isGitDir(p) {
				return c.unreadable(p, errors.New("symbolic link to a git directory"))
			}
			return c.part(p, nil)
		case d.IsDir():
			if !isGitDir(p) {
				in := enclosing(gitDirs, p)
				return c.part(p, refsLook(in, p))
			}
			in := enclosing(gitDirs, p)
			if in != "" && c.onlyRefs(in, p) {
				return nil
			}
			if err := c.part(p, nil); err != nil {
				return err
			}
			gitDirs = append(gitDirs, p)
			if in != "" && within(p, filepath.Join(in, "modules")) {
				return nil
			}
			rel, _ := filepath.Rel(c.top, p)
			last = append(last, repo{dir: p, gitDir: true, rel: rel, kind: "nested bare repository"})
			roots = append(roots, p)
			return nil
		}
		if d.IsDir() && d.Name() == ".git" {
			gitDirs = append(gitDirs, p)
			roots = append(roots, p)
			return c.part(p, nil)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	topAt := -1
	for i, rp := range repos {
		if rp.rel == "" {
			topAt = i
		}
	}
	if topAt < 0 {
		return nil, &Refusal{Reason: NotWorkspace, Detail: c.top + " has no .git"}
	}
	repos[0], repos[topAt] = repos[topAt], repos[0]
	// The git directories of submodules, with or without a checkout. A
	// checked-out one is checked twice over, which costs only time.
	for _, dir := range roots {
		if err := c.modules(filepath.Join(dir, "modules"), &last); err != nil {
			return nil, err
		}
	}
	return append(repos, last...), nil
}

// enclosing is the innermost of dirs that p is in, or "".
func enclosing(dirs []string, p string) string {
	for i := len(dirs) - 1; i >= 0; i-- {
		if within(p, dirs[i]) {
			return dirs[i]
		}
	}
	return ""
}

// modules adds each git directory under dir, and under its own modules. The
// others are parts of a submodule's name with a slash, and have directories
// only: anything else in them refuses, as in a git directory that lost its
// HEAD or its objects.
func (c *checker) modules(dir string, out *[]repo) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return c.unreadable(dir, err)
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if !e.IsDir() {
			return c.unreadable(p, errors.New("not a submodule's git directory"))
		}
		if isGitDir(p) {
			rel, _ := filepath.Rel(c.top, p)
			*out = append(*out, repo{dir: p, gitDir: true, rel: rel, kind: "submodule without checkout"})
			if err := c.modules(filepath.Join(p, "modules"), out); err != nil {
				return err
			}
			continue
		}
		if err := c.modules(p, out); err != nil { // a module name with a slash
			return err
		}
	}
	return nil
}

// isGitDir reports whether p has what every git directory has: HEAD and
// objects, either of which may be a link. git says whether it is one, and one
// it does not take refuses.
func isGitDir(p string) bool {
	head, err1 := os.Lstat(filepath.Join(p, "HEAD"))
	objects, err2 := os.Lstat(filepath.Join(p, "objects"))
	link := func(st fs.FileInfo) bool { return st.Mode().Type() == fs.ModeSymlink }
	return err1 == nil && err2 == nil && (head.Mode().IsRegular() || link(head)) && (objects.IsDir() || link(objects))
}

// refsLook is how the files of the directory p look if they are refs or reflogs
// of the git directory in, or nil where none are.
func refsLook(in, p string) *regexp.Regexp {
	for name, look := range map[string]*regexp.Regexp{"refs": refFile, "logs": reflogStart} {
		if dir := filepath.Join(in, name); in != "" && (p == dir || within(p, dir)) {
			return look
		}
	}
	return nil
}

// part adds p to the parts if it is one.
func (c *checker) part(p string, look *regexp.Regexp) error {
	part, err := c.isPart(p, look)
	if part {
		c.parts = append(c.parts, p)
	}
	return err
}

// isPart reports whether p is a git directory whose objects and refs git takes
// from another, its common directory: with HEAD and a commondir. Objects and
// refs of its own are not looked at then. The common directory may be gone for
// now. Among refs or reflogs, which may have either name, p is none if its
// commondir has their look and does not lead to objects.
func (c *checker) isPart(p string, look *regexp.Regexp) (bool, error) {
	if head, err := os.Lstat(filepath.Join(p, "HEAD")); missing(err) || err == nil && head.IsDir() {
		return false, nil
	} else if err != nil {
		return false, c.unreadable(filepath.Join(p, "HEAD"), err)
	}
	file := filepath.Join(p, "commondir")
	if fi, err := os.Lstat(file); missing(err) || err == nil && fi.IsDir() {
		return false, nil
	} else if err != nil {
		return false, c.unreadable(file, err)
	}
	if fi, err := os.Stat(file); err != nil {
		return false, c.unreadable(file, err)
	} else if !fi.Mode().IsRegular() {
		return false, c.unreadable(file, errors.New("not a file"))
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return false, c.unreadable(file, err)
	}
	if look == nil || !look.Match(b) {
		return true, nil
	}
	common, _, _ := strings.Cut(strings.TrimRight(string(b), "\r\n"), "\x00")
	if !filepath.IsAbs(common) {
		common = p + "/" + common
	}
	_, err = os.Stat(common + "/objects")
	if missing(err) || errors.Is(err, syscall.ENAMETOOLONG) {
		return false, nil
	} else if err != nil {
		return false, c.unreadable(common+"/objects", err)
	}
	return true, nil
}

// onlyRefs reports whether p, in the git directory in, is below its refs or
// logs and holds nothing but refs or reflogs, as refs/remotes/origin does of a
// remote that has a branch objects/x, beside the remote's HEAD. No file of it
// is an object, or says where objects are, and git reads each as a ref or
// reflog of in: none has a name that no ref may have, and in has its refs in
// files, and is no worktree's, whose refs are elsewhere. In one with a link for
// HEAD or objects nothing is taken for refs.
func (c *checker) onlyRefs(in, p string) bool {
	head, err1 := os.Lstat(filepath.Join(in, "HEAD"))
	objects, err2 := os.Lstat(filepath.Join(in, "objects"))
	if err1 != nil || err2 != nil || !head.Mode().IsRegular() || !objects.IsDir() {
		return false
	}
	for _, name := range []string{"reftable", "commondir"} {
		if _, err := os.Lstat(filepath.Join(in, name)); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}
	holds := refFile
	switch {
	case within(p, filepath.Join(in, "refs")):
	case within(p, filepath.Join(in, "logs")):
		holds = reflogStart
	default:
		return false
	}
	rel, err := filepath.Rel(in, filepath.Dir(p))
	if err != nil || slices.ContainsFunc(strings.Split(rel, string(filepath.Separator)), noRefName) {
		return false
	}
	return filepath.WalkDir(p, func(p string, d fs.DirEntry, err error) error {
		if err == nil {
			err = c.ctx.Err()
		}
		if err != nil {
			return err
		}
		if noRefName(d.Name()) || strings.EqualFold(d.Name(), "commondir") || strings.EqualFold(d.Name(), "alternates") || !d.IsDir() && !d.Type().IsRegular() {
			return errors.New("neither a ref nor a reflog")
		}
		if d.IsDir() {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 4096))
		if err == nil && !holds.Match(b) {
			err = errors.New("neither a ref nor a reflog")
		}
		return err
	}) == nil
}

// noRefName reports whether name is no part, between slashes, of the name of a
// ref that git reads. git allows a little more.
func noRefName(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || strings.HasSuffix(name, ".lock") ||
		strings.Contains(name, "..") || strings.Contains(name, "@{") || strings.ContainsAny(name, " ~^:?*[\\\x7f") ||
		strings.ContainsFunc(name, func(r rune) bool { return r < ' ' })
}

// refFile is all that the file of a ref holds. reflogStart is how a reflog
// starts, which may be empty.
var (
	refFile     = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64}|ref: refs/[^\n]{0,999})\n?$`)
	reflogStart = regexp.MustCompile(`^($|([0-9a-f]{40} [0-9a-f]{40}|[0-9a-f]{64} [0-9a-f]{64}) )`)
)

func (c *checker) unreadable(p string, err error) error {
	rel, rerr := filepath.Rel(c.top, p)
	if rerr != nil {
		rel = p
	}
	return &Refusal{Reason: Unreadable, Detail: rel + ": " + err.Error()}
}

// open makes a read-only reader for rp and checks that git sees the
// repository there, and only there.
func (c *checker) open(rp repo) (*reader, error) {
	g := &reader{dir: rp.dir, env: append(c.r.Maker.gitEnv(),
		"GIT_OPTIONAL_LOCKS=0",
		// Replacements and grafts could make a commit look like an
		// ancestor of a remote's.
		"GIT_NO_REPLACE_OBJECTS=1",
		"GIT_GRAFT_FILE="+os.DevNull,
		"GIT_NO_LAZY_FETCH=1",
		"GIT_CEILING_DIRECTORIES="+filepath.Dir(rp.dir),
		"LC_ALL=C")}
	var got string
	var err error
	if rp.gitDir {
		// Its core.worktree may name a directory that is gone, as after git rm
		// of a submodule, and git then runs nothing there. It is read without
		// a work tree; git takes an empty one before core.worktree.
		empty, eerr := c.emptyTree()
		if eerr != nil {
			return nil, eerr
		}
		g.env = append(g.env, "GIT_WORK_TREE="+empty)
		got, err = g.line(c.ctx, "rev-parse", "--absolute-git-dir")
	} else {
		got, err = g.line(c.ctx, "rev-parse", "--show-toplevel")
	}
	if err != nil {
		return nil, err
	}
	if got, err = filepath.EvalSymlinks(got); err != nil {
		return nil, err
	}
	if got != rp.dir {
		return nil, c.refuse(rp, GitError, "git finds the repository at "+got)
	}
	if err := g.disarm(c.ctx); err != nil {
		return nil, err
	}
	return g, nil
}

// files is step 1 for one work tree: nothing modified, staged, untracked,
// hidden from status, or ignored and not disposable, and no linked worktree.
func (c *checker) files(g *reader, rp repo) error {
	out, _, err := g.run(c.ctx, "status", "--porcelain=v2", "-z", "--untracked-files=all", "--ignored=no", "--ignore-submodules=none")
	if err != nil {
		return err
	}
	recs := strings.Split(string(out), "\x00")
	for i := 0; i < len(recs); i++ {
		r := recs[i]
		if r == "" || r[0] == '#' {
			continue
		}
		var fields []string
		switch r[0] {
		case '1':
			fields = strings.SplitN(r, " ", 9)
		case '2':
			fields = strings.SplitN(r, " ", 10)
			i++ // the original path
		case 'u':
			fields = strings.SplitN(r, " ", 11)
		case '?':
			return c.refuse(rp, Untracked, r[2:])
		default:
			return fmt.Errorf("workspace: git status printed %q", r)
		}
		if len(fields) < 9 || len(fields[1]) != 2 {
			return fmt.Errorf("workspace: git status printed %q", r)
		}
		name := fields[len(fields)-1]
		switch {
		case r[0] == 'u' || fields[1][1] != '.':
			return c.refuse(rp, Modified, name)
		case fields[1][0] != '.':
			return c.refuse(rp, Staged, name)
		}
	}

	// assume-unchanged (a lower-case tag) and skip-worktree ("S") files are
	// left out of status, changed or not.
	out, _, err = g.run(c.ctx, "ls-files", "-v", "-z")
	if err != nil {
		return err
	}
	for _, r := range strings.Split(string(out), "\x00") {
		if len(r) < 3 {
			continue
		}
		if tag := rune(r[0]); unicode.IsLower(tag) || tag == 'S' {
			return c.refuse(rp, Hidden, r[2:])
		}
	}

	out, _, err = g.run(c.ctx, "ls-files", "-z", "--others", "--ignored", "--exclude-standard")
	if err != nil {
		return err
	}
	ignored := strings.Split(string(out), "\x00")
	for _, name := range ignored {
		if name != "" && !c.disposable(name) {
			return c.refuse(rp, Ignored, name)
		}
	}

	if err := c.otherCase(g, rp, ignored); err != nil {
		return err
	}
	if err := c.gitlinks(g, rp); err != nil {
		return err
	}
	return c.worktrees(g, rp)
}

// leftover is step 1 for a repository with no work tree here: its index is
// as its HEAD, and no linked worktree. With no core.worktree an empty index
// or none holds nothing: git empties it and unsets that when it removes a
// submodule's checkout (submodule.recurse), and a bare repository has neither.
func (c *checker) leftover(g *reader, rp repo) error {
	index, _, err := g.run(c.ctx, "ls-files", "-z")
	if err != nil {
		return err
	}
	_, code, err := g.run(c.ctx, "config", "--get", "core.worktree")
	if err != nil && code != 1 { // 1: it is not set
		return err
	}
	if len(index) > 0 || err == nil {
		out, _, err := g.run(c.ctx, "diff", "--cached", "--name-only", "-z", "--no-ext-diff", "--no-textconv", "--ignore-submodules=none")
		if err != nil {
			return err
		}
		if name, _, _ := strings.Cut(string(out), "\x00"); name != "" {
			return c.refuse(rp, Staged, name)
		}
	}
	return c.worktrees(g, rp)
}

// worktrees refuses a linked worktree, whose files are elsewhere, and a
// repository with a common directory: find does not see one whose git
// directory is outside the workspace, behind a .git that is a link or a file.
func (c *checker) worktrees(g *reader, rp repo) error {
	var dirs [2]string
	for i, arg := range []string{"--absolute-git-dir", "--git-common-dir"} {
		dir, err := g.line(c.ctx, "rev-parse", arg)
		if err != nil {
			return err
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(g.dir, dir)
		}
		if dirs[i], err = filepath.EvalSymlinks(dir); err != nil {
			return c.unreadable(dir, err)
		}
	}
	if dirs[0] != dirs[1] {
		return c.refuse(rp, Worktree, "a git directory with a commondir")
	}
	worktrees, err := g.gitPath(c.ctx, "worktrees")
	if err != nil {
		return err
	}
	if entries, err := os.ReadDir(worktrees); err == nil && len(entries) > 0 {
		return c.refuse(rp, Worktree, entries[0].Name())
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return c.unreadable(worktrees, err)
	}
	return nil
}

// otherCase refuses what git, with core.ignorecase, takes for a tracked file
// whose name differs only in case, or for a .git, and reports nowhere. What
// is the tracked file, as on a file system that ignores case, is let go.
func (c *checker) otherCase(g *reader, rp repo, ignored []string) error {
	set, err := g.line(c.ctx, "config", "--type=bool", "--default=false", "--get", "core.ignorecase")
	if err != nil || set == "false" {
		return err
	}
	known := map[string]bool{"": true}
	for _, name := range ignored {
		known[name] = true
	}
	exact := *g
	exact.extra = slices.Clip(g.extra)
	exact.set("core.ignorecase", "false")
	out, _, err := exact.run(c.ctx, "ls-files", "-z", "--others")
	if err != nil {
		return err
	}
	others := strings.Split(string(out), "\x00")
	if others = slices.DeleteFunc(others, func(name string) bool { return known[name] }); len(others) == 0 {
		return nil
	}
	if out, _, err = g.run(c.ctx, "ls-files", "-z"); err != nil {
		return err
	}
	tracked := map[string][]string{}
	for _, name := range strings.Split(string(out), "\x00") {
		tracked[strings.ToLower(name)] = append(tracked[strings.ToLower(name)], name)
	}
	for _, name := range others {
		p := filepath.Join(rp.dir, name)
		st, err := os.Lstat(p)
		if err != nil {
			return c.unreadable(p, err)
		}
		if !slices.ContainsFunc(tracked[strings.ToLower(strings.TrimSuffix(name, "/"))], func(name string) bool {
			is, err := os.Lstat(filepath.Join(rp.dir, name))
			return err == nil && os.SameFile(st, is)
		}) {
			return c.refuse(rp, Untracked, name)
		}
	}
	return nil
}

// gitlinks refuses anything in the directory of a gitlink (a submodule) that
// is no work tree of its own: git reports nothing below it, neither as
// untracked nor as ignored. A bare repository there is none either.
func (c *checker) gitlinks(g *reader, rp repo) error {
	links, err := g.gitlinks(c.ctx)
	if err != nil {
		return err
	}
	for _, name := range links {
		dir := filepath.Join(rp.dir, name)
		if c.trees[dir] {
			continue
		}
		held, err := c.firstIn(dir)
		if err != nil {
			return err
		}
		if held != "" {
			return c.refuse(rp, Untracked, held[len(rp.dir)+1:])
		}
	}
	return nil
}

// firstIn returns a path below dir, a file rather than a directory when
// there is one, or "" when dir is empty. A dir that is absent or no
// directory, which status has reported already, is refused or returned.
func (c *checker) firstIn(dir string) (string, error) {
	var found string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return c.unreadable(p, err)
		case !d.IsDir():
			found = p
			return filepath.SkipAll
		case found == "" && p != dir:
			found = p
		}
		return nil
	})
	return found, err
}

// disposable reports whether an ignored path, relative to its repository
// and with "/" after a directory, matches a disposable pattern.
func (c *checker) disposable(name string) bool {
	segs := strings.Split(strings.TrimSuffix(name, "/"), "/")
	for _, pat := range c.r.Disposable {
		pat = strings.Trim(pat, "/")
		if pat == "" {
			continue
		}
		for i := range segs {
			subject := segs[i]
			if strings.Contains(pat, "/") {
				subject = strings.Join(segs[:i+1], "/")
			}
			if ok, _ := path.Match(pat, subject); ok {
				return true
			}
		}
	}
	return false
}

// commits is steps 2 and 3 for one repository: every commit reachable from
// a ref, HEAD, the stash or a reflog is on a remote that counts, asked now.
func (c *checker) commits(g *reader, rp repo) error {
	out, _, err := g.run(c.ctx, "remote")
	if err != nil {
		return err
	}
	var names, urls []string
	var skipped *Refusal
	for _, name := range strings.Fields(string(out)) {
		if strings.HasPrefix(name, "-") {
			return c.refuse(rp, GitError, "remote name "+strconv.Quote(name))
		}
		u, err := g.line(c.ctx, "ls-remote", "--get-url", name)
		if err != nil {
			return err
		}
		if c.r.AuthorizeProof != nil {
			raw, err := g.line(c.ctx, "config", "--get-all", "remote."+name+".url")
			if err != nil {
				return err
			}
			if err := c.r.AuthorizeProof(c.ctx, raw, u); err != nil {
				return c.refuse(rp, RemoteUnresolved, "proof destination is not independently classified")
			}
		}
		addr, reason := c.localRemote(u, rp.dir)
		if reason != "" {
			if skipped == nil {
				skipped = &Refusal{Reason: reason, Repo: rp.rel, Kind: rp.kind, Detail: "remote " + name + " is " + redact(u)}
			}
			continue
		}
		names, urls = append(names, name), append(urls, addr)
	}

	objects, err := g.gitPath(c.ctx, "objects")
	if err != nil {
		return err
	}
	if err := c.objects(objects); err != nil {
		return err
	}
	tips, scratch, rewritten, asked, err := c.ask(rp, names, urls)
	if scratch != "" {
		defer os.RemoveAll(scratch)
	}
	if err != nil {
		return err
	}
	if skipped == nil {
		skipped = rewritten
	}
	// A line of FETCH_HEAD that records what such a remote sent names a
	// commit the remote had: one that it deleted since, as it does with a
	// branch that landed, is no work of this repository.
	sent := map[string]bool{}
	for _, u := range asked {
		if _, local := c.localPath(u, rp.dir); !local {
			sent[fetchHeadSource(u)] = true
		}
	}
	logs, err := g.gitPath(c.ctx, "logs")
	if err != nil {
		return err
	}
	if err := c.logFiles(logs); err != nil {
		return err
	}
	// The remotes' objects are read from the scratch repository; nothing is
	// written into this one.
	local := *g
	local.env = append(append([]string(nil), g.env...), "GIT_ALTERNATE_OBJECT_DIRECTORIES="+filepath.Join(scratch, "objects"))
	// The ids are given with the remotes' commits: they may be too many for
	// arguments.
	list := func(how string, ids []string, revs ...string) (string, error) {
		stdin := tips
		for _, id := range ids {
			stdin += id + "\n"
		}
		out, errs, err := local.inputAll(c.ctx, stdin, append([]string{"rev-list", how, "--no-object-names", "--stdin"}, revs...)...)
		// What git cannot read, and that only a reflog names, it leaves out; of
		// what was pruned it warns.
		for line := range strings.Lines(errs) {
			line = strings.TrimSpace(line)
			if err == nil && strings.HasPrefix(line, "error: ") && !c.otherLogs(g, logs, line) {
				err = c.refuse(rp, GitError, redact(line))
			}
		}
		return out, err
	}
	unpushed := func(ids []string, revs ...string) (string, error) {
		out, err := list("-n1", ids, revs...)
		return strings.TrimSpace(out), err
	}
	// HEAD and the other pseudo-refs are named: without a reflog, a
	// detached HEAD or ORIG_HEAD is on no ref.
	pseudo, err := c.pseudoRefs(g)
	if err != nil {
		return err
	}
	autostash, err := c.autostashes(g)
	if err != nil {
		return err
	}
	named, err := c.named(g, sent)
	if err != nil {
		return err
	}
	// The remotes may have taken long to answer.
	if err := c.objects(objects); err != nil {
		return err
	}
	everything := append(append([]string{"--all", "--reflog"}, pseudo...), autostash...)
	first, err := unpushed(named, everything...)
	if err != nil {
		return err
	}
	if first == "" {
		// With no such commit, what is listed is an annotated tag, or a tree
		// or blob that something names.
		out, err := list("--objects", named, everything...)
		if err != nil {
			return err
		}
		objects := strings.Fields(out)
		if len(objects) > 0 {
			// git does not know each tree and blob of the remotes' commits here.
			theirs, err := local.listed(c.ctx, objects, strings.ReplaceAll(tips, "^", ""))
			if err != nil {
				return err
			}
			objects = slices.DeleteFunc(objects, func(id string) bool { return theirs[id] })
		}
		if len(objects) == 0 {
			return c.stopped(g, rp)
		}
		object := objects[0]
		kind, err := g.line(c.ctx, "cat-file", "-t", object)
		if err != nil {
			return err
		}
		if skipped != nil {
			skipped.Detail += "; " + kind + " " + object + " is on no other remote"
			return skipped
		}
		return c.refuse(rp, OtherObject, kind+" "+object)
	}
	if skipped != nil {
		skipped.Detail += "; commit " + first + " is on no other remote"
		return skipped
	}

	// Name the reason by the first place that holds an unpushed commit.
	stash, err := c.stashCommits(g)
	if err != nil {
		return err
	}
	places := []struct {
		reason Reason
		revs   []string
		ids    []string
	}{
		{UnpushedRef, []string{"--branches"}, nil},
		{DetachedHEAD, nil, nil},
		{Stash, append(stash, autostash...), nil},
		{RemoteGone, []string{"--remotes"}, nil},
		{OtherRef, append([]string{"--all"}, pseudo...), named},
	}
	if len(pseudo) > 0 && pseudo[0] == "HEAD" {
		places[1].revs = []string{"HEAD"}
	}
	for _, p := range places {
		if len(p.revs) == 0 {
			continue
		}
		commit, err := unpushed(p.ids, p.revs...)
		if err != nil {
			return err
		}
		if commit != "" {
			return c.refuse(rp, p.reason, "commit "+commit)
		}
	}
	return c.refuse(rp, ReflogOnly, "commit "+first)
}

// stoppedDirs are where git keeps what stopped refuses.
var stoppedDirs = []string{"rebase-merge", "rebase-apply", "sequencer"}

// stopped refuses a rebase or am, or a sequence of cherry-picks or reverts,
// that has stopped. What git keeps of it names commits that nothing else may
// name, and holds patches, messages and a list of what is to be done that are
// in no object. Each is of one worktree, as HEAD is.
func (c *checker) stopped(g *reader, rp repo) error {
	for _, name := range stoppedDirs {
		p, err := g.gitPath(c.ctx, name)
		if err != nil {
			return err
		}
		if _, err := os.Lstat(p); err == nil {
			return c.refuse(rp, Stopped, name)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return c.unreadable(p, err)
		}
	}
	return nil
}

// pseudoRefs are those of HEAD, ORIG_HEAD, MERGE_HEAD, CHERRY_PICK_HEAD,
// REVERT_HEAD and REBASE_HEAD that name a commit, in that order.
func (c *checker) pseudoRefs(g *reader) ([]string, error) {
	var refs []string
	for _, ref := range []string{"HEAD", "ORIG_HEAD", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "REBASE_HEAD"} {
		_, code, err := g.run(c.ctx, "rev-parse", "--quiet", "--verify", "--end-of-options", ref+"^{commit}")
		if err != nil && code != 1 { // 1: absent, or no commit yet
			return nil, err
		}
		if err == nil {
			refs = append(refs, ref)
		}
	}
	return refs, nil
}

// named are the objects that a line of a file directly in the git directory
// starts with, as each line of FETCH_HEAD and of any other pseudo-ref does;
// those that a file in a directory of it starts with, as that of a ref does,
// which may be outside refs/, where git lists none that is a file; and those
// whose id is in a reftable.
// One the repository has no more, as when it was pruned, has nothing to lose.
// Of FETCH_HEAD, a line whose source is in sent is left out when it names a
// commit.
func (c *checker) named(g *reader, sent map[string]bool) ([]string, error) {
	gitDir, err := g.line(c.ctx, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return nil, err
	}
	objects, err := g.gitPath(c.ctx, "objects") // in the common directory
	if err != nil {
		return nil, err
	}
	dirs := []string{gitDir}
	if common := filepath.Dir(objects); common != gitDir {
		dirs = append(dirs, common)
	}
	// Exit 1: not set, and the refs are files.
	format, code, err := g.run(c.ctx, "config", "--local", "--get", "extensions.refStorage")
	if err != nil && code != 1 {
		return nil, err
	}
	storage := strings.ToLower(strings.TrimSpace(string(format)))
	if err == nil && storage != "files" && storage != "reftable" {
		// In a way, or at a place, that is not known here.
		return nil, c.unreadable(filepath.Join(dirs[len(dirs)-1], "config"), errors.New("the refs are in "+strconv.Quote(storage)))
	}
	var have []string
	names := refNames{c: c, sent: sent, skip: map[string]bool{}, seen: map[string]bool{}, left: 10000}
	for _, name := range stoppedDirs {
		names.skip[filepath.Join(gitDir, name)] = true // refused in any case
	}
	for _, dir := range dirs { // also one that is in the other: each is read as what it is
		real, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return nil, c.unreadable(dir, err)
		}
		names.seen[real] = true
	}
	for _, dir := range dirs {
		if err := names.read(dir, dir, false); err != nil {
			return nil, err
		}
		in, err := c.tableIDs(g, filepath.Join(dir, "reftable"))
		if err != nil {
			return nil, err
		}
		have = append(have, in...)
	}
	ids := names.ids
	others, err := c.notCommits(g, names.fetched)
	if err != nil {
		return nil, err
	}
	ids = append(ids, others...)
	if storage == "reftable" {
		// Those of its refs git lists, also of what cannot be read.
		out, _, err := g.run(c.ctx, "for-each-ref", "--include-root-refs", "--format=%(objectname)")
		if err != nil {
			return nil, err
		}
		ids = append(ids, strings.Fields(string(out))...)
	}
	ids = slices.DeleteFunc(ids, func(id string) bool { return strings.Trim(id, "0") == "" }) // in a reflog: no object
	if len(ids) == 0 {
		return have, nil
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	out, errs, err := g.inputAll(c.ctx, strings.Join(ids, "\n")+"\n", "cat-file", "--batch-check=%(objectname)")
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != len(ids) {
		return nil, fmt.Errorf("workspace: git cat-file printed %d lines for %d objects", len(lines), len(ids))
	}
	for _, l := range lines {
		if id, gone := strings.CutSuffix(l, " missing"); !gone && objectID.MatchString(l) {
			have = append(have, l)
		} else if !gone || errs != "" { // git says the same of one it cannot read
			return nil, fmt.Errorf("workspace: git cat-file: %s: %s", id, lastLines(redact(errs), 3, l))
		}
	}
	return have, nil
}

// refNames finds the object ids that the files in a git directory name.
type refNames struct {
	c    *checker
	ids  []string
	sent map[string]bool // sources of FETCH_HEAD lines left out
	// fetched are the ids of those lines: what is not a commit is not left
	// out.
	fetched []string
	skip    map[string]bool
	seen    map[string]bool
	left    int // of the files behind links, which may lead anywhere
}

// read adds those of the files in dir, which is the git directory top or is in
// it. git goes through a directory that is a link as well.
func (n *refNames) read(top, dir string, linked bool) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return n.c.unreadable(dir, err)
	}
	for _, e := range entries {
		if err := n.c.ctx.Err(); err != nil {
			return err
		}
		p := filepath.Join(dir, e.Name())
		if n.skip[p] {
			continue
		}
		if linked {
			if n.left--; n.left < 0 {
				return n.c.unreadable(p, errors.New("too many files behind a link"))
			}
		}
		fi, err := os.Stat(p)
		if missing(err) {
			continue // a link to nothing
		} else if err != nil {
			return n.c.unreadable(p, err)
		}
		link := linked || e.Type()&fs.ModeSymlink != 0
		var in []string
		switch {
		case fi.IsDir():
			real, err := filepath.EvalSymlinks(p)
			if err != nil {
				return n.c.unreadable(p, err)
			}
			if n.seen[real] {
				continue
			}
			n.seen[real] = true
			if err := n.read(top, p, link); err != nil {
				return err
			}
		case !fi.Mode().IsRegular():
		case dir != top:
			// What git update-server-info writes for dumb clients is no ref, and
			// may be old.
			in, err = n.c.firstID(p, p == filepath.Join(top, "info", "refs"))
		case e.Name() == "FETCH_HEAD" && e.Type().IsRegular():
			var from []string
			in, from, err = n.c.fetchHeadIDs(p, n.sent)
			n.fetched = append(n.fetched, from...)
		case e.Name() != "index" && e.Name() != "shallow":
			// The index is as HEAD is (step 1); shallow says where the history
			// was cut.
			in, err = n.c.lineIDs(p, e.Name() == "packed-refs")
		}
		if err != nil {
			return n.c.unreadable(p, err)
		}
		n.ids = append(n.ids, in...)
	}
	return nil
}

// firstID is the object id that the file p starts with, as that of a ref does,
// but not one before a tab in a list of refs.
func (c *checker) firstID(p string, list bool) ([]string, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 100))
	if err != nil {
		return nil, err
	}
	if m := lineID.FindSubmatch(b); m != nil && !(list && bytes.HasPrefix(b[len(m[1]):], []byte("\t"))) {
		return []string{strings.ToLower(string(m[1]))}, nil
	}
	return nil, nil
}

// tableIDs are the repository's objects whose id is somewhere in the files of
// the reftable in dir. git lists only those of its refs that have one of a few
// names or are in refs/. Ids are stored there as they are; what a reflog names,
// which is compressed, --reflog lists.
func (c *checker) tableIDs(g *reader, dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if missing(err) {
		return nil, nil
	} else if err != nil {
		return nil, c.unreadable(dir, err)
	}
	const most = 8 << 20
	var tables []byte
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if fi, err := os.Stat(p); err != nil { // also of one that git has just put in another
			return nil, c.unreadable(p, err)
		} else if !fi.Mode().IsRegular() {
			continue // no table, and to open it may not end
		}
		f, err := os.Open(p)
		if err != nil {
			return nil, c.unreadable(p, err)
		}
		b, err := io.ReadAll(io.LimitReader(f, most))
		f.Close()
		if err != nil {
			return nil, c.unreadable(p, err)
		}
		if tables = append(tables, b...); len(tables) >= most {
			return nil, c.unreadable(dir, errors.New("too large to find its refs in"))
		}
	}
	if len(tables) == 0 {
		return nil, nil
	}
	index := suffixarray.New(tables)
	have, errs, err := g.picked(c.ctx, func(id string) bool {
		b, err := hex.DecodeString(id)
		return err == nil && len(b) > 0 && len(index.Lookup(b, 1)) > 0
	}, "", "cat-file", "--batch-all-objects", "--unordered", "--batch-check=%(objectname)")
	if err == nil && errs != "" { // git goes on without a pack that it cannot read
		err = fmt.Errorf("workspace: git cat-file: %s", lastLines(redact(errs), 3, dir))
	}
	if err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(have)), nil
}

// logFiles refuses layouts that git can silently leave out of --reflog:
// symbolic links and names that no ref may have. A repository nested here is
// checked separately, so its files are not taken for this one's reflogs.
func (c *checker) logFiles(dir string) error {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if p == dir && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err == nil {
			err = c.ctx.Err()
		}
		if err != nil {
			return c.unreadable(p, err)
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return c.unreadable(p, errors.New("symbolic link in reflogs"))
		}
		if p != dir && d.IsDir() && (c.gitDirs[p] || c.trees[p]) {
			return filepath.SkipDir
		}
		name := d.Name()
		if d.IsDir() && strings.HasSuffix(name, ".") {
			// Only the whole ref, not an intermediate component, must
			// not end with a dot: topic./branch is a valid ref.
			name += "x"
		}
		if p != dir && noRefName(name) {
			return c.unreadable(p, errors.New("name that git may omit from reflogs"))
		}
		if !d.IsDir() && (p == dir || !d.Type().IsRegular()) {
			return c.unreadable(p, errors.New("not a reflog file or directory"))
		}
		return nil
	})
}

// otherLogs reports whether the line, which git said, is of a file in the git
// directory of a repository in the logs directory: git calls it a bad ref, as no
// ref has such a name, and that repository is checked itself. Of a reflog that
// git calls so it leaves out all.
func (c *checker) otherLogs(g *reader, logs, line string) bool {
	p, ok := strings.CutPrefix(line, "error: bad ref for ")
	if !ok {
		return false
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(g.dir, p)
	}
	for p = filepath.Dir(p); within(p, logs); p = filepath.Dir(p) {
		if c.gitDirs[p] {
			return true
		}
	}
	return false
}

// objects refuses when a file in the objects directory dir, or in one that its
// alternates lead to, cannot be opened, or a pack there has no index: git takes
// what is in it for missing, and of a pack says nothing. A pack that git has on
// the way, whose name starts with tmp_pack_ or .tmp-, has nothing that a name
// is given to before it is in place. What is there is followed through links.
func (c *checker) objects(dir string) error {
	seen, walked := map[string]bool{}, map[string]bool{}
	var one func(dir string) error
	one = func(dir string) error {
		dir, err := c.opened(dir, walked)
		if err != nil || seen[dir] {
			return err
		}
		seen[dir] = true
		file := filepath.Join(dir, "info", "alternates")
		if fi, err := os.Stat(file); missing(err) {
			return nil
		} else if err != nil {
			return c.unreadable(file, err)
		} else if !fi.Mode().IsRegular() {
			return c.unreadable(file, errors.New("not a file"))
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return c.unreadable(file, err)
		}
		for _, e := range parseAlternates(string(b)) {
			if !filepath.IsAbs(e) {
				e = dir + "/" + e
			}
			if fi, err := os.Stat(e); missing(err) || err == nil && !fi.IsDir() {
				continue // git says so, and goes on without it
			}
			if err := one(e); err != nil {
				return err
			}
		}
		return nil
	}
	return one(dir)
}

// opened opens each file in the directory dir, and returns it without links.
func (c *checker) opened(dir string, walked map[string]bool) (string, error) {
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", c.unreadable(dir, err)
	}
	if walked[real] {
		return real, nil
	}
	walked[real] = true
	entries, err := os.ReadDir(real)
	if err != nil {
		return "", c.unreadable(real, err)
	}
	for _, e := range entries {
		if err := c.ctx.Err(); err != nil {
			return "", err
		}
		p := filepath.Join(real, e.Name())
		fi, err := os.Stat(p)
		if err != nil { // also a link to nothing
			return "", c.unreadable(p, err)
		}
		if fi.IsDir() {
			if _, err := c.opened(p, walked); err != nil {
				return "", err
			}
			continue
		}
		if !fi.Mode().IsRegular() {
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			return "", c.unreadable(p, err)
		}
		f.Close()
		pack, ok := strings.CutSuffix(p, ".pack")
		if ok && !strings.HasPrefix(e.Name(), ".tmp-") {
			if fi, err := os.Stat(pack + ".idx"); err != nil {
				return "", c.unreadable(p, err)
			} else if !fi.Mode().IsRegular() {
				return "", c.unreadable(p, errors.New("its index is not a file"))
			}
		}
	}
	return real, nil
}

// lineIDs are the object ids that the lines of the file p start with. Of packed
// refs those in refs/ are left out: --all lists them, and one that is in a file
// as well has its id there.
func (c *checker) lineIDs(p string, packed bool) ([]string, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var ids []string
	r := bufio.NewReader(f)
	for start := true; ; {
		if err := c.ctx.Err(); err != nil {
			return nil, err
		}
		s, err := r.ReadSlice('\n') // a long line in parts
		if m := lineID.FindSubmatch(s); start && m != nil && !(packed && bytes.HasPrefix(s[len(m[1]):], []byte(" refs/"))) {
			ids = append(ids, strings.ToLower(string(m[1])))
		}
		switch start = err == nil; err {
		case nil, bufio.ErrBufferFull:
		case io.EOF:
			return ids, nil
		default:
			return nil, err
		}
	}
}

// fetchHeadIDs are the object ids that the lines of the FETCH_HEAD file p
// start with, as lineIDs reads them, but not that of a line that git fetch
// wrote for a fetch from a source in sent; those are from.
func (c *checker) fetchHeadIDs(p string, sent map[string]bool) (ids, from []string, err error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	r := bufio.NewReader(f)
	for start := true; ; {
		if err := c.ctx.Err(); err != nil {
			return nil, nil, err
		}
		s, err := r.ReadSlice('\n') // a long line in parts, each read as of no remote
		whole := err == nil || err == io.EOF
		if m := lineID.FindSubmatch(s); start && m != nil {
			id := strings.ToLower(string(m[1]))
			if whole && fetchedFrom(string(s), sent) {
				from = append(from, id)
			} else {
				ids = append(ids, id)
			}
		}
		switch start = err == nil; err {
		case nil, bufio.ErrBufferFull:
		case io.EOF:
			return ids, from, nil
		default:
			return nil, nil, err
		}
	}
}

// notCommits are those of ids that are objects other than commits: an
// annotated tag that a remote sent may be on it no more, and no commit that
// it names is told by its line. One the repository has no more is left out.
func (c *checker) notCommits(g *reader, ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	out, errs, err := g.inputAll(c.ctx, strings.Join(ids, "\n")+"\n", "cat-file", "--batch-check=%(objectname) %(objecttype)")
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != len(ids) {
		return nil, fmt.Errorf("workspace: git cat-file printed %d lines for %d objects", len(lines), len(ids))
	}
	var others []string
	for i, l := range lines {
		id, kind, _ := strings.Cut(l, " ")
		switch {
		case kind == "missing" && errs == "":
		case kind == "missing" || id != ids[i] || !objectID.MatchString(id):
			return nil, fmt.Errorf("workspace: git cat-file: %s: %s", ids[i], lastLines(redact(errs), 3, l))
		case kind != "commit":
			others = append(others, id)
		}
	}
	return others, nil
}

// fetchedFrom reports whether line is one that git fetch writes in
// FETCH_HEAD for a ref fetched from a source in sent:
//
//	<id> TAB [not-for-merge] TAB [[<kind> ]'<ref>' of ]<source>
//
// A ref's name has no space, so where the source starts is told.
func fetchedFrom(line string, sent map[string]bool) bool {
	line = strings.TrimSuffix(line, "\n")
	id, rest, _ := strings.Cut(line, "\t")
	if !objectID.MatchString(strings.ToLower(id)) {
		return false
	}
	marker, what, ok := strings.Cut(rest, "\t")
	if !ok || (marker != "" && marker != "not-for-merge") {
		return false
	}
	if m := fetchNote.FindStringSubmatch(what); m != nil {
		what = m[1]
	}
	return sent[what]
}

// fetchNote is what git fetch writes before the source of a ref other than
// HEAD.
var fetchNote = regexp.MustCompile(`^(?:(?:branch|tag|remote-tracking branch) )?'[^ ]+' of (.+)$`)

// fetchHeadSource is the source git fetch writes in FETCH_HEAD for a fetch
// from the remote address u that is not local: without a user name and
// password, and without the trailing slashes and then one ".git".
func fetchHeadSource(u string) string {
	if at := strings.IndexByte(u, '@'); at >= 0 {
		if scheme := strings.Index(u, "://"); scheme < 0 {
			if strings.Contains(u[at+1:], ":") { // user@host:path
				u = u[at+1:]
			}
		} else if strings.TrimLeft(u[:scheme], "+.-0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ") == "" {
			// An @ after the first slash is in the path.
			if slash := strings.IndexByte(u[scheme+3:], '/'); slash < 0 || scheme+3+slash > at {
				u = u[:scheme+3] + u[at+1:]
			}
		}
	}
	i := len(u) - 1
	for i >= 0 && u[i] == '/' {
		i--
	}
	n := i + 1
	if i > 4 && u[i-3:i+1] == ".git" {
		n = i - 3
	}
	return strings.ReplaceAll(u[:n], "\n", `\n`)
}

// lineID is a full object id at the start of a line.
var lineID = regexp.MustCompile(`^([0-9a-fA-F]{64}|[0-9a-fA-F]{40})(?:[^0-9a-fA-F]|$)`)

// stashCommits are the commits of every stash entry.
func (c *checker) stashCommits(g *reader) ([]string, error) {
	if _, code, err := g.run(c.ctx, "rev-parse", "--quiet", "--verify", "refs/stash"); code == 1 {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	out, _, err := g.run(c.ctx, "log", "--no-show-signature", "--walk-reflogs", "--format=%H", "refs/stash", "--")
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}

// autostashes are the commits that hold the uncommitted changes a stopped
// rebase, merge or checkout put aside (--autostash, checkout -m). No ref
// below refs/ and no reflog names them: a rebase's is named by a file of the
// rebase, the others by a pseudo-ref, which is a file too unless the
// repository keeps its refs elsewhere. A file that names no commit is an
// error.
func (c *checker) autostashes(g *reader) ([]string, error) {
	var commits []string
	for _, name := range []string{"rebase-merge/autostash", "rebase-apply/autostash", "MERGE_AUTOSTASH", "CHECKOUT_AUTOSTASH_HEAD"} {
		p, err := g.gitPath(c.ctx, name)
		if err != nil {
			return nil, err
		}
		var b []byte
		fi, err := os.Lstat(p)
		if err == nil && fi.Mode().IsRegular() {
			b, err = os.ReadFile(p)
		}
		switch {
		case err == nil: // anything but a regular file names no commit
			id := strings.TrimSpace(string(b))
			if !objectID.MatchString(id) {
				return nil, fmt.Errorf("workspace: %s names no commit", p)
			}
			commits = append(commits, id+"^{commit}")
		case !errors.Is(err, fs.ErrNotExist):
			return nil, c.unreadable(p, err)
		}
		if strings.Contains(name, "/") {
			continue
		}
		_, code, err := g.run(c.ctx, "rev-parse", "--quiet", "--verify", "--end-of-options", name)
		if err != nil && code != 1 { // 1: absent
			return nil, err
		}
		if err == nil {
			commits = append(commits, name+"^{commit}")
		}
	}
	return commits, nil
}

// objectID is a full object id, SHA-1 or SHA-256.
var objectID = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

// scratchBase makes the directory that a check's own files are in.
func (c *checker) scratchBase() (string, error) {
	if _, err := realDir(filepath.Join(c.root, "state"), true); err != nil {
		return "", err
	}
	return realDir(filepath.Join(c.root, scratchDir), true)
}

// emptyTree is an empty directory, the same for the whole check.
func (c *checker) emptyTree() (string, error) {
	if c.noTree == "" {
		base, err := c.scratchBase()
		if err != nil {
			return "", err
		}
		if c.noTree, err = os.MkdirTemp(base, "empty-"); err != nil {
			return "", err
		}
	}
	return c.noTree, nil
}

// ask fetches every ref of each remote into a scratch repository of its
// own, under the instance's state. It must obtain the objects independently:
// borrowing workspace objects would let a remote that only advertises them
// count as a backup. So each check downloads the full history of every
// advertised ref, refs/pull/* of a hosting service included. It returns one
// "^<object>" line per object a remote ref names, and the scratch
// repository, which the caller removes, and those of urls it fetched.
// names are the remotes' names, one for each of urls.
func (c *checker) ask(rp repo, names, urls []string) (tips, scratch string, rewritten *Refusal, asked []string, err error) {
	base, err := c.scratchBase()
	if err != nil {
		return "", "", nil, nil, err
	}
	var b [8]byte
	rand.Read(b[:])
	c.n++
	scratch = filepath.Join(base, hex.EncodeToString(b[:])+"-"+strconv.Itoa(c.n))
	s := reader{dir: scratch, env: append(c.r.Maker.gitEnv(),
		"GIT_ALLOW_PROTOCOL=https:http:ssh:git:file",
		"GIT_NO_REPLACE_OBJECTS=1",
		"GIT_GRAFT_FILE="+os.DevNull,
		"GIT_CEILING_DIRECTORIES="+base,
		"LC_ALL=C")}
	// Templates must not seed the proof with objects or alternates either.
	if _, _, err := (reader{dir: base, env: s.env}).run(c.ctx, "init", "--quiet", "--bare", "--template=", "--", scratch); err != nil {
		return "", scratch, nil, nil, err
	}
	if c.r.AuthorizeProof != nil {
		s.set("http.followRedirects", "false")
	}
	for i, u := range urls {
		// git rewrites the address again by url.<base>.insteadOf: what
		// was checked must be what is fetched.
		// One that would be rewritten does not count.
		if got, err := s.line(c.ctx, "ls-remote", "--get-url", "--", u); err != nil {
			return "", scratch, nil, nil, err
		} else if got != u {
			if rewritten == nil {
				rewritten = &Refusal{Reason: RemoteUnresolved, Repo: rp.rel, Kind: rp.kind, Detail: "remote " + redact(u) + " is rewritten to " + redact(got)}
			}
			continue
		}
		if c.r.AuthorizeProof != nil {
			// An exact URL setting also overrides more specific worker-global
			// HTTP configuration; the generic setting alone is insufficient.
			s.set("http."+u+".followRedirects", "false")
			if err := c.r.AuthorizeProof(c.ctx, u, u); err != nil {
				return "", scratch, nil, nil, err
			}
		}
		c.fetching = &Refusal{Repo: rp.rel, Kind: rp.kind, Detail: "fetching every ref of remote " + names[i] + " (" + redact(u) + ")"}
		_, _, err := s.run(c.ctx, "-c", "gc.auto=0", "-c", "maintenance.auto=false",
			"fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules",
			"--", u, fmt.Sprintf("+refs/*:refs/r%d/*", i))
		if err != nil {
			return "", scratch, nil, nil, err
		}
		c.fetching = nil
		asked = append(asked, u)
	}
	out, _, err := s.run(c.ctx, "for-each-ref", "--format=%(objectname)")
	if err != nil {
		return "", scratch, nil, nil, err
	}
	var list strings.Builder
	for _, id := range strings.Fields(string(out)) {
		fmt.Fprintf(&list, "^%s\n", id) // of a tag, what it names as well
	}
	return list.String(), scratch, rewritten, asked, nil
}

// localRemote says whether a remote address counts, and returns the
// address to fetch it by. A local one does not count when git would read a
// repository in the instance's workspaces, or under this or another hataori
// root, when its refs depend on such a root, or when it cannot be resolved
// the way git resolves it.
func (c *checker) localRemote(u, dir string) (string, Reason) {
	p, local := c.localPath(u, dir)
	switch {
	case !local:
		return u, ""
	case p == "":
		return u, RemoteUnresolved
	}
	reads, err := gitReads(p)
	if err != nil {
		return u, RemoteUnresolved
	}
	for _, r := range reads {
		if reason := c.inRoot(r); reason != "" {
			return u, reason
		}
	}
	// git serves the objects of the remote's alternates as its own.
	if reason, err := c.alternates(reads); err != nil {
		return u, RemoteUnresolved
	} else if reason != "" {
		return u, reason
	}
	if reason, err := c.remoteReferences(reads); err != nil {
		return u, RemoteUnresolved
	} else if reason != "" {
		return u, reason
	}
	if strings.HasPrefix(u, "file://") {
		return u, ""
	}
	// The scratch repository fetches from elsewhere: a relative or ~/
	// path is given as the path git would read in the repository.
	return p, ""
}

// alternateDepth is how deep git follows objects/info/alternates: the
// remote's own file and five more levels.
const alternateDepth = 5

// objectEntryLimit bounds how many entries one check lists below a
// remote's objects directories.
const objectEntryLimit = 1 << 20

// alternates names why the objects git serves for a remote whose paths are
// reads come from inside a root, or "". For each one it walks the objects
// directory and the objects/info/alternates git follows from there, in
// git's order. A path counts as inside a root when it passes through one
// on the way, not only when it ends there: a link through a workspace
// breaks when the workspace is moved. An alternate that cannot be
// resolved or is not a directory, or a file nested deeper than git reads,
// is an error: what git serves then cannot be told.
func (c *checker) alternates(reads []string) (Reason, error) {
	budget := objectEntryLimit
	if c.r.objectLimit != 0 {
		budget = c.r.objectLimit
	}
	for _, r := range reads {
		objects, reason, err := c.walk(r + "/objects")
		if missing(err) {
			continue
		} else if err != nil || reason != "" {
			return reason, err
		}
		if reason, err := c.objectLinks(objects, &budget); err != nil || reason != "" {
			return reason, err
		}
		seen := map[string]bool{objects: true}
		if reason, err := c.readAlternates(objects, 0, seen, &budget); err != nil || reason != "" {
			return reason, err
		}
	}
	return "", nil
}

// readAlternates follows objects/info/alternates of the objects directory
// objects at depth as git does: depth first, each entry linked and its own
// alternates read before the next, a directory seen before skipped.
func (c *checker) readAlternates(objects string, depth int, seen map[string]bool, budget *int) (Reason, error) {
	file, reason, err := c.walk(objects + "/info/alternates")
	if missing(err) {
		return "", nil
	} else if err != nil || reason != "" {
		return reason, err
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	if len(b) == 0 {
		return "", nil
	}
	if depth > alternateDepth {
		return "", errors.New("alternates nested deeper than git reads them: " + objects)
	}
	for _, e := range parseAlternates(string(b)) {
		// A relative path is relative to the resolved objects directory.
		if !filepath.IsAbs(e) {
			e = objects + "/" + e
		}
		alt, reason, err := c.walk(e)
		if err != nil || reason != "" {
			return reason, err
		}
		if fi, err := os.Stat(alt); err != nil {
			return "", err
		} else if !fi.IsDir() {
			return "", errors.New("alternate " + alt + " is not a directory")
		}
		if seen[alt] {
			continue
		}
		seen[alt] = true
		if reason, err := c.objectLinks(alt, budget); err != nil || reason != "" {
			return reason, err
		}
		if reason, err := c.readAlternates(alt, depth+1, seen, budget); err != nil || reason != "" {
			return reason, err
		}
	}
	return "", nil
}

// objectLinks names why a file git may read as an object below the
// resolved objects directory objects comes from inside a root, or "".
// git reads every file in pack/ (and, through a multi-pack-index, possibly
// below it) and in the lower-case fan-out directories, through links;
// info/ holds the alternates and the commit-graph chain. Each of those
// directories that is a link, and each link in them, is walked as walk
// does; pack/ and info/ are looked at all the way down, the fan-out
// directories only one level and only names a loose object can have, as
// git reads them. Nothing else is
// followed. Listing more than budget entries in all is an error: what git
// reads then is not told.
func (c *checker) objectLinks(objects string, budget *int) (Reason, error) {
	seen := map[string]int{}
	return c.eachEntry(objects, budget, func(e fs.DirEntry) (Reason, error) {
		name := e.Name()
		if name != "pack" && name != "info" && !fanOut(name) {
			return "", nil // git reads nothing there
		}
		return c.linksBelow(filepath.Join(objects, name), e, budget, !fanOut(name), seen)
	})
}

// linksBelow walks p, the entry e of a directory, when it is a link, and
// then the links in what it is or leads to, when that is a directory:
// below it as well when deep. A directory is looked at once at each
// depth: one first reached from a fan-out directory is looked at again
// when pack/ or info/ reaches it.
func (c *checker) linksBelow(p string, e fs.DirEntry, budget *int, deep bool, seen map[string]int) (Reason, error) {
	dir := p
	if e.Type()&fs.ModeSymlink != 0 {
		resolved, reason, err := c.walk(p)
		if err != nil || reason != "" {
			return reason, err
		}
		dir = resolved
	}
	fi, err := os.Stat(dir)
	if err != nil {
		return "", err
	}
	level := 1
	if deep {
		level = 2
	}
	if !fi.IsDir() || seen[dir] >= level {
		return "", nil
	}
	seen[dir] = level
	return c.eachEntry(dir, budget, func(f fs.DirEntry) (Reason, error) {
		q := filepath.Join(dir, f.Name())
		switch {
		case deep && (f.IsDir() || f.Type()&fs.ModeSymlink != 0):
			return c.linksBelow(q, f, budget, true, seen)
		case f.Type()&fs.ModeSymlink != 0 && lowerHex(f.Name()):
			_, reason, err := c.walk(q) // a loose object
			return reason, err
		}
		return "", nil
	})
}

// eachEntry calls fn with each entry of dir until it names a reason or
// fails, reading the directory in batches and counting each entry against
// budget.
func (c *checker) eachEntry(dir string, budget *int, fn func(fs.DirEntry) (Reason, error)) (Reason, error) {
	f, err := os.Open(dir)
	if err != nil {
		return "", err
	}
	defer f.Close()
	for {
		batch, err := f.ReadDir(1024)
		if *budget -= len(batch); *budget < 0 {
			return "", errors.New("too many entries below the objects directories")
		}
		for _, e := range batch {
			if reason, err := fn(e); err != nil || reason != "" {
				return reason, err
			}
		}
		if errors.Is(err, io.EOF) {
			return "", nil
		} else if err != nil {
			return "", err
		}
		if err := c.ctx.Err(); err != nil {
			return "", err
		}
	}
}

// fanOut reports a name git reads loose objects from: two lower-case hex
// digits.
func fanOut(name string) bool {
	return len(name) == 2 && lowerHex(name)
}

// lowerHex reports a name of lower-case hex digits only, as git names
// fan-out directories and loose objects.
func lowerHex(name string) bool {
	return name != "" && strings.IndexFunc(name, func(r rune) bool { return !('0' <= r && r <= '9' || 'a' <= r && r <= 'f') }) < 0
}

// walk resolves the absolute path p one component at a time, as the
// kernel does: a link is followed where it stands, ".." goes up from what
// is resolved so far, and a component after a file is ENOTDIR. It names
// the reason when any directory or link on the way is inside a root, the
// workspaces before any other: such a path does not count even when it
// cannot be resolved to the end.
func (c *checker) walk(p string) (string, Reason, error) {
	var hit Reason
	resolved, err := c.walkFrom(p, func(next string) {
		if reason := c.inRoot(next); reason == RemoteIsLocal || reason != "" && hit == "" {
			hit = reason
		}
	})
	if hit != "" {
		return "", hit, nil
	}
	return resolved, "", err
}

// walkFrom resolves p and calls on with every directory or link it
// passes, resolved up to it.
func (c *checker) walkFrom(p string, on func(next string)) (string, error) {
	if !filepath.IsAbs(p) {
		return "", errors.New("relative path " + p)
	}
	cur, rest, links := "/", p, 0
	for {
		rest = strings.TrimLeft(rest, "/")
		if rest == "" {
			return cur, nil
		}
		var name string
		name, rest, _ = strings.Cut(rest, "/")
		switch name {
		case ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, name)
		on(next)
		fi, err := os.Lstat(next)
		if err != nil {
			return "", err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			if links++; links > 40 {
				return "", errors.New("too many links in " + p)
			}
			target, err := os.Readlink(next)
			if err != nil {
				return "", err
			}
			if filepath.IsAbs(target) {
				cur = "/"
			}
			rest = target + "/" + rest
			continue
		}
		if !fi.IsDir() && strings.Trim(rest, "/") != "" {
			return "", &fs.PathError{Op: "walk", Path: next, Err: syscall.ENOTDIR}
		}
		cur = next
	}
}

// parseAlternates splits an objects/info/alternates file as git does: one
// path per line, "#" starts a comment line, and a line starting with a
// double quote is a C-quoted path, after which one more byte is skipped. A
// quoted path git cannot unquote is taken as it is, quotes and all.
func parseAlternates(s string) []string {
	var entries []string
	for len(s) > 0 {
		var entry string
		if s[0] == '"' {
			if v, n, ok := unquoteC(s); ok {
				entry, s = v, s[n:]
				if len(s) > 0 {
					s = s[1:]
				}
				if entry != "" {
					entries = append(entries, entry)
				}
				continue
			}
		}
		line, rest, _ := strings.Cut(s, "\n")
		if line != "" && line[0] != '#' {
			entry = line
			entries = append(entries, entry)
		}
		s = rest
	}
	return entries
}

// unquoteC unquotes a C-quoted string at the start of s the way git does,
// returning it and the number of bytes it took, closing quote included.
func unquoteC(s string) (string, int, bool) {
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		switch ch := s[i]; ch {
		case '"':
			return b.String(), i + 1, true
		case '\\':
			i++
			if i >= len(s) {
				return "", 0, false
			}
			switch e := s[i]; e {
			case '"', '\\':
				b.WriteByte(e)
			case 'a':
				b.WriteByte('\a')
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case 'v':
				b.WriteByte('\v')
			case '0', '1', '2', '3':
				if i+2 >= len(s) || s[i+1] < '0' || s[i+1] > '7' || s[i+2] < '0' || s[i+2] > '7' {
					return "", 0, false
				}
				b.WriteByte((e-'0')<<6 | (s[i+1]-'0')<<3 | (s[i+2] - '0'))
				i += 2
			default:
				return "", 0, false
			}
		default:
			b.WriteByte(ch)
		}
	}
	return "", 0, false
}

// missing reports an error that says a path is not there.
func missing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// inRoot names why a resolved path does not count, or "".
func (c *checker) inRoot(p string) Reason {
	if p == filepath.Join(c.root, Dir) || within(p, filepath.Join(c.root, Dir)) {
		return RemoteIsLocal
	}
	roots := append([]string{c.root}, c.r.OtherRoots...)
	for _, root := range roots {
		if resolved, err := filepath.EvalSymlinks(root); err == nil {
			root = resolved
		}
		if root = filepath.Clean(root); p == root || within(p, root) {
			return RemoteInRoot
		}
	}
	return ""
}

// localPath is the path a remote address names on this machine, the way
// git reads it: a file:// URL, or a path with no scheme and no host:
// before its first slash. A relative path is joined to dir, and a leading
// ~/ to $HOME, as text: nothing is cleaned, because ".." after a symlink
// goes up from the link's target. local is false for a remote address,
// and the path is "" for a local one that cannot be told.
func (c *checker) localPath(u, dir string) (p string, local bool) {
	switch {
	case strings.HasPrefix(u, "file://"):
		// git decodes %XX in the whole URL, then takes the host up to
		// the first slash (after a bracketed host's "]").
		p, err := url.PathUnescape(strings.TrimPrefix(u, "file://"))
		if err != nil {
			return "", true
		}
		from := 0
		if strings.HasPrefix(p, "[") {
			if end := strings.IndexByte(p, ']'); end > 0 {
				from = end
			}
		}
		i := strings.IndexByte(p[from:], '/')
		if i < 0 {
			return "", true
		}
		return p[from+i:], true
	case strings.Contains(u, "://"):
		return "", false
	}
	colon, slash := strings.IndexByte(u, ':'), strings.IndexByte(u, '/')
	if colon >= 0 && (slash < 0 || colon < slash) {
		return "", false // [user@]host:path
	}
	switch {
	case u == "~" || strings.HasPrefix(u, "~/"):
		// upload-pack expands it with the HOME git runs with.
		home := ""
		for _, kv := range c.r.Maker.gitEnv() {
			if v, ok := strings.CutPrefix(kv, "HOME="); ok {
				home = v
			}
		}
		if !filepath.IsAbs(home) {
			return "", true
		}
		return home + "/" + strings.TrimPrefix(u[1:], "/"), true
	case strings.HasPrefix(u, "~"): // ~user
		return "", true
	case filepath.IsAbs(u):
		return u, true
	case !filepath.IsAbs(dir):
		return "", true
	}
	return dir + "/" + u, true
}

// gitReads lists, resolved, every path git may read the repository at p
// from: p itself (a git directory, a .git file or a bundle), and p/.git,
// p.git/.git and p.git, which upload-pack also tries, and the git
// directory a .git file among them names. Trailing slashes are dropped
// first, as upload-pack drops them. A path that does not exist is left
// out, as git leaves it out; one that cannot be resolved is an error, and
// so is finding nothing: git may still read something there.
func gitReads(p string) ([]string, error) {
	for len(p) > 1 && strings.HasSuffix(p, "/") {
		p = p[:len(p)-1]
	}
	var reads []string
	resolve := func(q string) (string, bool, error) {
		r, err := filepath.EvalSymlinks(q)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
			return "", false, nil
		}
		return r, err == nil, err
	}
	for _, suffix := range []string{"", "/.git", ".git/.git", ".git"} {
		q := p + suffix
		r, ok, err := resolve(q)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		if reads, err = withCommonDir(reads, r); err != nil {
			return nil, err
		}
		gitdir, err := readGitfile(r)
		if err != nil {
			return nil, err
		}
		if gitdir == "" {
			continue
		}
		// git reads a relative gitdir from the directory the path names,
		// before it is resolved.
		if !filepath.IsAbs(gitdir) {
			gitdir = q[:strings.LastIndexByte(q, '/')+1] + gitdir
		}
		// A .git file naming nothing that exists is not followed by git
		// either, but it cannot be told what git would read instead.
		if r, ok, err = resolve(gitdir); err != nil {
			return nil, err
		} else if !ok {
			return nil, errors.New(".git file " + q + " names nothing")
		}
		if reads, err = withCommonDir(reads, r); err != nil {
			return nil, err
		}
	}
	if len(reads) == 0 {
		return nil, errors.New("nothing at " + p)
	}
	return reads, nil
}

// withCommonDir appends the resolved git directory r and, when r is a
// linked worktree's git directory, the common directory its commondir
// file names, where git reads the refs and objects.
func withCommonDir(reads []string, r string) ([]string, error) {
	reads = append(reads, r)
	b, err := os.ReadFile(filepath.Join(r, "commondir"))
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return reads, nil
	} else if err != nil {
		return nil, err
	}
	common := strings.TrimRight(string(b), "\r\n")
	if !filepath.IsAbs(common) {
		common = r + "/" + common
	}
	resolved, err := filepath.EvalSymlinks(common)
	if err != nil {
		return nil, err // git refuses a missing one too
	}
	return append(reads, resolved), nil
}

// readGitfile returns the git directory a .git file names, or "" for a
// directory or any other file.
func readGitfile(p string) (string, error) {
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return "", err
	}
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<16+1))
	if err != nil {
		return "", err
	}
	if !bytes.HasPrefix(b, []byte("gitdir: ")) {
		return "", nil
	}
	if len(b) > 1<<16 {
		return "", errors.New("long .git file " + p)
	}
	gitdir := strings.TrimRight(string(b[len("gitdir: "):]), "\r\n")
	if gitdir == "" {
		return "", errors.New(".git file " + p + " names nothing")
	}
	return gitdir, nil
}

// processes is step 4: no process has a file or its working directory in
// the workspace. lsof is asked on Linux and on macOS alike; a missing or
// failing lsof refuses, and so does one that does not report a directory
// this check holds open, the workspace itself: that shows that the names
// and the inode numbers lsof prints are the ones compared with. Files
// lsof cannot inspect refuse too, except for the bounded Linux policy
// described by unreadableProcess: even root may lack permission.
func (c *checker) processes() error {
	// Mirror pack pruning has no instance root and takes no lock.
	if c.root != "" {
		unlock, err := c.lockProcesses()
		if err != nil {
			return err
		}
		if c.keep {
			c.unlock = unlock
		} else {
			defer unlock()
		}
		if c.r.inProcessCheck != nil {
			c.r.inProcessCheck()
		}
	}
	top, ok := lsofName(c.top)
	if !ok {
		return &Refusal{Reason: UnknownUse, Detail: "lsof's names cannot be compared with " + strconv.Quote(c.top)}
	}
	held, err := os.Open(c.top)
	if err != nil {
		return c.unreadable(c.top, err)
	}
	defer held.Close()
	st, err := held.Stat()
	if err != nil {
		return c.unreadable(c.top, err)
	}
	topID, _ := fileIDOf(st)
	self, heldFD := strconv.Itoa(os.Getpid()), strconv.Itoa(int(held.Fd()))

	// A descriptor may close while lsof reads it. Discard an incomplete
	// proof and try the whole step again, at most three times. On the last
	// attempt, such a descriptor is read again from procfs instead
	// (descriptorAgain). Permission failures are not transient and still
	// refuse immediately, unless the process or thread they name has exited
	// since (see unreadableProcess).
	for attempt := 0; ; attempt++ {
		// lsof is asked before and after the workspace is read: before, what a
		// process uses then is still found where it makes directories and goes on
		// in them; after, what it says is as new as it can be.
		before, err := c.lsof()
		if err != nil {
			return err
		}
		in, err := c.contents()
		if err != nil {
			return err
		}
		after, err := c.lsof()
		if err != nil {
			return err
		}
		retry := false
		for _, open := range [][]openFile{before, after} {
			seen := false
			// On Linux each thread but the first is reported on its own, and may
			// have its own working directory and open files.
			threadSeen := runtime.GOOS != "linux"
			for _, f := range open {
				if f.kind == "unknown" || f.fd == "NOFD" {
					if attempt < 2 && f.vanished() {
						retry = true
						continue
					}
					// A process that keeps opening and closing descriptors may
					// close a different one during each attempt: on the last,
					// ask procfs again.
					if checked, err := c.descriptorAgain(f, in); checked {
						if err != nil {
							return err
						}
						continue
					}
					ignore, command, gone := c.unreadableProcess(f, attempt == 2)
					if gone {
						retry = true
						continue
					}
					if ignore {
						continue
					}
					detail := "lsof cannot inspect what " + f.use()
					if command != "" {
						detail += " (command " + strconv.Quote(command) + ")"
					}
					return &Refusal{Reason: UnknownUse, Detail: detail}
				}
				id, hasID := f.id()
				if f.name == top || strings.HasPrefix(f.name, top+"/") || strings.HasPrefix(f.name, top+" ") {
					if f.pid == self && f.fd == heldFD {
						if !hasID || id != topID {
							return &Refusal{Reason: UnknownUse, Detail: "lsof does not say which file it is that this check holds open"}
						}
						seen = seen || f.thread == ""
						threadSeen = threadSeen || f.thread != ""
						continue
					}
					return &Refusal{Reason: InUse, Detail: f.use()}
				}
				if !hasID && (f.kind == "REG" || f.kind == "DIR") {
					return &Refusal{Reason: UnknownUse, Detail: "lsof does not say which file it is that " + f.use()}
				}
				if there, ok := in[id]; hasID && ok && there.all() {
					return &Refusal{Reason: InUse, Detail: f.use() + ", which is " + there.rel}
				}
			}
			if !seen {
				return &Refusal{Reason: UnknownUse, Detail: "lsof does not report the workspace, which this check holds open"}
			}
			if !threadSeen {
				return &Refusal{Reason: UnknownUse, Detail: "lsof does not report what each thread has open"}
			}
		}
		if retry {
			continue
		}
		return nil
	}
}

// lsof is every file that lsof reports.
func (c *checker) lsof() ([]openFile, error) {
	// -w suppresses unreadable files and may hide an entire process.
	args := []string{"-n", "-P"}
	if uid := os.Geteuid(); runtime.GOOS == "linux" {
		// lsof lists the threads of every process when no process is selected;
		// with -K, or -K and -u, it leaves out those with one thread only.
		args = append(args, "-F0pKftDin")
	} else if args = append(args, "-F0pftDin"); uid != 0 {
		args = append(args, "-u", strconv.Itoa(uid))
	}
	cmd := exec.CommandContext(c.ctx, "lsof", args...)
	cmd.Dir = "/"
	// How lsof prints a byte that is not ASCII depends on the locale.
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, &Refusal{Reason: UnknownUse, Detail: "lsof: " + lastLines(stderr.String(), 3, err.Error())}
	}
	var open []openFile
	pid, thread := "", ""
	for _, set := range strings.Split(stdout.String(), "\x00\n") {
		f := openFile{pid: pid, thread: thread}
		for _, field := range strings.Split(set, "\x00") {
			if field == "" {
				continue
			}
			switch v := field[1:]; field[0] {
			case 'p':
				pid, thread = v, ""
				f.pid, f.thread = v, ""
			case 'K':
				thread = v
				f.thread = v
			case 'f':
				f.fd = v
			case 't':
				f.kind = v
			case 'D':
				f.dev = v
			case 'i':
				f.ino = v
			case 'n':
				f.name = v
			}
		}
		open = append(open, f)
	}
	return open, nil
}

// contents is every file and directory of the workspace, itself included,
// by what it is whatever its path, as through a bind mount.
func (c *checker) contents() (map[fileID]inside, error) {
	in := map[fileID]inside{}
	err := filepath.WalkDir(c.top, func(p string, d fs.DirEntry, err error) error {
		if err == nil {
			err = c.ctx.Err()
		}
		var st fs.FileInfo
		if err == nil {
			st, err = d.Info()
		}
		if err != nil {
			return c.unreadable(p, err)
		}
		id, links := fileIDOf(st)
		rel, _ := filepath.Rel(c.top, p)
		in[id] = inside{rel: rel, dir: d.IsDir(), links: links, names: in[id].names + 1}
		return nil
	})
	return in, err
}

// inside is a file or directory of the workspace: one of its names, how many
// of them the workspace has, and how many there are.
type inside struct {
	rel          string
	dir          bool
	names, links uint64
}

// all is whether the workspace has all its names. A file with one outside, a
// hard link, may be open under that one, as of a package store.
func (i inside) all() bool { return i.dir || i.names >= i.links }

// openFile is a file that lsof reports, with the fields as it prints them.
type openFile struct{ pid, thread, fd, kind, dev, ino, name string }

// vanished recognizes a missing Linux procfs lookup.
// It requests a new complete process proof, not a process-exit finding.
func (f openFile) vanished() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	if pid, err := strconv.ParseUint(f.pid, 10, 64); err == nil && pid > 0 &&
		strconv.FormatUint(pid, 10) == f.pid && f.thread == "" &&
		f.name == "/proc/"+f.pid+"/exe (readlink: No such file or directory)" {
		return true
	}
	if _, err := strconv.ParseUint(f.fd, 10, 64); err != nil {
		return false
	}
	return f.closedInLookup()
}

// closedInLookup recognizes the name lsof prints for a descriptor that closed
// while it read it from procfs: readlink found nothing, or readlink found a
// target and the stat after it found nothing. The latter is the target
// followed by " (stat: No such file or directory)", sometimes after
// " lstat: No such file or directory)". Any other error, also one before
// these, is unfamiliar.
func (f openFile) closedInLookup() bool {
	const missing = "No such file or directory"
	if f.name == "/proc/"+f.descriptor()+" (readlink: "+missing+")" {
		return true
	}
	target, ok := strings.CutSuffix(f.name, " (stat: "+missing+")")
	target = strings.TrimSuffix(target, " lstat: "+missing+")")
	return ok && target != "" && !strings.Contains(target, "stat: ") && !strings.Contains(target, "readlink: ")
}

// descriptor is where procfs has the file descriptor f, below /proc.
func (f openFile) descriptor() string {
	p := f.pid
	if f.thread != "" {
		p += "/task/" + f.thread
	}
	return p + "/fd/" + f.fd
}

// descriptorAgain reads from procfs again a descriptor that lsof found closed
// in a Linux procfs lookup, and checks what it now refers to against the
// workspace, whose contents are in. checked is false for any other record.
// A descriptor that still does not exist holds nothing. One that exists
// refuses when it is in the workspace or cannot be read.
func (c *checker) descriptorAgain(f openFile, in map[fileID]inside) (checked bool, err error) {
	canonical := func(s string) bool {
		n, err := strconv.ParseUint(s, 10, 32)
		return err == nil && strconv.FormatUint(n, 10) == s
	}
	if runtime.GOOS != "linux" || !canonical(f.pid) || f.pid == "0" || f.thread != "" && (!canonical(f.thread) || f.thread == "0") ||
		!canonical(f.fd) || !f.closedInLookup() {
		return false, nil
	}
	proc := c.procRoot
	if proc == "" {
		proc = "/proc"
	}
	p := filepath.Join(proc, f.descriptor())
	refuse := func(err error) error {
		return &Refusal{Reason: UnknownUse, Detail: "cannot read again what " + f.use() + ": " + err.Error()}
	}
	target, err := os.Readlink(p)
	if errors.Is(err, fs.ErrNotExist) && f.thread != "" {
		// The thread may have exited; its descriptors are usually its
		// process's too.
		p = filepath.Join(proc, f.pid, "fd", f.fd)
		target, err = os.Readlink(p)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return true, refuse(err)
	}
	use := openFile{pid: f.pid, thread: f.thread, name: target}.use() + " (read again from procfs)"
	// A deleted file's name ends in " (deleted)".
	if target == c.top || within(target, c.top) || strings.HasPrefix(target, c.top+" ") {
		return true, &Refusal{Reason: InUse, Detail: use}
	}
	st, err := os.Stat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return true, refuse(err)
	}
	id, _ := fileIDOf(st)
	if there, ok := in[id]; ok && there.all() {
		return true, &Refusal{Reason: InUse, Detail: use + ", which is " + there.rel}
	}
	return true, nil
}

func (f openFile) use() string {
	who := "process " + f.pid
	if f.thread != "" {
		who += ", thread " + f.thread + ","
	}
	return who + " uses " + f.name
}

// id is the file's identity; ok is false when lsof prints none, as of a
// socket.
func (f openFile) id() (id fileID, ok bool) {
	dev, err1 := strconv.ParseUint(f.dev, 0, 64)
	ino, err2 := strconv.ParseUint(f.ino, 10, 64)
	return fileID{uint32(dev), ino}, err1 == nil && err2 == nil
}

// fileID is which file it is, under whatever path. The device is cut to the
// 32 bits that macOS has, where its sign says how it is printed.
type fileID struct {
	dev uint32
	ino uint64
}

// fileIDOf is the identity of a file and the number of its names.
func fileIDOf(st fs.FileInfo) (id fileID, links uint64) {
	sys := st.Sys().(*syscall.Stat_t)
	return fileID{uint32(sys.Dev), sys.Ino}, uint64(sys.Nlink)
}

// lsofName is how lsof prints the path p in the C locale: a byte that is not
// ASCII as \xNN, a backslash as two. ok is false when p has a control
// character: how lsof prints one depends on where it read the path, and it
// cuts the path of a mapped file at a tab.
func lsofName(p string) (name string, ok bool) {
	var b strings.Builder
	for i := 0; i < len(p); i++ {
		switch ch := p[i]; {
		case ch < 0x20 || ch == 0x7f:
			return "", false
		case ch >= 0x80:
			fmt.Fprintf(&b, `\x%02x`, ch)
		case ch == '\\':
			b.WriteString(`\\`)
		default:
			b.WriteByte(ch)
		}
	}
	return b.String(), true
}

// inputAll runs git with stdin and returns what it printed.
func (g reader) inputAll(ctx context.Context, stdin string, args ...string) (out, errs string, err error) {
	full := append(append([]string{"-C", g.dir, "-c", "core.fsmonitor=false"}, g.extra...), args...)
	cmd := gitCommand(ctx, full...)
	cmd.Env = g.env
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", "", fmt.Errorf("workspace: git %s: %s", args[0], lastLines(redact(stderr.String()), 3, redactErr(err)))
	}
	return stdout.String(), stderr.String(), nil
}

// listed are those of the ids that what stdin names reaches.
func (g reader) listed(ctx context.Context, ids []string, stdin string) (map[string]bool, error) {
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	found, _, err := g.picked(ctx, func(id string) bool { return wanted[id] }, stdin, "rev-list", "--objects", "--no-object-names", "--stdin")
	return found, err
}

// picked are the lines git prints that keep takes, and what it says on stderr.
// The list may be long, and only some of it is kept.
func (g reader) picked(ctx context.Context, keep func(string) bool, stdin string, args ...string) (map[string]bool, string, error) {
	cmd := gitCommand(ctx, append(append([]string{"-C", g.dir, "-c", "core.fsmonitor=false"}, g.extra...), args...)...)
	cmd.Env = g.env
	cmd.Stdin = strings.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		return nil, "", fmt.Errorf("workspace: git %s: %w", args[0], err)
	}
	found := map[string]bool{}
	lines := bufio.NewScanner(stdout)
	for lines.Scan() {
		if line := lines.Text(); keep(line) {
			found[line] = true
		}
	}
	err = lines.Err()
	if werr := cmd.Wait(); err == nil {
		err = werr
	}
	if err != nil {
		return nil, "", fmt.Errorf("workspace: git %s: %s", args[0], lastLines(redact(stderr.String()), 3, redactErr(err)))
	}
	return found, stderr.String(), nil
}
