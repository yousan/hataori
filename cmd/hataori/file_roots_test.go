package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/store"
)

// fileRootsFixture is an instance with a confined thread 1 (session 1),
// whose directory is the scope's, and an ordinary thread 2 (session 2);
// session 1 has a state file and an attachment.
type fileRootsFixture struct {
	root, scope, ws, stateFile, attachment string
	dirs                                   map[control.ThreadID]string
	roots                                  func(context.Context, control.ThreadID, int64) ([]string, error)
}

func newFileRootsFixture(t *testing.T) *fileRootsFixture {
	t.Helper()
	plainMounts(t)
	ctx := context.Background()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, q := range []string{
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at, confined) VALUES (1, 's', 'own', 'owner', 'idle', 0, 0, 1)`,
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (2, 's', 'work', 'owner', 'idle', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (1, 1, 'fixture', 'idle', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (2, 2, 'fixture', 'idle', 0, 0)`,
	} {
		if _, err := st.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	f := &fileRootsFixture{root: root, scope: filepath.Join(root, "scopes", "s"), ws: filepath.Join(root, "workspaces", "2")}
	attachments := filepath.Join(runner.StateDir(root, 1), "attachments")
	for _, d := range []string{f.scope, f.ws, attachments, runner.StateDir(root, 2)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	f.stateFile = filepath.Join(runner.StateDir(root, 1), "state.json")
	f.attachment = filepath.Join(attachments, "given.txt")
	for _, p := range []string{f.stateFile, f.attachment, filepath.Join(f.scope, "report.txt")} {
		if err := os.WriteFile(p, []byte("marker"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.dirs = map[control.ThreadID]string{1: f.scope, 2: f.ws}
	f.roots = fileRoots(st, func(_ context.Context, id control.ThreadID) (string, error) {
		if d, ok := f.dirs[id]; ok {
			return d, nil
		}
		return "", errors.New("no workspace")
	}, root)
	return f
}

// plainMounts makes confinedFileRoots see one local disk mounted at the
// root and nothing else, so its tests do not depend on where the test's
// directories are mounted: a container's overlay is refused, and
// TestConfinedFileRootsRefuseAPrivateDirectoryThroughAMount covers mounts.
func plainMounts(t *testing.T) {
	t.Helper()
	old := listMounts
	listMounts = func() ([]fileMount, error) {
		return []fileMount{{dev: "8:1", root: "/", point: "/"}}, nil
	}
	t.Cleanup(func() { listMounts = old })
}

// inside reports whether p, symbolic links resolved, is below one of roots.
func inside(t *testing.T, p string, roots []string) bool {
	t.Helper()
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range roots {
		rr, err := filepath.EvalSymlinks(r)
		if err != nil {
			continue
		}
		if rel, err := filepath.Rel(rr, real); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func TestConfinedThreadFileRootsHoldNoSessionState(t *testing.T) {
	f := newFileRootsFixture(t)
	ctx := context.Background()
	roots, err := f.roots(ctx, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(f.scope)
	if !slices.Equal(roots, []string{real}) {
		t.Fatalf("roots %v, want only the scope's directory %s", roots, real)
	}
	if !inside(t, filepath.Join(f.scope, "report.txt"), roots) {
		t.Fatal("the scope's file is not under the roots")
	}
	for _, p := range []string{f.stateFile, f.attachment} {
		if inside(t, p, roots) {
			t.Fatalf("%s is under the confined roots %v", p, roots)
		}
	}
}

// An ordinary thread keeps its workspace and its session's directory.
func TestOrdinaryThreadFileRootsAreUnchanged(t *testing.T) {
	f := newFileRootsFixture(t)
	roots, err := f.roots(context.Background(), 2, 2)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{f.ws, runner.StateDir(f.root, 2)}; !slices.Equal(roots, want) {
		t.Fatalf("roots %v, want %v", roots, want)
	}
}

// A session that is not the thread's, or that is not stored, gives no
// roots: neither policy is chosen for it.
func TestFileRootsRefuseASessionThatIsNotTheThreads(t *testing.T) {
	f := newFileRootsFixture(t)
	for _, c := range []struct {
		thread  control.ThreadID
		session int64
	}{{1, 2}, {2, 1}, {1, 99}, {99, 1}} {
		roots, err := f.roots(context.Background(), c.thread, c.session)
		if !errors.Is(err, errFileOwner) || roots != nil {
			t.Errorf("thread %d session %d: roots %v, err %v; want errFileOwner", c.thread, c.session, roots, err)
		}
	}
}

// A confined thread's directory that is, through a symbolic link or not, a
// private tree, holds one, or lies in one, or that cannot be proved, gives
// no roots.
func TestConfinedFileRootsRefuseOverlapsAndUnprovedDirectories(t *testing.T) {
	f := newFileRootsFixture(t)
	link := func(name, to string) string {
		p := filepath.Join(t.TempDir(), name)
		if err := os.Symlink(to, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	inState := filepath.Join(f.root, "state", "elsewhere")
	if err := os.Mkdir(inState, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{
		"the session's directory":            runner.StateDir(f.root, 1),
		"the attachments":                    filepath.Join(runner.StateDir(f.root, 1), "attachments"),
		"another session's directory":        runner.StateDir(f.root, 2),
		"a directory in the state tree":      inState,
		"the state tree":                     filepath.Join(f.root, "state"),
		"the instance, holding the state":    f.root,
		"a link to the session's directory":  link("session", runner.StateDir(f.root, 1)),
		"a link to the attachments":          link("attachments", filepath.Join(runner.StateDir(f.root, 1), "attachments")),
		"a link to the instance":             link("instance", f.root),
		"a directory spelled through ..":     filepath.Join(f.scope, "..", "..", "state"),
		"a directory that is not there":      filepath.Join(f.root, "scopes", "missing"),
		"a relative path":                    "scopes/s",
		"a file":                             filepath.Join(f.scope, "report.txt"),
		"a link to a directory not there":    link("dangling", filepath.Join(f.root, "nowhere")),
		"a link into the session's state":    link("deep", filepath.Join(runner.StateDir(f.root, 1), "attachments", ".")),
		"the state tree, through its parent": filepath.Join(f.root, "scopes", "..", "state", "sessions"),
	} {
		f.dirs[1] = dir
		roots, err := f.roots(context.Background(), 1, 1)
		if err == nil || roots != nil {
			t.Errorf("%s: roots %v, want a refusal", name, roots)
		}
	}
}

// The same directory spelled through a symbolic link is the same
// directory: it is accepted, and the root given is its own spelling.
func TestConfinedFileRootThroughALinkIsTheDirectoryItself(t *testing.T) {
	f := newFileRootsFixture(t)
	p := filepath.Join(t.TempDir(), "scope")
	if err := os.Symlink(f.scope, p); err != nil {
		t.Fatal(err)
	}
	f.dirs[1] = p
	roots, err := f.roots(context.Background(), 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(f.scope)
	if !slices.Equal(roots, []string{real}) {
		t.Fatalf("roots %v, want %s", roots, real)
	}
}

// A missing state tree cannot be proved apart from the directory, so it
// refuses rather than taking an empty exclusion as none.
func TestConfinedFileRootsRefuseWithoutAStateTree(t *testing.T) {
	plainMounts(t)
	if _, err := confinedFileRoots(t.TempDir(), t.TempDir(), 1); !errors.Is(err, chat.ErrConfinedFileRoots) {
		t.Fatalf("err %v, want a refusal", err)
	}
}

func TestDirIdentityIsTheSameThroughAnyLink(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "a", "b")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(sub, link); err != nil {
		t.Fatal(err)
	}
	a, _ := dirIdentity(sub)
	b, _ := dirIdentity(link)
	parent, _ := dirIdentity(filepath.Join(dir, "a"))
	if a.Observation != chat.FileRootVerified || !slices.Equal(a.Lineage, b.Lineage) {
		t.Fatalf("identities %+v and %+v, want the same verified one", a, b)
	}
	if !slices.Equal(a.Lineage[:len(a.Lineage)-1], parent.Lineage) {
		t.Fatalf("lineage %v does not continue its parent's %v", a.Lineage, parent.Lineage)
	}
	for _, id := range a.Lineage {
		if strings.Contains(id, string(filepath.Separator)) {
			t.Fatalf("lineage %v names a path", a.Lineage)
		}
	}
}

// On macOS a directory behind a firmlink has two spellings, /private/var
// and /System/Volumes/Data/private/var. A thread's directory spelled one
// way and the instance the other is still the same tree: its files are
// published, and the state behind the other spelling is still refused.
func TestConfinedFileRootsAcrossFirmlinkSpellings(t *testing.T) {
	f := newFileRootsFixture(t)
	real, err := filepath.EvalSymlinks(f.scope)
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join("/System/Volumes/Data", real)
	if _, err := os.Stat(data); err != nil {
		t.Skip("the instance is not behind a firmlink here:", err)
	}
	a, _ := dirIdentity(real)
	b, _ := dirIdentity(data)
	if a.Observation != chat.FileRootVerified || !slices.Equal(a.Lineage, b.Lineage) {
		t.Fatalf("identities %+v and %+v, want the same verified one", a, b)
	}
	f.dirs[1] = data
	roots, err := f.roots(context.Background(), 1, 1)
	if err != nil || len(roots) != 1 {
		t.Fatalf("roots %v, err %v; want the scope's directory", roots, err)
	}
	stateReal, _ := filepath.EvalSymlinks(runner.StateDir(f.root, 1))
	f.dirs[1] = filepath.Join("/System/Volumes/Data", stateReal)
	if roots, err := f.roots(context.Background(), 1, 1); err == nil {
		t.Fatalf("the session's directory through the firmlink gave roots %v", roots)
	}
}

// A private directory reached through a link lies outside the state tree,
// where neither the tree's nor this session's identity covers it.
func TestConfinedFileRootsRefuseSessionsOutsideTheStateTree(t *testing.T) {
	for name, layout := range map[string]func(t *testing.T, root, elsewhere string) string{
		"the sessions directory is a link": func(t *testing.T, root, elsewhere string) string {
			mkdirs(t, filepath.Join(elsewhere, "1"), filepath.Join(elsewhere, "2"))
			link(t, elsewhere, filepath.Join(root, "state", "sessions"))
			return filepath.Join(elsewhere, "2")
		},
		"another session's directory is a link": func(t *testing.T, root, elsewhere string) string {
			mkdirs(t, runner.StateDir(root, 1))
			link(t, elsewhere, runner.StateDir(root, 2))
			return elsewhere
		},
		"another session's attachments are a link": func(t *testing.T, root, elsewhere string) string {
			mkdirs(t, runner.StateDir(root, 1), runner.StateDir(root, 2))
			link(t, elsewhere, filepath.Join(runner.StateDir(root, 2), "attachments"))
			return elsewhere
		},
		"this session's directory is a link": func(t *testing.T, root, elsewhere string) string {
			mkdirs(t, filepath.Join(elsewhere, "attachments"), filepath.Dir(runner.StateDir(root, 1)))
			link(t, elsewhere, runner.StateDir(root, 1))
			return filepath.Join(t.TempDir(), "scope")
		},
	} {
		t.Run(name, func(t *testing.T) {
			plainMounts(t)
			root, elsewhere := t.TempDir(), filepath.Join(t.TempDir(), "elsewhere")
			mkdirs(t, filepath.Join(root, "state"))
			dir := layout(t, root, elsewhere)
			mkdirs(t, dir)
			if roots, err := confinedFileRoots(root, dir, 1); !errors.Is(err, chat.ErrConfinedFileRoots) {
				t.Fatalf("roots %v, %v; want a refusal", roots, err)
			}
		})
	}
}

func mkdirs(t *testing.T, dirs ...string) {
	t.Helper()
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func link(t *testing.T, target, name string) {
	t.Helper()
	mkdirs(t, target, filepath.Dir(name))
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}
