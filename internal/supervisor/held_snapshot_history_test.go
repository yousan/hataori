package supervisor

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// These are accepted history facts composed with real private snapshots, not
// agent/service payloads or an implementation of the held-file policy.
func verifiedHistoryOriginal(t *testing.T, f snapshotFixture, ref snapshotRef) (heldOriginal, []byte, bool) {
	t.Helper()
	state, err := os.OpenRoot(f.stateDir)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	w := placing{path: ref.binding.Path, was: ref.binding.Version}
	content, absent, err := (&fileSnapshots{state: state}).read(ref, ref.binding.Scope, w)
	if err != nil {
		t.Fatal(err)
	}
	return heldOriginal{Binding: ref.binding, Digest: ref.digest}, content, absent
}

func reloadSnapshotHistory(t *testing.T, h heldHistory) heldHistory {
	t.Helper()
	raw, err := marshalHeldHistory(h)
	if err != nil {
		t.Fatal(err)
	}
	got, err := unmarshalHeldHistory(raw)
	if err != nil || !reflect.DeepEqual(got, h) {
		t.Fatalf("history codec changed accepted facts: got=%+v want=%+v err=%v", got, h, err)
	}
	return got
}

func TestHeldSnapshotHistoryOriginalAndLaterVersions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content []byte
		absent  bool
	}{
		{name: "absent", absent: true},
		{name: "empty", content: []byte{}},
		{name: "nonempty", content: []byte("original\x00\xff\r\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSnapshotFixture(t)
			w := placing{path: "notes/file"}
			if !tc.absent {
				w = f.put(t, w.path, tc.content)
			}
			ref, err := f.snapshots.prepare(f.source, "scope", w)
			if err != nil {
				t.Fatal(err)
			}
			original, content, absent := verifiedHistoryOriginal(t, f, ref)
			if absent != tc.absent || !bytes.Equal(content, tc.content) || (original.Binding.Version == "") != absent {
				t.Fatalf("original absence/content confused: original=%+v content=%q absent=%v", original, content, absent)
			}
			if !absent && original.Binding.Version != versionOf(string(content)) {
				t.Fatal("original version does not identify verified content")
			}

			first, changed := versionOf("first accepted write"), versionOf("changed accepted write")
			events := []heldHistoryEvent{
				{ID: "first", Scope: "scope", Path: w.path, Kind: heldWrite, Expected: w.was, Version: first, Writer: 41, Turn: 7},
				{ID: "changed", Scope: "scope", Path: w.path, Kind: heldWrite, Expected: first, Version: changed, Writer: 52, Turn: 8},
				{ID: "original bytes again", Scope: "scope", Path: w.path, Kind: heldWrite, Expected: changed, Version: versionOf(string(content)), Writer: 41, Turn: 9},
			}
			if absent {
				// Writing zero bytes creates an empty file, not original absence.
				// Only an explicit missing observation records absence again.
				events = append(events, heldHistoryEvent{ID: "absent again", Scope: "scope", Path: w.path, Kind: heldMissing, Expected: events[2].Version})
			}
			var history heldHistory
			for i, event := range events {
				history = reloadSnapshotHistory(t, historyAppend(t, history, original, event))
				if history.Original != original || !reflect.DeepEqual(history.Events, events[:i+1]) {
					t.Fatal("reload changed the first original or accepted writer/turn identities")
				}
			}
			versions, err := heldWriteVersions(history)
			if err != nil || !reflect.DeepEqual(versions, []string{first, changed, events[2].Version}) {
				t.Fatalf("return to original bytes erased intervening writes: %v, %v", versions, err)
			}
			replayed := reloadSnapshotHistory(t, historyAppend(t, history, original, events[0]))
			if !reflect.DeepEqual(replayed, history) {
				t.Fatal("replaying the first identity changed later writes")
			}

			// Change only disposable source content. The private snapshot still
			// supplies the first binding after history serialization/reload.
			f.put(t, w.path, []byte("later source content"))
			again, err := f.snapshots.prepare(f.source, "scope", w)
			if err != nil || again != ref {
				t.Fatalf("later source replaced original snapshot: %v", err)
			}
			got, gotContent, gotAbsent := verifiedHistoryOriginal(t, f, again)
			if got != history.Original || gotAbsent != absent || !bytes.Equal(gotContent, content) {
				t.Fatal("history no longer identifies its immutable original")
			}
		})
	}
}

func TestHeldSnapshotHistoryRefusesOriginalSubstitution(t *testing.T) {
	for _, field := range []string{"scope", "path", "version", "digest"} {
		t.Run(field, func(t *testing.T) {
			f := newSnapshotFixture(t)
			w := f.put(t, "notes/file", []byte("original"))
			ref, err := f.snapshots.prepare(f.source, "scope", w)
			if err != nil {
				t.Fatal(err)
			}
			original, _, _ := verifiedHistoryOriginal(t, f, ref)
			prior := reloadSnapshotHistory(t, historyAppend(t, heldHistory{}, original,
				heldHistoryEvent{ID: "first", Scope: "scope", Path: w.path, Kind: heldWrite, Expected: w.was, Version: versionOf("first"), Writer: 41, Turn: 7}))
			// Retain spare backing storage so a refused append cannot hide a
			// mutation outside the visible slice.
			storage := make([]heldHistoryEvent, 3)
			copy(storage, prior.Events)
			storage[1].ID, storage[2].ID = "retained one", "retained two"
			prior.Events = storage[:1]
			beforeStorage := append([]heldHistoryEvent(nil), storage...)

			otherScope, otherWrite := "scope", w
			switch field {
			case "scope", "digest":
				otherScope = "other scope"
			case "path":
				otherWrite = f.put(t, "notes/other", []byte("original"))
			case "version":
				otherWrite = f.put(t, w.path, []byte("later original"))
			}
			otherRef, err := f.snapshots.prepare(f.source, otherScope, otherWrite)
			if err != nil {
				t.Fatal(err)
			}
			candidate, _, _ := verifiedHistoryOriginal(t, f, otherRef)
			readRef := otherRef
			if field == "digest" {
				// Substitute a different verified envelope digest while keeping
				// the expected binding; its syntax alone must not suffice.
				candidate.Binding = original.Binding
				readRef.binding = ref.binding
			}
			if candidate == original || !candidate.valid() {
				t.Fatal("substitution must be different but structurally valid")
			}

			paths := []string{f.sentinel, filepath.Join(f.sourceDir, w.path),
				filepath.Join(f.stateDir, snapshotDirectory, ref.binding.name()),
				filepath.Join(f.stateDir, snapshotDirectory, otherRef.binding.name())}
			beforeFiles := make([][]byte, len(paths))
			for i, path := range paths {
				beforeFiles[i], err = os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
			}
			before, err := marshalHeldHistory(prior)
			if err != nil {
				t.Fatal(err)
			}
			content, absent, err := f.snapshots.read(readRef, "scope", w)
			if !errors.Is(err, errSnapshot) || content != nil || absent {
				t.Fatalf("substituted snapshot read accepted: content=%q absent=%v err=%v", content, absent, err)
			}
			// Independently check the reducer's first-original guard using
			// facts valid for the candidate itself, not a malformed event.
			event := heldHistoryEvent{ID: "second", Scope: candidate.Binding.Scope, Path: candidate.Binding.Path,
				Kind: heldWrite, Expected: prior.Events[0].Version, Version: versionOf("second"), Writer: 52, Turn: 8}
			got, err := reduceHeldHistory(prior, candidate, event)
			if !errors.Is(err, errHeldHistory) {
				t.Fatalf("original %s substitution accepted: %v", field, err)
			}
			for _, history := range []heldHistory{prior, got} {
				after, err := marshalHeldHistory(history)
				if err != nil || !bytes.Equal(after, before) {
					t.Fatalf("refusal changed prior/returned history: %v", err)
				}
			}
			if !reflect.DeepEqual(storage, beforeStorage) {
				t.Fatal("refusal changed prior backing storage")
			}
			for i, path := range paths {
				after, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(after, beforeFiles[i]) {
					t.Fatalf("refusal changed snapshot/source/sentinel fixture %d: %v", i, err)
				}
			}
		})
	}
}
