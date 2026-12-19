package supervisor

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// Both paths share one disposable private repository. Absence is an original
// version, not an empty file; the two displaced versions have distinct bytes.
type twoPutBackFile struct {
	w         placing
	original  []byte
	displaced []byte
	entry     putBackInventoryEntry
	live      os.FileInfo
}

type twoPutBackRig struct {
	snapshotFixture
	preparations *putBackPreparations
	files        [2]twoPutBackFile
	sentinelInfo os.FileInfo
}

func newTwoPutBackRig(t *testing.T, firstAbsent, equalCurrent bool) *twoPutBackRig {
	t.Helper()
	g := &twoPutBackRig{snapshotFixture: newSnapshotFixture(t)}
	g.preparations = &putBackPreparations{snapshots: g.snapshots}
	g.put(t, "notes/untracked", []byte("unrelated work\x00\xff"))
	g.sentinel = filepath.Join(g.sourceDir, "notes/untracked")
	g.sentinelInfo = twoPutBackStat(t, g.sentinel)
	for i, path := range []string{"notes/first", "notes/second"} {
		f := &g.files[i]
		f.w = placing{path: path}
		if (i == 0) != firstAbsent {
			f.original = []byte("original:" + path + "\x00\xff\r\n")
			f.w = g.put(t, path, f.original)
		}
		var err error
		f.entry.Original, err = g.snapshots.prepare(g.source, "scope", f.w)
		if err != nil {
			t.Fatal(err)
		}
		f.displaced = []byte("displaced:" + path + "\x00\xfe\r\n")
		if equalCurrent {
			// Equal current hashes make the path binding essential: a content
			// check alone cannot reject the other path's preparation.
			f.displaced = []byte("same displaced\x00\xfe\r\n")
		}
		current := g.put(t, path, f.displaced)
		f.entry.Displaced, err = g.snapshots.prepare(g.source, "scope", current)
		if err != nil {
			t.Fatal(err)
		}
		f.entry.Preparation, err = g.preparations.prepare(g.source, f.entry.Original, "scope", f.w, current.was)
		if err != nil {
			t.Fatal(err)
		}
		f.live = twoPutBackStat(t, filepath.Join(g.sourceDir, path))
	}
	return g
}

func twoPutBackStat(t *testing.T, path string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

func (g *twoPutBackRig) restore(i int, ref putBackRef, original snapshotRef) (putBackRestoreResult, error) {
	f := g.files[i]
	r := &putBackRestore{preparations: g.preparations, serialize: func(run func() error) error { return run() }}
	return r.restore(g.source, ref, original, "scope", f.w, f.entry.Displaced.binding.Version)
}

func (g *twoPutBackRig) reopen(t *testing.T) {
	t.Helper()
	if err := g.source.Close(); err != nil {
		t.Fatal(err)
	}
	if err := g.snapshots.state.Close(); err != nil {
		t.Fatal(err)
	}
	source, err := os.OpenRoot(g.sourceDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { source.Close() })
	state, err := os.OpenRoot(g.stateDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { state.Close() })
	g.source, g.snapshots = source, &fileSnapshots{state: state}
	g.preparations = &putBackPreparations{snapshots: g.snapshots}
}

// Check exact inventory identities and recoverable bodies independently. A
// complete two-entry count alone could conceal substitution of either record.
func (g *twoPutBackRig) assertInventory(t *testing.T) {
	t.Helper()
	before := putBackStateBytes(t, g.stateDir)
	got := (&putBackInventory{snapshots: g.snapshots}).scan("scope", inventoryTestLimits)
	if got.Status != putBackInventoryComplete || len(got.Entries) != 2 {
		t.Fatalf("two-preparation-inventory: %+v", got)
	}
	for _, f := range g.files {
		if !slices.Contains(got.Entries, f.entry) {
			t.Fatalf("exact-preparation-identity: missing %+v in %+v", f.entry, got)
		}
		contents, err := g.preparations.read(f.entry.Preparation, f.entry.Original, "scope", f.w, f.entry.Displaced.binding.Version)
		if err != nil || contents.OriginalAbsent != (f.w.was == "") || contents.DisplacedAbsent ||
			!bytes.Equal(contents.Original, f.original) || !bytes.Equal(contents.Displaced, f.displaced) {
			t.Fatalf("exact-prepared-versions: %s: %+v, %v", f.w.path, contents, err)
		}
	}
	if !reflect.DeepEqual(before, putBackStateBytes(t, g.stateDir)) {
		t.Fatal("inventory-modified-evidence")
	}
	g.assertSentinel(t)
}

func (g *twoPutBackRig) assertSentinel(t *testing.T) {
	t.Helper()
	raw, err := os.ReadFile(g.sentinel)
	if err != nil || !bytes.Equal(raw, []byte("unrelated work\x00\xff")) || !os.SameFile(g.sentinelInfo, twoPutBackStat(t, g.sentinel)) {
		t.Fatal("unrelated-sentinel-changed")
	}
}

func twoPutBackAssertLive(t *testing.T, path string, want []byte, identity os.FileInfo) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if want == nil {
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("original-absence: %s: %q, %v", filepath.Base(path), raw, err)
		}
		return
	}
	if err != nil || !bytes.Equal(raw, want) || !os.SameFile(identity, twoPutBackStat(t, path)) {
		t.Fatalf("exact-live-bytes-and-identity: %s: %q, %v", filepath.Base(path), raw, err)
	}
}

// Checkpoints preserve every existing private file's bytes AND inode, while
// allowing production restore to append its own new attempt evidence.
type twoPutBackEvidence struct {
	bytes map[string][]byte
	infos map[string]os.FileInfo
}

func (g *twoPutBackRig) evidence(t *testing.T) twoPutBackEvidence {
	t.Helper()
	e := twoPutBackEvidence{putBackStateBytes(t, g.stateDir), map[string]os.FileInfo{}}
	for path := range e.bytes {
		e.infos[path] = twoPutBackStat(t, path)
	}
	return e
}

func (e twoPutBackEvidence) violations() []string {
	for path, want := range e.bytes {
		raw, err := os.ReadFile(path)
		info, statErr := os.Stat(path)
		if err != nil || statErr != nil || !bytes.Equal(raw, want) || !os.SameFile(e.infos[path], info) {
			return []string{"existing-evidence-changed"}
		}
	}
	return nil
}

func twoPutBackRefusalViolations(result putBackRestoreResult, err error) []string {
	if err == nil || (result.Status != putBackRestoreRefused && result.Status != putBackRestoreRecoveryRequired) || result.Mutated || result.RetentionLinked || result.Attempt != "" {
		return []string{"preparation-binding-refusal"}
	}
	return nil
}

// The successful first restore must retain that path's actual displaced inode,
// including the namespace entry moved into the private attempt by rename.
func (g *twoPutBackRig) displacedViolations(attempt string) []string {
	f := g.files[0]
	moved := "original"
	if f.w.was == "" {
		moved = "displaced"
	}
	var found []string
	for _, name := range []string{"retained-displaced", moved} {
		path := filepath.Join(g.stateDir, putBackRestoreDirectory, attempt, name)
		raw, err := os.ReadFile(path)
		info, statErr := os.Stat(path)
		if err != nil || !bytes.Equal(raw, f.displaced) {
			found = append(found, "wrong-path-displaced-content")
		}
		if statErr != nil || !os.SameFile(f.live, info) {
			found = append(found, "wrong-path-displaced-identity")
		}
	}
	return found
}

func TestPutBackTwoFilesRestoreAndInventory(t *testing.T) {
	for _, firstAbsent := range []bool{false, true} {
		for _, change := range []string{"edit", "replace"} {
			name := "first-bytes/" + change
			if firstAbsent {
				name = "first-absent/" + change
			}
			t.Run(name, func(t *testing.T) {
				g := newTwoPutBackRig(t, firstAbsent, false)
				prepared := g.evidence(t)
				first, second := g.files[0], g.files[1]
				result, err := g.restore(0, first.entry.Preparation, first.entry.Original)
				if err != nil || result.Status != putBackRestoreRestored || !result.Mutated || !result.RetentionLinked || result.Attempt == "" {
					t.Fatalf("first-restore: %+v, %v", result, err)
				}
				g.reopen(t)
				g.assertInventory(t)
				if v := prepared.violations(); len(v) != 0 {
					t.Fatal(v)
				}
				if v := g.displacedViolations(result.Attempt); len(v) != 0 {
					t.Fatal(v)
				}
				firstPath := filepath.Join(g.sourceDir, first.w.path)
				var restoredInfo os.FileInfo
				if !firstAbsent {
					restoredInfo = twoPutBackStat(t, firstPath)
				}
				twoPutBackAssertLive(t, firstPath, first.original, restoredInfo)
				secondPath := filepath.Join(g.sourceDir, second.w.path)
				twoPutBackAssertLive(t, secondPath, second.displaced, second.live)
				afterRestore := g.evidence(t)
				changed := []byte("later second work\x00\xfd\r\n")
				if change == "replace" {
					g.put(t, "notes/replacement", changed)
					if err := os.Rename(filepath.Join(g.sourceDir, "notes/replacement"), secondPath); err != nil {
						t.Fatal(err)
					}
				} else {
					g.put(t, second.w.path, changed)
				}
				changedInfo := twoPutBackStat(t, secondPath)
				if os.SameFile(second.live, changedInfo) != (change == "edit") {
					t.Fatal("second-change-kind-not-exercised")
				}
				refused, err := g.restore(1, second.entry.Preparation, second.entry.Original)
				if v := twoPutBackRefusalViolations(refused, err); len(v) != 0 {
					t.Fatalf("changed-target-refusal: %v: %+v, %v", v, refused, err)
				}
				g.reopen(t)
				g.assertInventory(t)
				twoPutBackAssertLive(t, firstPath, first.original, restoredInfo)
				twoPutBackAssertLive(t, secondPath, changed, changedInfo)
				if v := afterRestore.violations(); len(v) != 0 {
					t.Fatal(v)
				}
				if v := g.displacedViolations(result.Attempt); len(v) != 0 {
					t.Fatal(v)
				}
				if !reflect.DeepEqual(afterRestore.bytes, putBackStateBytes(t, g.stateDir)) {
					t.Fatal("refusal-changed-attempt-history")
				}
			})
		}
	}
}

func TestPutBackTwoFilesRejectSubstitution(t *testing.T) {
	for _, equalCurrent := range []bool{false, true} {
		name := "distinct-current"
		if equalCurrent {
			name = "equal-current"
		}
		t.Run(name, func(t *testing.T) {
			g := newTwoPutBackRig(t, false, equalCurrent)
			before := g.evidence(t)
			for i, target := range g.files {
				other := g.files[1-i]
				for _, original := range []snapshotRef{target.entry.Original, other.entry.Original} {
					result, err := g.restore(i, other.entry.Preparation, original)
					if v := twoPutBackRefusalViolations(result, err); len(v) != 0 {
						t.Fatalf("%s: %v: %+v, %v", target.w.path, v, result, err)
					}
					for _, f := range g.files {
						twoPutBackAssertLive(t, filepath.Join(g.sourceDir, f.w.path), f.displaced, f.live)
					}
					if v := before.violations(); len(v) != 0 {
						t.Fatal(v)
					}
					if !reflect.DeepEqual(before.bytes, putBackStateBytes(t, g.stateDir)) {
						t.Fatal("substitution-created-attempt")
					}
					g.assertSentinel(t)
				}
			}
			g.reopen(t)
			g.assertInventory(t)
		})
	}
}

func TestPutBackTwoFilesNegativeControls(t *testing.T) {
	t.Run("bypass-preparation-binding", func(t *testing.T) {
		g := newTwoPutBackRig(t, false, true)
		f := g.files[0]
		// Faulty dispatch silently substitutes the target's valid references
		// for a cross-path request. The production primitive then succeeds;
		// the same refusal assertion used above must detect the bypass.
		result, err := g.restore(0, f.entry.Preparation, f.entry.Original)
		if err != nil || result.Status != putBackRestoreRestored {
			t.Fatalf("control did not reach mutation: %+v, %v", result, err)
		}
		if v := twoPutBackRefusalViolations(result, err); !slices.Contains(v, "preparation-binding-refusal") {
			t.Fatalf("binding-bypass control escaped named assertion: %v", v)
		}
		g.assertSentinel(t)
	})
	t.Run("wrong-path-displaced-content", func(t *testing.T) {
		g := newTwoPutBackRig(t, false, false)
		f := g.files[0]
		result, err := g.restore(0, f.entry.Preparation, f.entry.Original)
		if err != nil || result.Status != putBackRestoreRestored {
			t.Fatalf("control restore: %+v, %v", result, err)
		}
		g.reopen(t)
		before := g.evidence(t)
		if v := g.displacedViolations(result.Attempt); len(v) != 0 {
			t.Fatalf("control setup already fails: %v", v)
		}
		// Corrupt only disposable evidence, retaining the first inode but
		// writing the second path's displaced content through its hard link.
		path := filepath.Join(g.stateDir, putBackRestoreDirectory, result.Attempt, "retained-displaced")
		if err := os.WriteFile(path, g.files[1].displaced, 0o600); err != nil {
			t.Fatal(err)
		}
		if v := g.displacedViolations(result.Attempt); !slices.Contains(v, "wrong-path-displaced-content") {
			t.Fatalf("wrong-displaced control escaped named assertion: %v", v)
		}
		if v := before.violations(); !slices.Contains(v, "existing-evidence-changed") {
			t.Fatalf("wrong-displaced control escaped evidence assertion: %v", v)
		}
		twoPutBackAssertLive(t, filepath.Join(g.sourceDir, f.w.path), f.original, twoPutBackStat(t, filepath.Join(g.sourceDir, f.w.path)))
		twoPutBackAssertLive(t, filepath.Join(g.sourceDir, g.files[1].w.path), g.files[1].displaced, g.files[1].live)
		g.assertSentinel(t)
	})
}
