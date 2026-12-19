package workspace

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/core"
)

// All fixtures live under t.TempDir. Prepare trash by moving the fixture
// directly: this proof exercises restore, not removal or host process discovery.
func restoreCollisionFixture(t *testing.T, registered bool) (*removal, string) {
	t.Helper()
	x := newRemoval(t)
	x.commit(x.clone, "unpushed")
	x.write("untracked", "only in this checkout\n")
	if got := x.git(x.clone, "rev-list", "--count", "origin/main..HEAD"); got != "1" {
		t.Fatalf("fixture must have one unpushed commit: %q", got)
	}
	name := "20260101T000000Z-0000abcd-7"
	if registered {
		name = "worker-restore"
	}
	entry := filepath.Join(x.root, TrashDir, name)
	if err := os.MkdirAll(filepath.Dir(entry), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(x.clone, entry); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(x.root, "sentinel"), []byte("unrelated\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return x, entry
}

func restoreCollisionPlacement(t *testing.T, source, target string) core.Placement {
	t.Helper()
	info, err := os.Lstat(source)
	if err != nil {
		t.Fatal(err)
	}
	dev, ino, ok := identity(info)
	if !ok || ino == 0 {
		t.Fatal("fixture has no directory identity")
	}
	return core.Placement{Dir: target, Dev: dev, Inode: ino}
}

func restoreCollisionPreserved(t *testing.T, root string, before map[string]string, identities map[string]core.Placement) {
	t.Helper()
	if !maps.Equal(before, treeSnapshot(t, root)) {
		t.Error("restore changed fixture contents, including sentinel or Git/untracked data")
	}
	for path, p := range identities {
		if !samePlacement(path, p) {
			t.Errorf("restore replaced or moved directory %s", filepath.Base(path))
		}
	}
}

// Probe under the same temporary-directory base used by the fixtures. The
// hosted proof sets the required flag: missing capability must fail there,
// never become a green skip.
func restoreCollisionCapability(t *testing.T, root string) {
	t.Helper()
	probe := filepath.Join(root, "capability")
	if err := os.Mkdir(probe, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"Case", "case"}, {"caf\u00e9", "cafe\u0301"}} {
		first, second := filepath.Join(probe, pair[0]), filepath.Join(probe, pair[1])
		if err := os.WriteFile(first, []byte("probe"), 0o600); err != nil {
			t.Fatal(err)
		}
		a, err := os.Stat(first)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.Stat(second)
		if errors.Is(err, os.ErrNotExist) || err == nil && !os.SameFile(a, b) {
			if os.Getenv("HATAORI_RESTORE_COLLISION_REQUIRED") == "1" {
				t.Fatalf("required case/canonical-Unicode alias capability absent for %q/%q", pair[0], pair[1])
			}
			t.Skip("filesystem lacks case/canonical-Unicode alias capability; not collision evidence")
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Log("RESTORE_CAPABILITY case-insensitive=true canonical-unicode-alias=true")
}

func restoreCollisionOccupied(t *testing.T, registered bool, wanted, occupied string, empty bool) {
	t.Helper()
	x, entry := restoreCollisionFixture(t, registered)
	target, other := filepath.Join(x.root, Dir, wanted), filepath.Join(x.root, Dir, occupied)
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if !empty {
		x.git(x.tmp, "clone", "-q", x.bare, other)
		x.commit(other, "other-unpushed")
		if err := os.WriteFile(filepath.Join(other, "other-untracked"), []byte("keep\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	p := restoreCollisionPlacement(t, entry, target)
	otherRecord := restoreCollisionPlacement(t, other, other)
	if !samePlacement(target, otherRecord) {
		t.Fatal("fixture destination does not alias the occupied directory")
	}
	record := otherRecord
	before := treeSnapshot(t, x.root)
	calls := 0
	var err error
	if registered {
		err = x.r.RestoreRegistered(context.Background(), entry, p)
	} else {
		err = x.r.Restore(context.Background(), entry, target, func(p core.Placement) error {
			calls++
			record = p
			return nil
		})
	}
	if !errors.Is(err, ErrExists) {
		t.Errorf("occupied destination: %v, want ErrExists", err)
	}
	if calls != 0 || record != otherRecord {
		t.Error("RESTORE_RECORD_OVERWRITTEN: refusal published a placement over the other record")
	}
	restoreCollisionPreserved(t, x.root, before, map[string]core.Placement{entry: p, other: otherRecord})
}

// The placed callback gives a deterministic competing writer between the
// existence check and rename. An empty directory detects loss that a populated
// directory could hide behind the OS's ordinary rename refusal.
func restoreCollisionLate(t *testing.T, wanted, occupied string) {
	t.Helper()
	x, entry := restoreCollisionFixture(t, false)
	target, other := filepath.Join(x.root, Dir, wanted), filepath.Join(x.root, Dir, occupied)
	p := restoreCollisionPlacement(t, entry, target)
	var otherRecord core.Placement
	var before map[string]string
	calls := 0
	err := x.r.Restore(context.Background(), entry, target, func(got core.Placement) error {
		calls++
		if got != p {
			t.Fatal("restore journal received a different source identity")
		}
		if err := os.Mkdir(other, 0o700); err != nil {
			t.Fatal(err)
		}
		otherRecord = restoreCollisionPlacement(t, other, other)
		if !samePlacement(target, otherRecord) {
			t.Fatal("late destination does not alias the competing directory")
		}
		before = treeSnapshot(t, x.root)
		return nil
	})
	if calls != 1 {
		t.Fatalf("late collision: calls=%d, error=%v, want one callback", calls, err)
	}
	if !errors.Is(err, ErrExists) {
		t.Errorf("late collision: error=%v, want ErrExists", err)
	}
	if !samePlacement(other, otherRecord) && samePlacement(target, p) {
		t.Error("RESTORE_EXCLUSIVE_RENAME_OVERWROTE: late competing directory was replaced")
	}
	restoreCollisionPreserved(t, x.root, before, map[string]core.Placement{entry: p, other: otherRecord})
}

func TestRestoreCollisionCaseInsensitive(t *testing.T) {
	root := t.TempDir()
	restoreCollisionCapability(t, root)
	for _, pair := range []struct{ name, wanted, occupied string }{
		{"case", "Restore", "restore"},
		{"case_reverse", "restore", "Restore"},
		{"unicode", "caf\u00e9", "cafe\u0301"},
		{"unicode_reverse", "cafe\u0301", "caf\u00e9"},
	} {
		t.Run(pair.name, func(t *testing.T) {
			for _, empty := range []bool{false, true} {
				name := "work"
				if empty {
					name = "empty"
				}
				t.Run(name, func(t *testing.T) {
					restoreCollisionOccupied(t, false, pair.wanted, pair.occupied, empty)
				})
				if pair.name == "case" || pair.name == "case_reverse" {
					t.Run("registered_"+name, func(t *testing.T) {
						restoreCollisionOccupied(t, true, pair.wanted, pair.occupied, empty)
					})
				}
			}
			t.Run("late", func(t *testing.T) { restoreCollisionLate(t, pair.wanted, pair.occupied) })
		})
	}
}

func TestRestoreCollisionRegisteredUnicode(t *testing.T) {
	// Registered handles are ASCII opaque names; neither canonical Unicode
	// spelling is accepted, even with an otherwise vacant destination.
	// Subtests are named by form, not by the handle: both spellings print the
	// same, so raw names would make failure logs and -run ambiguous.
	for _, handle := range []struct{ form, name string }{
		{"nfc", "caf\u00e9"},
		{"nfd", "cafe\u0301"},
	} {
		t.Run(handle.form, func(t *testing.T) {
			x, entry := restoreCollisionFixture(t, true)
			p := restoreCollisionPlacement(t, entry, filepath.Join(x.root, Dir, handle.name))
			before := treeSnapshot(t, x.root)
			if err := x.r.RestoreRegistered(context.Background(), entry, p); err == nil {
				t.Error("RESTORE_UNICODE_HANDLE_ACCEPTED: registered restore accepted a noncanonical Unicode handle")
			}
			restoreCollisionPreserved(t, x.root, before, map[string]core.Placement{entry: p})
		})
	}
}

func TestRestoreCollisionIdentity(t *testing.T) {
	x, entry := restoreCollisionFixture(t, true)
	other := filepath.Join(x.root, TrashDir, "worker-other")
	x.git(x.tmp, "clone", "-q", x.bare, other)
	x.commit(other, "other-unpushed")
	if err := os.WriteFile(filepath.Join(other, "other-untracked"), []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := Path(x.root, 7)
	p := restoreCollisionPlacement(t, entry, target)
	wrong := restoreCollisionPlacement(t, other, target)
	before := treeSnapshot(t, x.root)
	if err := x.r.RestoreRegistered(context.Background(), entry, wrong); err == nil {
		t.Error("restore accepted another record's identity")
	}
	if !samePlacement(entry, p) && samePlacement(target, p) {
		t.Error("RESTORE_IDENTITY_GUARD_MOVED_WRONG_RECORD: source moved under another record's identity")
	}
	restoreCollisionPreserved(t, x.root, before, map[string]core.Placement{entry: p, other: wrong})
}

func TestRestoreCollisionNumericCompatibility(t *testing.T) {
	for _, registered := range []bool{false, true} {
		name := "legacy"
		if registered {
			name = "registered"
		}
		t.Run(name, func(t *testing.T) {
			x, entry := restoreCollisionFixture(t, registered)
			target := Path(x.root, 7)
			if target != filepath.Join(x.root, Dir, "7") {
				t.Fatal("numeric workspace path changed")
			}
			p := restoreCollisionPlacement(t, entry, target)
			inside := treeSnapshot(t, entry)
			outside := treeSnapshot(t, x.root, entry)
			var record core.Placement
			var err error
			if registered {
				err = x.r.RestoreRegistered(context.Background(), entry, p)
			} else {
				err = x.r.Restore(context.Background(), entry, target, func(p core.Placement) error { record = p; return nil })
				if record != p {
					t.Error("restore published the wrong placement")
				}
			}
			if err != nil || !samePlacement(target, p) {
				t.Fatalf("numeric restore: %v", err)
			}
			if _, err := os.Lstat(entry); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("restored source remains: %v", err)
			}
			if !maps.Equal(inside, treeSnapshot(t, target)) || !maps.Equal(outside, treeSnapshot(t, x.root, target)) {
				t.Fatal("numeric restore changed source contents or unrelated work")
			}
		})
	}
	t.Run("occupied", func(t *testing.T) { restoreCollisionOccupied(t, false, "7", "7", false) })
	t.Run("empty", func(t *testing.T) { restoreCollisionOccupied(t, false, "7", "7", true) })
	t.Run("registered_occupied", func(t *testing.T) { restoreCollisionOccupied(t, true, "7", "7", false) })
	t.Run("registered_empty", func(t *testing.T) { restoreCollisionOccupied(t, true, "7", "7", true) })
	t.Run("late", func(t *testing.T) { restoreCollisionLate(t, "7", "7") })
}

func TestRestoreCollisionEncodedUnicodeDistinct(t *testing.T) {
	x, first := restoreCollisionFixture(t, false)
	second := filepath.Join(x.root, TrashDir, "20260101T000000Z-0000abcd-8")
	x.git(x.tmp, "clone", "-q", x.bare, second)
	x.commit(second, "second-unpushed")
	if err := os.WriteFile(filepath.Join(second, "second-untracked"), []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := filepath.Join(x.root, Dir, Segment("caf\u00e9"))
	b := filepath.Join(x.root, Dir, Segment("cafe\u0301"))
	if a == b {
		t.Fatal("canonical-equivalent raw keys lost their byte-distinct legacy segments")
	}
	for _, paths := range [][2]string{{first, a}, {second, b}} {
		p := restoreCollisionPlacement(t, paths[0], paths[1])
		inside := treeSnapshot(t, paths[0])
		outside := treeSnapshot(t, x.root, paths[0])
		var record core.Placement
		if err := x.r.Restore(context.Background(), paths[0], paths[1], func(p core.Placement) error { record = p; return nil }); err != nil {
			t.Fatal(err)
		}
		if record != p || !samePlacement(paths[1], p) || !maps.Equal(inside, treeSnapshot(t, paths[1])) || !maps.Equal(outside, treeSnapshot(t, x.root, paths[1])) {
			t.Fatal("restoring a distinct encoded key changed another record or directory")
		}
	}
}
