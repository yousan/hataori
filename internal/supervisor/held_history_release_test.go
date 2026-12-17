package supervisor

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
)

// These are normalized accepted writes and explicit authority/display facts,
// not captured service payloads or live approval. This composition observes
// admitted content only; it never releases files, clears marks or restores data.
type historyReleaseFixture struct {
	histories [2]heldHistory
	writes    [2][]heldHistoryEvent
	originals [2]heldOriginal
	state     heldFreshnessState
	old       heldContentRequest
	consumes  int
}

func reloadReleaseHistory(t *testing.T, h heldHistory) heldHistory {
	t.Helper()
	raw, err := marshalHeldHistory(h)
	if err != nil {
		t.Fatal(err)
	}
	got, err := unmarshalHeldHistory(raw)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func newHistoryReleaseFixture(t *testing.T) *historyReleaseFixture {
	t.Helper()
	f := &historyReleaseFixture{}
	a, b := versionOf("content A\n"), versionOf("content B\n")
	for i, path := range []string{"notes/first.md", "notes/second.md"} {
		original := heldOriginal{
			Binding: snapshotBinding{"scope", path, versionOf("original " + path)},
			Digest:  versionOf("snapshot identity " + path),
		}
		f.originals[i] = original
		versions := []string{a, b, a}
		if i == 1 {
			// The second path also ends at A: a hash alone cannot bind a press.
			versions = []string{b, a}
		}
		previous := original.Binding.Version
		for j, version := range versions {
			event := heldHistoryEvent{
				ID: fmt.Sprintf("%s/write/%d", path, j+1), Scope: "scope", Path: path,
				Kind: heldWrite, Expected: previous, Version: version,
				Writer: 42, Turn: int64(j + 1),
			}
			if j == 1 {
				event.Writer = 99
			}
			f.writes[i] = append(f.writes[i], event)
			f.histories[i] = historyAppend(t, f.histories[i], original, event)
			previous = version
			if i == 0 && j == 0 {
				f.old = heldContentRequest{ID: "release-first", Revision: 1, Scope: "scope", Path: path, DisplayedHash: version}
			}
		}
		f.histories[i] = reloadReleaseHistory(t, f.histories[i])
	}
	h := f.histories[0]
	f.state.Current = heldContentRequest{
		ID: f.old.ID, Revision: 3, Scope: h.Original.Binding.Scope, Path: h.Original.Binding.Path,
		DisplayedHash: h.Events[len(h.Events)-1].Version,
	}
	// Exercise the merged document/text path once without repeating its display
	// matrix. Complete display remains an independently supplied fixture fact.
	doc, err := buildHeldReviewDocument(f.state.Current, heldReviewContent{
		Scope: "scope", Path: "notes/first.md", Exists: true, Content: []byte("content A\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	text, err := composeHeldReviewText(doc, func(s string) (string, error) { return "[literal]\n" + s + "\n[end]", nil })
	if err != nil || text.identity() != f.state.Current || text.presentation() == "" {
		t.Fatalf("current review presentation = %+v, %v", text, err)
	}
	return f
}

func (f *historyReleaseFixture) admit(t *testing.T, request heldContentRequest) heldFreshnessResult {
	t.Helper()
	current := f.state.Current
	result, err := admitHeldReleaseRequest(heldReleasePress{Actor: "person", Explicit: true, Request: request}, heldReleaseAdmission{
		Serialize: func(body func() error) error { return body() },
		Load:      func(heldContentRequest) (heldFreshnessState, error) { return f.state, nil },
		Authorize: func(heldReleasePress) (heldReleaseAuthority, error) {
			return heldReleaseAuthority{Actor: "person", Scope: current.Scope, Human: true, MayRelease: true}, nil
		},
		Display: func(heldContentRequest) (heldReleaseDisplay, error) {
			return heldReleaseDisplay{Request: current, CompleteLiteral: true}, nil
		},
		Observe: func(heldContentRequest) (heldContentObservation, error) {
			h := f.histories[0]
			return heldContentObservation{Scope: h.Original.Binding.Scope, Path: h.Original.Binding.Path, Hash: h.Events[len(h.Events)-1].Version}, nil
		},
		Consume: func(next heldFreshnessState) error {
			f.consumes++
			f.state = next
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result == heldContentFresh {
		// Only successful fresh admission becomes an observation in the bound
		// history. This is test composition, not production release wiring.
		event := historyReleaseObservation(request)
		f.histories[0] = historyAppend(t, f.histories[0], f.histories[0].Original, event)
	}
	for i, h := range f.histories {
		f.histories[i] = reloadReleaseHistory(t, h)
	}
	return result
}

func historyReleaseObservation(r heldContentRequest) heldHistoryEvent {
	return heldHistoryEvent{
		ID: fmt.Sprintf("%s/revision/%d", r.ID, r.Revision), Scope: r.Scope, Path: r.Path,
		Kind: heldReleaseContent, Expected: r.DisplayedHash, Version: r.DisplayedHash,
	}
}

// The same oracle checks successful composition and the named negative
// controls below. It compares every event, including repeated hashes and each
// writer/turn, rather than just the current hash or number of distinct versions.
func historyReleaseMismatch(got, want [2]heldHistory) string {
	for i := range want {
		if got[i].Original != want[i].Original {
			return fmt.Sprintf("path %d: original binding changed", i)
		}
		if !reflect.DeepEqual(got[i].Events, want[i].Events) {
			return fmt.Sprintf("path %d: ordered events or writer/turn attribution changed", i)
		}
		versions, err := heldWriteVersions(got[i])
		wantVersions, wantErr := heldWriteVersions(want[i])
		if err != nil || wantErr != nil || !slices.Equal(versions, wantVersions) {
			return fmt.Sprintf("path %d: accepted write versions changed", i)
		}
	}
	return ""
}

func (f *historyReleaseFixture) expected(released bool) [2]heldHistory {
	var want [2]heldHistory
	for i := range want {
		want[i] = heldHistory{Original: f.originals[i], Events: slices.Clone(f.writes[i])}
	}
	if released {
		want[0].Events = append(want[0].Events, historyReleaseObservation(f.state.Current))
	}
	return want
}

func TestHeldHistoryReleasePreservesIndependentHistories(t *testing.T) {
	f := newHistoryReleaseFixture(t)
	if mismatch := historyReleaseMismatch(f.histories, f.expected(false)); mismatch != "" {
		t.Fatal(mismatch)
	}
	if f.old.DisplayedHash != f.state.Current.DisplayedHash || f.old.Revision == f.state.Current.Revision {
		t.Fatal("fixture must return to A under a new request revision")
	}
	if got := f.admit(t, f.state.Current); got != heldContentFresh || f.consumes != 1 {
		t.Fatalf("admission = %s, consumes = %d; want fresh once", got, f.consumes)
	}
	if !reflect.DeepEqual(f.state.Consumed, []heldContentRequest{f.state.Current}) {
		t.Fatal("admission did not retain the exact consumed request")
	}
	if mismatch := historyReleaseMismatch(f.histories, f.expected(true)); mismatch != "" {
		t.Fatal(mismatch)
	}
	versions, err := heldWriteVersions(f.histories[0])
	if err != nil || !slices.Equal(versions, []string{versionOf("content A\n"), versionOf("content B\n")}) {
		t.Fatal("A -> B -> A lost a prior accepted version or counted the observation as a write")
	}
}

func TestHeldHistoryReleaseRejectsWithoutObservation(t *testing.T) {
	for _, name := range []string{"cross-path", "cross-scope", "old-revision-after-return-to-A", "changed-content", "replay"} {
		t.Run(name, func(t *testing.T) {
			f := newHistoryReleaseFixture(t)
			request := f.state.Current
			switch name {
			case "cross-path":
				request.Path = f.histories[1].Original.Binding.Path
			case "cross-scope":
				request.Scope = "other-scope"
			case "old-revision-after-return-to-A":
				request = f.old
			case "changed-content":
				event := heldHistoryEvent{ID: "changed-after-display", Scope: request.Scope, Path: request.Path,
					Kind: heldWrite, Expected: request.DisplayedHash, Version: versionOf("content B\n"), Writer: 99, Turn: 4}
				f.histories[0] = historyAppend(t, f.histories[0], f.originals[0], event)
			case "replay":
				if got := f.admit(t, request); got != heldContentFresh {
					t.Fatalf("initial admission = %s", got)
				}
			}
			before := [2]heldHistory{reloadReleaseHistory(t, f.histories[0]), reloadReleaseHistory(t, f.histories[1])}
			state, consumes := f.state, f.consumes
			wantResult := heldContentRefused
			if name == "changed-content" {
				wantResult = heldContentStale
			} else if name == "replay" {
				wantResult = heldContentReplay
			}
			if got := f.admit(t, request); got != wantResult || f.consumes != consumes || !reflect.DeepEqual(f.state, state) {
				t.Fatalf("admission = %s, consumes = %d; want %s with unchanged consumption", got, f.consumes-consumes, wantResult)
			}
			if mismatch := historyReleaseMismatch(f.histories, before); mismatch != "" {
				t.Fatal("non-fresh press changed history: " + mismatch)
			}
		})
	}
}

func TestHeldHistoryReleaseNegativeControls(t *testing.T) {
	for _, name := range []string{"substitute-other-path", "discard-earlier-writes"} {
		t.Run(name, func(t *testing.T) {
			f := newHistoryReleaseFixture(t)
			if got := f.admit(t, f.state.Current); got != heldContentFresh {
				t.Fatalf("admission = %s", got)
			}
			want := f.expected(true)
			if mismatch := historyReleaseMismatch(f.histories, want); mismatch != "" {
				t.Fatal(mismatch)
			}
			switch name {
			case "substitute-other-path":
				f.histories[0] = f.histories[1]
			case "discard-earlier-writes":
				// Rebuild a valid but lossy history through the real reducer.
				// Current bytes and the latest writer/turn remain identical.
				last := f.writes[0][len(f.writes[0])-1]
				last.Expected = f.originals[0].Binding.Version
				short := historyAppend(t, heldHistory{}, f.originals[0], last)
				f.histories[0] = historyAppend(t, short, f.originals[0], historyReleaseObservation(f.state.Current))
			}
			for i, h := range f.histories {
				f.histories[i] = reloadReleaseHistory(t, h)
			}
			if mismatch := historyReleaseMismatch(f.histories, want); mismatch == "" {
				t.Fatal("composition assertions did not detect " + name)
			}
		})
	}
}
