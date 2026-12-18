package supervisor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

var inventoryTestLimits = putBackInventoryLimits{Entries: 100, Bytes: 8 << 20}

func assertInventoryReadOnly(t *testing.T, f putBackFixture, action func() putBackInventoryResult) putBackInventoryResult {
	t.Helper()
	state, source := putBackStateBytes(t, f.stateDir), putBackStateBytes(t, f.sourceDir)
	got := action()
	if !reflect.DeepEqual(state, putBackStateBytes(t, f.stateDir)) || !reflect.DeepEqual(source, putBackStateBytes(t, f.sourceDir)) {
		t.Fatal("inventory changed source or recovery evidence")
	}
	return got
}

func TestPutBackInventoryVerifiedScopeAndNoBodies(t *testing.T) {
	for _, absent := range []bool{false, true} {
		f := newPutBackFixture(t, absent, !absent)
		ref := f.prepare(t)
		otherPath := "notes/OTHER_SCOPE_SECRET_PATH"
		other := f.put(t, otherPath, []byte("OTHER_SCOPE_SECRET_CONTENT"))
		original, err := f.snapshots.prepare(f.source, "other-scope", other)
		if err != nil {
			t.Fatal(err)
		}
		current := f.put(t, otherPath, []byte("other displaced")).was
		if _, err := f.preparations.prepare(f.source, original, "other-scope", other, current); err != nil {
			t.Fatal(err)
		}
		// A recovery scan must not need even an open source root.
		f.source.Close()
		inventory := &putBackInventory{snapshots: f.snapshots}
		got := assertInventoryReadOnly(t, f, func() putBackInventoryResult { return inventory.scan("scope", inventoryTestLimits) })
		if got.Status != putBackInventoryComplete || len(got.Entries) != 1 || got.Entries[0].Preparation != ref || got.Entries[0].Original != f.original || got.Entries[0].Displaced.binding != (snapshotBinding{"scope", f.w.path, f.current}) {
			t.Fatalf("inventory = %#v", got)
		}
		encoded := fmt.Sprintf("%#v", got)
		for _, secret := range []string{otherPath, "other-scope", "OTHER_SCOPE_SECRET_CONTENT", "displaced\\x00", "original\\x00"} {
			if strings.Contains(encoded, secret) {
				t.Fatalf("inventory leaked a body or another scope: %s", secret)
			}
		}
		if none := inventory.scan("unrelated-scope", inventoryTestLimits); none.Status != putBackInventoryComplete || len(none.Entries) != 0 {
			t.Fatalf("wrong-scope entries: %#v", none)
		}
	}
}

func TestPutBackInventoryCorruptMissingAndLinkedEvidence(t *testing.T) {
	for _, kind := range []string{"missing-original", "missing-displaced", "missing-record", "snapshot-hash", "snapshot-name", "record-name", "record-hash", "record-partial", "record-symlink", "snapshot-symlink", "external-hardlink", "snapshot-external-hardlink", "public-record", "public-scratch", "unknown", "orphan-scratch"} {
		t.Run(kind, func(t *testing.T) {
			f := newPutBackFixture(t, false, false)
			ref := f.prepare(t)
			dir := filepath.Join(f.stateDir, snapshotDirectory)
			recordPath := filepath.Join(dir, ref.binding.name())
			originalPath := filepath.Join(dir, f.original.binding.name())
			displacedPath := filepath.Join(dir, (snapshotBinding{"scope", f.w.path, f.current}).name())
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			switch kind {
			case "missing-original":
				must(os.Remove(originalPath))
			case "missing-displaced":
				must(os.Remove(displacedPath))
			case "missing-record":
				must(os.Remove(recordPath))
			case "snapshot-hash":
				raw, err := os.ReadFile(originalPath)
				must(err)
				var e snapshotEnvelope
				must(json.Unmarshal(raw, &e))
				e.Content = []byte("wrong content")
				raw, err = json.Marshal(e)
				must(err)
				must(os.WriteFile(originalPath, raw, 0o600))
			case "snapshot-name":
				must(os.Rename(originalPath, filepath.Join(dir, versionOf("wrong name")+".snapshot")))
			case "record-name":
				must(os.Rename(recordPath, filepath.Join(dir, versionOf("wrong name")+".put-back")))
			case "record-hash":
				raw, err := os.ReadFile(recordPath)
				must(err)
				var r putBackRecord
				must(json.Unmarshal(raw, &r))
				r.DisplacedDigest = versionOf("wrong envelope")
				raw, err = json.Marshal(r)
				must(err)
				must(os.WriteFile(recordPath, raw, 0o600))
			case "record-partial":
				must(os.WriteFile(recordPath, []byte(`{"Binding":`), 0o600))
			case "record-symlink", "snapshot-symlink":
				target := recordPath
				if kind == "snapshot-symlink" {
					target = originalPath
				}
				raw, err := os.ReadFile(target)
				must(err)
				outside := filepath.Join(t.TempDir(), "outside")
				must(os.WriteFile(outside, raw, 0o600))
				must(os.Remove(target))
				must(os.Symlink(outside, target))
			case "external-hardlink", "snapshot-external-hardlink":
				target := recordPath
				if kind == "snapshot-external-hardlink" {
					target = originalPath
				}
				must(os.Link(target, filepath.Join(t.TempDir(), "outside-alias")))
			case "public-record":
				must(os.Chmod(recordPath, 0o644))
			case "public-scratch":
				must(os.WriteFile(filepath.Join(dir, ".put-back-preparing-"+strings.Repeat("1", 32)), []byte("partial"), 0o644))
			case "unknown":
				must(os.WriteFile(filepath.Join(dir, "private-unrecognized"), []byte("DO_NOT_DELETE"), 0o600))
			case "orphan-scratch":
				must(os.WriteFile(filepath.Join(dir, ".put-back-preparing-"+strings.Repeat("1", 32)), []byte("partial"), 0o600))
			}
			inventory := &putBackInventory{snapshots: f.snapshots}
			got := assertInventoryReadOnly(t, f, func() putBackInventoryResult { return inventory.scan("scope", inventoryTestLimits) })
			if got.Status != putBackInventoryIncomplete {
				t.Fatalf("unsafe complete inventory: %#v", got)
			}
			if kind != "unknown" && kind != "orphan-scratch" && kind != "public-scratch" && len(got.Entries) != 0 {
				t.Fatalf("unverified preparation returned: %#v", got)
			}
		})
	}
}

func TestPutBackInventoryInterruptedPublication(t *testing.T) {
	for _, boundary := range []string{"temp-created", "temp-partial", "temp-written", "temp-synced", "published", "publication-synced"} {
		t.Run(boundary, func(t *testing.T) {
			f := newPutBackFixture(t, false, false)
			f.preparations.hook = func(at string) error {
				if at == boundary {
					return errors.New("interruption")
				}
				return nil
			}
			if _, err := f.preparations.prepare(f.source, f.original, "scope", f.w, f.current); err == nil {
				t.Fatal("interruption not reached")
			}
			inventory := &putBackInventory{snapshots: f.snapshots}
			got := assertInventoryReadOnly(t, f, func() putBackInventoryResult { return inventory.scan("scope", inventoryTestLimits) })
			if boundary == "published" || boundary == "publication-synced" {
				if got.Status != putBackInventoryComplete || len(got.Entries) != 1 {
					t.Fatalf("complete published evidence lost: %#v", got)
				}
			} else if got.Status != putBackInventoryIncomplete || len(got.Entries) != 0 {
				t.Fatalf("scratch promoted: %#v", got)
			}
		})
	}
}

func TestPutBackInventoryFiniteLimitsAndPrivateRoot(t *testing.T) {
	f := newPutBackFixture(t, false, false)
	f.prepare(t)
	dir := filepath.Join(f.stateDir, snapshotDirectory)
	names, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var total int64
	for _, name := range names {
		if strings.HasSuffix(name.Name(), ".snapshot") || strings.HasSuffix(name.Name(), ".put-back") {
			st, err := name.Info()
			if err != nil {
				t.Fatal(err)
			}
			total += st.Size()
		}
	}
	total *= 2 // each canonical object is checked again before returning
	inventory := &putBackInventory{snapshots: f.snapshots}
	for _, test := range []struct {
		limits putBackInventoryLimits
		status putBackInventoryStatus
	}{
		{putBackInventoryLimits{len(names), total}, putBackInventoryComplete},
		{putBackInventoryLimits{len(names) - 1, total}, putBackInventoryIncomplete},
		{putBackInventoryLimits{len(names), total - 1}, putBackInventoryIncomplete},
		{putBackInventoryLimits{0, total}, putBackInventoryRefused},
		{putBackInventoryLimits{len(names), 0}, putBackInventoryRefused},
		{putBackInventoryLimits{4097, total}, putBackInventoryRefused},
		{putBackInventoryLimits{len(names), 64<<20 + 1}, putBackInventoryRefused},
	} {
		got := assertInventoryReadOnly(t, f, func() putBackInventoryResult { return inventory.scan("scope", test.limits) })
		if got.Status != test.status {
			t.Fatalf("limits %+v: %#v", test.limits, got)
		}
	}
	if err := os.Chmod(f.stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := inventory.scan("scope", inventoryTestLimits); got.Status != putBackInventoryRefused || len(got.Entries) != 0 {
		t.Fatalf("public state accepted: %#v", got)
	}
}

func TestPutBackInventoryNamespaceAndObjectSwaps(t *testing.T) {
	for _, kind := range []string{"directory", "record", "in-place", "new-entry", "state-permission"} {
		t.Run(kind, func(t *testing.T) {
			f := newPutBackFixture(t, false, false)
			ref := f.prepare(t)
			dir := filepath.Join(f.stateDir, snapshotDirectory)
			sourceBefore := putBackStateBytes(t, f.sourceDir)
			var stateAfterInjection map[string][]byte
			inventory := &putBackInventory{snapshots: f.snapshots, hook: func(at string) {
				if at != "verified" {
					return
				}
				target := filepath.Join(dir, ref.binding.name())
				var err error
				switch kind {
				case "directory":
					err = os.Rename(dir, dir+"-retained")
					if err == nil {
						err = os.Mkdir(dir, 0o700)
					}
				case "record":
					var raw []byte
					raw, err = os.ReadFile(target)
					if err == nil {
						err = os.Rename(target, target+"-retained")
					}
					if err == nil {
						err = os.WriteFile(target, raw, 0o600)
					}
				case "in-place":
					err = os.WriteFile(target, bytes.Repeat([]byte{'x'}, 100), 0o600)
				case "new-entry":
					err = os.WriteFile(filepath.Join(dir, "NEW_UNKNOWN_WORK"), []byte("retain"), 0o600)
				case "state-permission":
					err = os.Chmod(f.stateDir, 0o755)
				}
				if err != nil {
					t.Fatal(err)
				}
				stateAfterInjection = putBackStateBytes(t, f.stateDir)
			}}
			got := inventory.scan("scope", inventoryTestLimits)
			if stateAfterInjection == nil || got.Status == putBackInventoryComplete || len(got.Entries) != 0 {
				t.Fatalf("swap accepted: %#v", got)
			}
			if !reflect.DeepEqual(sourceBefore, putBackStateBytes(t, f.sourceDir)) || !reflect.DeepEqual(stateAfterInjection, putBackStateBytes(t, f.stateDir)) {
				t.Fatal("inventory changed evidence after injection")
			}
		})
	}
}

func TestPutBackInventoryMissingAndUnsupportedState(t *testing.T) {
	f := newSnapshotRoots(t)
	inventory := &putBackInventory{snapshots: f.snapshots}
	if got := inventory.scan("scope", inventoryTestLimits); got.Status != putBackInventoryRefused || len(got.Entries) != 0 {
		t.Fatalf("missing/unsupported state accepted on %s: %#v", runtime.GOOS, got)
	}
	if got := inventory.scan("", inventoryTestLimits); got.Status != putBackInventoryRefused {
		t.Fatal("missing scope accepted")
	}
}
