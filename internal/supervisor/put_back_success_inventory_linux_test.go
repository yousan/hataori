package supervisor

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"
)

// Ignore access times: reading evidence may update them. Everything else here
// must survive an inventory observation, including empty files and hard links.
type putBackSuccessObject struct {
	Body              string
	Mode              os.FileMode
	Device, Inode     uint64
	Links             uint64
	UID, GID          uint32
	Modified, Changed syscall.Timespec
}

func putBackSuccessTree(t *testing.T, root string) map[string]putBackSuccessObject {
	t.Helper()
	out := map[string]putBackSuccessObject{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		var raw []byte
		if !entry.IsDir() {
			raw, err = os.ReadFile(path)
			if err != nil {
				return err
			}
		}
		stat := info.Sys().(*syscall.Stat_t)
		out[path] = putBackSuccessObject{string(raw), info.Mode(), uint64(stat.Dev), stat.Ino, uint64(stat.Nlink), stat.Uid, stat.Gid, stat.Mtim, stat.Ctim}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func reopenPutBackSuccessFixture(t *testing.T, f putBackFixture) putBackFixture {
	t.Helper()
	if err := f.source.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.snapshots.state.Close(); err != nil {
		t.Fatal(err)
	}
	source, err := os.OpenRoot(f.sourceDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { source.Close() })
	state, err := os.OpenRoot(f.stateDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { state.Close() })
	f.source = source
	f.snapshots = &fileSnapshots{state: state}
	f.preparations = &putBackPreparations{snapshots: f.snapshots}
	return f
}

func TestPutBackSuccessInventoryRetainsExactEvidenceAfterReopen(t *testing.T) {
	versions := []struct {
		name   string
		body   []byte
		absent bool
	}{
		{"nonempty", []byte("exact\x00\xff\r\n"), false},
		{"empty", []byte{}, false},
		{"absent", nil, true},
	}
	for _, original := range versions {
		for _, current := range versions {
			t.Run(original.name+"/"+current.name, func(t *testing.T) {
				// Keep the nonempty versions distinct so replaying a stale
				// preparation cannot accidentally look like a valid restore.
				displaced := current.body
				if current.name == "nonempty" {
					displaced = []byte("displaced\x00\xfe\n")
				}
				f := newPutBackRestoreFixture(t, original.body, original.absent, displaced, current.absent)
				ref := f.prepare(t)
				// Read the already published envelope; a second prepare could
				// repair missing evidence and hide a retention regression.
				displacedBinding := snapshotBinding{"scope", f.w.path, f.current}
				raw, err := f.snapshots.state.ReadFile(filepath.Join(snapshotDirectory, displacedBinding.name()))
				if err != nil {
					t.Fatal(err)
				}
				displacedRef, err := snapshotVerify(raw, displacedBinding)
				if err != nil {
					t.Fatal(err)
				}
				// Absence has an empty version, while an existing empty file
				// has a nonempty content hash. Neither is the envelope digest.
				if (f.w.was == "") != original.absent || (!original.absent && f.w.was != versionOf(string(original.body))) ||
					(f.current == "") != current.absent || (!current.absent && f.current != versionOf(string(displaced))) {
					t.Fatal("empty bytes confused with absence")
				}
				prepared := putBackSuccessTree(t, filepath.Join(f.stateDir, snapshotDirectory))
				sentinels := putBackSuccessTree(t, f.sourceDir)
				delete(sentinels, filepath.Join(f.sourceDir, f.w.path))
				// Restoring absence legitimately changes parent directory times.
				// Unrelated files must keep both their bytes and their metadata.
				for path, object := range sentinels {
					if object.Mode.IsDir() {
						delete(sentinels, path)
					}
				}
				var liveInfo os.FileInfo
				if !current.absent {
					liveInfo, err = os.Stat(filepath.Join(f.sourceDir, f.w.path))
					if err != nil {
						t.Fatal(err)
					}
				}
				result, err := putBackTestRestorer(f).restore(f.source, ref, f.original, "scope", f.w, f.current)
				if err != nil || result.Status != putBackRestoreRestored {
					t.Fatalf("restore = %+v, %v", result, err)
				}
				f = reopenPutBackSuccessFixture(t, f)
				if !reflect.DeepEqual(prepared, putBackSuccessTree(t, filepath.Join(f.stateDir, snapshotDirectory))) {
					t.Fatal("successful restore lost or changed prepared evidence")
				}
				checkLive := func() {
					t.Helper()
					raw, err := f.source.ReadFile(f.w.path)
					if original.absent {
						if !errors.Is(err, os.ErrNotExist) {
							t.Fatal("restored absence lost")
						}
					} else if err != nil || !bytes.Equal(raw, original.body) {
						t.Fatal("restored exact bytes lost")
					}
					if !original.absent && current.absent {
						st, err := f.source.Stat(f.w.path)
						if err != nil || st.Mode().Perm() != 0o600 || st.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
							t.Fatal("restoring into absence did not retain daemon-owned 0600 access")
						}
					}
					now := putBackSuccessTree(t, f.sourceDir)
					for path, want := range sentinels {
						if got, ok := now[path]; !ok || got != want {
							t.Fatal("unrelated source work changed")
						}
					}
				}
				checkLive()
				if !original.absent || !current.absent {
					raw, err := f.snapshots.state.ReadFile(filepath.Join(putBackRestoreDirectory, result.Attempt, "manifest"))
					var manifest putBackRestoreManifest
					if err != nil || json.Unmarshal(raw, &manifest) != nil || manifest.Binding != ref.binding || manifest.PreparationDigest != ref.digest {
						t.Fatal("successful restore lost its bound attempt manifest")
					}
				}
				if !current.absent {
					path := filepath.Join(putBackRestoreDirectory, result.Attempt, "retained-displaced")
					raw, err := f.snapshots.state.ReadFile(path)
					if err != nil || !bytes.Equal(raw, displaced) {
						t.Fatal("successful restore lost retained displaced bytes")
					}
					st, err := f.snapshots.state.Stat(path)
					if err != nil || !os.SameFile(liveInfo, st) {
						t.Fatal("successful restore lost the actual displaced inode")
					}
				}
				stateBefore, sourceBefore := putBackSuccessTree(t, f.stateDir), putBackSuccessTree(t, f.sourceDir)
				inventory := &putBackInventory{snapshots: f.snapshots}
				for scan := 0; scan < 2; scan++ {
					got := inventory.scan("scope", inventoryTestLimits)
					want := putBackInventoryEntry{Preparation: ref, Original: f.original, Displaced: displacedRef}
					if got.Status != putBackInventoryComplete || len(got.Entries) != 1 || got.Entries[0] != want {
						t.Fatalf("successful restore inventory lost exact identities: %#v", got)
					}
					entry := got.Entries[0]
					contents, err := f.preparations.read(entry.Preparation, entry.Original, "scope", f.w, f.current)
					if err != nil || contents.OriginalAbsent != original.absent || contents.DisplacedAbsent != current.absent ||
						!bytes.Equal(contents.Original, original.body) || !bytes.Equal(contents.Displaced, displaced) {
						t.Fatalf("inventoried versions no longer readable: %+v, %v", contents, err)
					}
					// An observation neither supplies the caller's authority boundary
					// nor makes a stale preparation eligible for replay. Never remove
					// retained evidence to make a retry pass.
					unauthorized := &putBackRestore{preparations: f.preparations}
					denied, err := unauthorized.restore(f.source, entry.Preparation, entry.Original, "scope", f.w, f.current)
					if err == nil || denied.Status != putBackRestoreRefused || denied.Mutated || denied.RetentionLinked || denied.Attempt != "" {
						t.Fatalf("inventory granted restore authority: %+v, %v", denied, err)
					}
					if f.w.was != f.current {
						retry, err := putBackTestRestorer(f).restore(f.source, entry.Preparation, entry.Original, "scope", f.w, f.current)
						if err == nil || retry.Status != putBackRestoreRefused || retry.Mutated || retry.RetentionLinked || retry.Attempt != "" {
							t.Fatalf("inventory authorized stale replay: %+v, %v", retry, err)
						}
					}
					checkLive()
					if !reflect.DeepEqual(stateBefore, putBackSuccessTree(t, f.stateDir)) || !reflect.DeepEqual(sourceBefore, putBackSuccessTree(t, f.sourceDir)) {
						t.Fatal("inventory/read/refused restore changed live work or pruned private evidence")
					}
				}
			})
		}
	}
}

func TestPutBackSuccessInventoryRejectsReboundEvidence(t *testing.T) {
	for _, kind := range []string{"original-digest", "displaced-digest"} {
		t.Run(kind, func(t *testing.T) {
			f := newPutBackRestoreFixture(t, []byte("original"), false, []byte("displaced"), false)
			ref := f.prepare(t)
			result, err := putBackTestRestorer(f).restore(f.source, ref, f.original, "scope", f.w, f.current)
			if err != nil || result.Status != putBackRestoreRestored {
				t.Fatalf("restore = %+v, %v", result, err)
			}
			f = reopenPutBackSuccessFixture(t, f)
			path := filepath.Join(f.stateDir, snapshotDirectory, ref.binding.name())
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			var record putBackRecord
			if err := json.Unmarshal(raw, &record); err != nil {
				t.Fatal(err)
			}
			// Explicit adversarial mutations of real, successfully restored
			// evidence. The envelopes remain valid; only their identity binding
			// is wrong. Keep every file, including publication scratch aliases.
			if kind == "original-digest" {
				record.Binding.OriginalDigest = record.DisplacedDigest
				path = filepath.Join(f.stateDir, snapshotDirectory, record.Binding.name())
			} else {
				record.DisplacedDigest = f.original.digest
			}
			raw, err = json.Marshal(record)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			poisoned, err := verifyPutBack(raw, record.Binding)
			if err != nil {
				t.Fatal("mutation must reach inventory's snapshot identity checks")
			}
			stateBefore, sourceBefore := putBackSuccessTree(t, f.stateDir), putBackSuccessTree(t, f.sourceDir)
			got := (&putBackInventory{snapshots: f.snapshots}).scan("scope", inventoryTestLimits)
			if got.Status != putBackInventoryIncomplete {
				t.Fatalf("rebound %s accepted as complete: %#v", kind, got)
			}
			for _, entry := range got.Entries {
				if entry.Preparation == poisoned {
					t.Fatalf("rebound %s returned as verified evidence", kind)
				}
			}
			if !reflect.DeepEqual(stateBefore, putBackSuccessTree(t, f.stateDir)) || !reflect.DeepEqual(sourceBefore, putBackSuccessTree(t, f.sourceDir)) {
				t.Fatal("rejected rebound evidence was pruned or changed live work")
			}
		})
	}
}
