package workspace

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yousan/hataori/internal/core"
)

// Probe the actual fixture filesystem, not the runner's OS label. Darwin must
// provide both capabilities; other platforms may skip these platform proofs.
func trashCollisionCapability(t *testing.T, root string) {
	t.Helper()
	probe := filepath.Join(root, "capability")
	if err := os.Mkdir(probe, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"Case", "case"}, {"caf\u00e9", "cafe\u0301"}} {
		first := filepath.Join(probe, pair[0])
		if err := os.WriteFile(first, []byte("probe"), 0o600); err != nil {
			t.Fatal(err)
		}
		a, err := os.Lstat(first)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.Lstat(filepath.Join(probe, pair[1]))
		if errors.Is(err, fs.ErrNotExist) {
			if runtime.GOOS == "darwin" || os.Getenv("HATAORI_TRASH_PROOF_REQUIRED") == "1" {
				t.Fatalf("required filesystem alias capability absent: %q / %q", pair[0], pair[1])
			}
			t.Skipf("filesystem does not alias %q / %q; not collision evidence", pair[0], pair[1])
		}
		if err != nil || !os.SameFile(a, b) {
			t.Fatalf("filesystem alias identity: %q / %q: %v", pair[0], pair[1], err)
		}
	}
	t.Log("trash collision capability: case-insensitive=true canonical-unicode=true")
}

func TestTrashCollisionFilesystemCapability(t *testing.T) {
	trashCollisionCapability(t, t.TempDir())
}

func trashCollisionPlacement(t *testing.T, dir string) core.Placement {
	t.Helper()
	info, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	dev, ino, ok := identity(info)
	if !ok || ino == 0 || !info.IsDir() {
		t.Fatal("fixture has no directory identity")
	}
	return core.Placement{Dir: dir, Dev: dev, Inode: ino}
}

func trashCollisionFixture(t *testing.T, capability bool) *removal {
	t.Helper()
	if capability {
		trashCollisionCapability(t, t.TempDir())
	}
	x := newRemoval(t)
	if capability {
		trashCollisionCapability(t, x.tmp)
	}
	numeric := Path(x.root, 73)
	if numeric != filepath.Join(x.root, Dir, "73") || Segment("73") != "73" {
		t.Fatal("numeric workspace path changed")
	}
	if err := os.Rename(x.clone, numeric); err != nil {
		t.Fatal(err)
	}
	x.clone = numeric
	if err := os.Mkdir(filepath.Join(x.root, TrashDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(x.tmp, "sentinel"), []byte("unrelated only copy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return x
}

// A real local Git clone with work absent from its disposable bare origin.
func trashCollisionWork(t *testing.T, x *removal, dir string) {
	t.Helper()
	x.git(x.tmp, "clone", "-q", x.bare, dir)
	x.commit(dir, "only-local-commit")
	if got := x.git(dir, "rev-list", "--count", "origin/main..HEAD"); got != "1" {
		t.Fatalf("fixture needs exactly one unpushed commit, got %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "untracked"), []byte("untracked only copy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := x.git(dir, "ls-files", "--others", "--exclude-standard"); got != "untracked" {
		t.Fatalf("fixture untracked file: %q", got)
	}
}

func trashCollisionUnchanged(t *testing.T, root string, before map[string]string) {
	t.Helper()
	if !maps.Equal(before, treeSnapshot(t, root)) {
		t.Fatal("trash collision refusal changed fixture data, Git objects/refs, or sentinel")
	}
}

// The caller's recorded inode belongs to another workspace. A case alias must
// not grant purge authority over the existing trash entry's only-copy work.
func TestTrashCollisionCasePurgeIdentity(t *testing.T) {
	for _, pair := range [][2]string{{"worker-Case", "worker-case"}, {"worker-case", "worker-Case"}} {
		t.Run(pair[0], func(t *testing.T) {
			x := trashCollisionFixture(t, true)
			entry := filepath.Join(x.root, TrashDir, pair[0])
			trashCollisionWork(t, x, entry)
			p := trashCollisionPlacement(t, x.clone)
			before := treeSnapshot(t, x.tmp)
			err := x.r.PurgeRegistered(filepath.Join(x.root, TrashDir, pair[1]), p)
			if err == nil {
				t.Log("negative control outcome: case alias purge accepted")
			}
			if err == nil || err.Error() != "workspace: registered purge identity changed" {
				t.Errorf("case alias purge: %v; want registered purge identity refusal", err)
			}
			trashCollisionUnchanged(t, x.tmp, before)
		})
	}
}

// Unicode handles are outside the existing opaque-name contract. Even a
// matching inode must not make a canonically equivalent spelling admissible.
//
// This tests the canonical-name location contract, not inode identity: the
// placement carries the entry's own inode, so without the opaque-name guard
// the purge would reach the right directory under a second spelling. The
// identity check against a different inode is TestTrashCollisionCasePurgeIdentity.
func TestTrashCollisionUnicodePurgeLocation(t *testing.T) {
	for _, pair := range [][2]string{{"worker-caf\u00e9", "worker-cafe\u0301"}, {"worker-cafe\u0301", "worker-caf\u00e9"}} {
		t.Run(pair[0], func(t *testing.T) {
			x := trashCollisionFixture(t, true)
			entry := filepath.Join(x.root, TrashDir, pair[0])
			trashCollisionWork(t, x, entry)
			p := trashCollisionPlacement(t, entry)
			p.Dir = x.clone
			before := treeSnapshot(t, x.tmp)
			err := x.r.PurgeRegistered(filepath.Join(x.root, TrashDir, pair[1]), p)
			if err == nil {
				t.Log("negative control outcome: Unicode alias purge accepted")
			}
			if err == nil || err.Error() != "workspace: invalid registered purge location" {
				t.Errorf("Unicode alias purge: %v; want registered purge location refusal", err)
			}
			trashCollisionUnchanged(t, x.tmp, before)
		})
	}
}

func TestTrashCollisionUnicodeRemovalLocation(t *testing.T) {
	for _, pair := range [][2]string{{"worker-caf\u00e9", "worker-cafe\u0301"}, {"worker-cafe\u0301", "worker-caf\u00e9"}} {
		t.Run(pair[0], func(t *testing.T) {
			x := trashCollisionFixture(t, true)
			trashCollisionWork(t, x, filepath.Join(x.root, TrashDir, pair[0]))
			p := trashCollisionPlacement(t, x.clone)
			before := treeSnapshot(t, x.tmp)
			err := x.r.RemoveRegistered(context.Background(), x.clone, filepath.Join(x.root, TrashDir, pair[1]), p)
			if errors.Is(err, fs.ErrExist) {
				t.Log("negative control outcome: Unicode alias reached exclusive rename")
			}
			if err == nil || err.Error() != "workspace: invalid registered removal identity/location" {
				t.Errorf("Unicode alias removal: %v; want registered removal location refusal", err)
			}
			trashCollisionUnchanged(t, x.tmp, before)
		})
	}
}

func TestTrashCollisionCaseRemovalNoReplace(t *testing.T) {
	for _, kind := range []string{"empty", "only-copy-work"} {
		t.Run(kind, func(t *testing.T) {
			x := trashCollisionFixture(t, true)
			entry := filepath.Join(x.root, TrashDir, "worker-Case")
			if kind == "empty" {
				if err := os.Mkdir(entry, 0o700); err != nil {
					t.Fatal(err)
				}
				trashCollisionWork(t, x, filepath.Join(x.root, TrashDir, "worker-unrelated"))
			} else {
				trashCollisionWork(t, x, entry)
			}
			p := trashCollisionPlacement(t, x.clone)
			existing := trashCollisionPlacement(t, entry)
			// Complete the real proof before taking the snapshot so Git's first
			// index refresh is not mistaken for lost work. No proof is stubbed.
			if err := x.r.Check(context.Background(), x.clone); err != nil {
				t.Fatalf("clean fixture removal proof: %v", err)
			}
			before := treeSnapshot(t, x.tmp)
			err := x.r.RemoveRegistered(context.Background(), x.clone, filepath.Join(x.root, TrashDir, "worker-case"), p)
			if err == nil {
				t.Log("negative control outcome: case alias removal accepted")
			}
			if !errors.Is(err, fs.ErrExist) {
				t.Errorf("case alias removal: %v; want exclusive rename refusal", err)
			}
			if !samePlacement(entry, existing) || !samePlacement(x.clone, p) {
				t.Error("source or existing trash inode changed")
			}
			trashCollisionUnchanged(t, x.tmp, before)
		})
	}
}

// Legacy numeric lookup stays byte-for-byte compatible. Set up the retained
// entry directly, as existing restore fixtures do for work added in trash.
func TestTrashCollisionNumericPaths(t *testing.T) {
	x := trashCollisionFixture(t, false)
	entry := filepath.Join(x.root, TrashDir, "20260101T000000Z-0123abcd-73")
	trashCollisionWork(t, x, entry)
	before := treeSnapshot(t, x.tmp)
	got, err := x.r.Trashed(73, x.clone)
	if err != nil || got != entry {
		t.Fatalf("numeric trash lookup: %q, %v; want unchanged entry", got, err)
	}
	got, err = x.r.Trashed(74, Path(x.root, 74))
	if err != nil || got != "" {
		t.Fatalf("another numeric workspace found the entry: %q, %v", got, err)
	}
	trashCollisionUnchanged(t, x.tmp, before)
}
