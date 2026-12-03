package supervisor

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// These are normalized policy facts, not fabricated service/agent captures.
func TestHeldFreshnessFacts(t *testing.T) {
	current := heldContentRequest{"request", 2, "scope", "notes/file", versionOf("shown")}
	observation := heldContentObservation{current.Scope, current.Path, current.DisplayedHash}
	tests := []struct {
		name   string
		change func(*heldFreshnessState, *heldContentRequest, *heldContentObservation)
		want   heldFreshnessResult
	}{
		{"exact", func(*heldFreshnessState, *heldContentRequest, *heldContentObservation) {}, heldContentFresh},
		{"changed", func(_ *heldFreshnessState, _ *heldContentRequest, o *heldContentObservation) {
			o.Hash = versionOf("changed")
		}, heldContentStale},
		{"missing or unknown", func(_ *heldFreshnessState, _ *heldContentRequest, o *heldContentObservation) { o.Hash = "" }, heldContentStale},
		{"malformed observation", func(_ *heldFreshnessState, _ *heldContentRequest, o *heldContentObservation) { o.Hash = "unknown" }, heldContentStale},
		{"uppercase observation", func(_ *heldFreshnessState, _ *heldContentRequest, o *heldContentObservation) {
			o.Hash = strings.ToUpper(o.Hash)
		}, heldContentStale},
		{"wrong request scope", func(_ *heldFreshnessState, r *heldContentRequest, _ *heldContentObservation) { r.Scope = "other" }, heldContentRefused},
		{"wrong request path", func(_ *heldFreshnessState, r *heldContentRequest, _ *heldContentObservation) { r.Path = "notes/other" }, heldContentRefused},
		{"wrong observed scope", func(_ *heldFreshnessState, _ *heldContentRequest, o *heldContentObservation) { o.Scope = "other" }, heldContentRefused},
		{"wrong observed path", func(_ *heldFreshnessState, _ *heldContentRequest, o *heldContentObservation) { o.Path = "notes/other" }, heldContentRefused},
		{"superseded", func(_ *heldFreshnessState, r *heldContentRequest, _ *heldContentObservation) { r.Revision-- }, heldContentRefused},
		{"future revision", func(_ *heldFreshnessState, r *heldContentRequest, _ *heldContentObservation) { r.Revision++ }, heldContentRefused},
		{"different identity", func(_ *heldFreshnessState, r *heldContentRequest, _ *heldContentObservation) { r.ID = "other" }, heldContentRefused},
		{"changed display", func(_ *heldFreshnessState, r *heldContentRequest, _ *heldContentObservation) {
			r.DisplayedHash = versionOf("different")
		}, heldContentRefused},
		{"empty identity", func(s *heldFreshnessState, r *heldContentRequest, _ *heldContentObservation) {
			s.Current.ID = ""
			r.ID = ""
		}, heldContentRefused},
		{"zero revision", func(s *heldFreshnessState, r *heldContentRequest, _ *heldContentObservation) {
			s.Current.Revision = 0
			r.Revision = 0
		}, heldContentRefused},
		{"missing displayed hash", func(s *heldFreshnessState, r *heldContentRequest, o *heldContentObservation) {
			s.Current.DisplayedHash = ""
			r.DisplayedHash = ""
			o.Hash = ""
		}, heldContentRefused},
		{"invalid equal hashes", func(s *heldFreshnessState, r *heldContentRequest, o *heldContentObservation) {
			s.Current.DisplayedHash = "invalid"
			r.DisplayedHash = "invalid"
			o.Hash = "invalid"
		}, heldContentRefused},
		{"uppercase equal hashes", func(s *heldFreshnessState, r *heldContentRequest, o *heldContentObservation) {
			s.Current.DisplayedHash = strings.ToUpper(s.Current.DisplayedHash)
			r.DisplayedHash = s.Current.DisplayedHash
			o.Hash = s.Current.DisplayedHash
		}, heldContentRefused},
		{"short equal hashes", func(s *heldFreshnessState, r *heldContentRequest, o *heldContentObservation) {
			s.Current.DisplayedHash = strings.Repeat("a", 62)
			r.DisplayedHash = s.Current.DisplayedHash
			o.Hash = s.Current.DisplayedHash
		}, heldContentRefused},
		{"long equal hashes", func(s *heldFreshnessState, r *heldContentRequest, o *heldContentObservation) {
			s.Current.DisplayedHash = strings.Repeat("a", 66)
			r.DisplayedHash = s.Current.DisplayedHash
			o.Hash = s.Current.DisplayedHash
		}, heldContentRefused},
		{"replay ignores later observation", func(s *heldFreshnessState, r *heldContentRequest, o *heldContentObservation) {
			s.Consumed = []heldContentRequest{*r}
			o.Scope = "other"
			o.Path = "notes/other"
			o.Hash = ""
		}, heldContentReplay},
		{"empty scope", func(s *heldFreshnessState, r *heldContentRequest, o *heldContentObservation) {
			s.Current.Scope = ""
			r.Scope = ""
			o.Scope = ""
		}, heldContentRefused},
		{"invalid path", func(s *heldFreshnessState, r *heldContentRequest, o *heldContentObservation) {
			s.Current.Path = "../file"
			r.Path = "../file"
			o.Path = "../file"
		}, heldContentRefused},
		{"replay", func(s *heldFreshnessState, r *heldContentRequest, _ *heldContentObservation) {
			s.Consumed = []heldContentRequest{*r}
		}, heldContentReplay},
		{"replay after content changes", func(s *heldFreshnessState, r *heldContentRequest, o *heldContentObservation) {
			s.Consumed = []heldContentRequest{*r}
			o.Hash = versionOf("later")
		}, heldContentReplay},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state, request, observed := heldFreshnessState{Current: current}, current, observation
			tt.change(&state, &request, &observed)
			before, _ := json.Marshal(state)
			next, result := reduceHeldFreshness(state, request, observed)
			if result != tt.want {
				t.Fatalf("result = %s, want %s", result, tt.want)
			}
			after, _ := json.Marshal(state)
			if string(before) != string(after) {
				t.Fatal("input state mutated")
			}
			if result != heldContentFresh && !reflect.DeepEqual(next, state) {
				t.Fatal("non-fresh result changed state")
			}
			if result == heldContentFresh && (next.Current != current || !reflect.DeepEqual(next.Consumed, []heldContentRequest{request})) {
				t.Fatalf("unexpected fresh state: %+v", next)
			}
		})
	}
}

func TestHeldFreshnessRetainedHistory(t *testing.T) {
	first := heldContentRequest{"first", 1, "scope", "notes/file", versionOf("")}
	state, result := reduceHeldFreshness(heldFreshnessState{Current: first}, first, heldContentObservation{first.Scope, first.Path, first.DisplayedHash})
	if result != heldContentFresh {
		t.Fatal("existing empty file was not fresh")
	}
	second := first
	second.ID, second.Revision, second.DisplayedHash = "second", 2, versionOf("later")
	state.Current = second // Authoritative request replacement is a caller obligation.
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var reloaded heldFreshnessState
	if err := json.Unmarshal(raw, &reloaded); err != nil {
		t.Fatal(err)
	}
	observation := heldContentObservation{second.Scope, second.Path, second.DisplayedHash}
	if next, result := reduceHeldFreshness(reloaded, first, observation); result != heldContentReplay || !reflect.DeepEqual(next, reloaded) {
		t.Fatal("old identity was not retained as replay")
	}
	conflict := first
	conflict.DisplayedHash = second.DisplayedHash
	if next, result := reduceHeldFreshness(reloaded, conflict, observation); result != heldContentRefused || !reflect.DeepEqual(next, reloaded) {
		t.Fatal("conflicting replay accepted")
	}
	// Spare capacity catches accidental append into the caller's backing array.
	reloaded.Consumed = append(make([]heldContentRequest, 0, 4), reloaded.Consumed...)
	backing := reloaded.Consumed[:cap(reloaded.Consumed)]
	next, result := reduceHeldFreshness(reloaded, second, observation)
	if result != heldContentFresh || len(next.Consumed) != 2 {
		t.Fatal("new request not consumed independently")
	}
	if backing[1] != (heldContentRequest{}) {
		t.Fatal("input backing array mutated")
	}
	next.Consumed[0].ID = "mutated"
	if reloaded.Consumed[0] != first {
		t.Fatal("output aliases prior history")
	}
	// Returning to old bytes cannot revive a superseded unconsumed revision.
	old := second
	old.DisplayedHash = first.DisplayedHash
	reloaded.Current = heldContentRequest{"third", 3, first.Scope, first.Path, first.DisplayedHash}
	if _, result := reduceHeldFreshness(reloaded, old, heldContentObservation{first.Scope, first.Path, first.DisplayedHash}); result != heldContentRefused {
		t.Fatal("superseded content revived")
	}
}

func TestHeldFreshnessInvalidHistory(t *testing.T) {
	current := heldContentRequest{"current", 2, "scope", "notes/file", versionOf("text")}
	prior := current
	prior.ID, prior.Revision = "prior", 1
	for _, name := range []string{"scope", "path", "future", "conflict", "duplicate", "hash"} {
		t.Run(name, func(t *testing.T) {
			state := heldFreshnessState{Current: current, Consumed: []heldContentRequest{prior}}
			switch name {
			case "scope":
				state.Consumed[0].Scope = "other"
			case "path":
				state.Consumed[0].Path = "notes/other"
			case "future":
				state.Consumed[0].Revision = 3
			case "conflict":
				state.Consumed[0].Revision = 2
			case "duplicate":
				state.Consumed = append(state.Consumed, prior)
			case "hash":
				state.Consumed[0].DisplayedHash = ""
			}
			next, result := reduceHeldFreshness(state, current, heldContentObservation{current.Scope, current.Path, current.DisplayedHash})
			if result != heldContentRefused || !reflect.DeepEqual(next, state) {
				t.Fatal("invalid supplied history accepted or changed")
			}
		})
	}
}

func TestHeldFreshnessRevisionIdentity(t *testing.T) {
	first := heldContentRequest{"request", 1, "scope", "notes/file", versionOf("text")}
	current := first
	current.Revision = 2
	state := heldFreshnessState{Current: current, Consumed: []heldContentRequest{first}}
	observed := heldContentObservation{current.Scope, current.Path, current.DisplayedHash}
	if _, result := reduceHeldFreshness(state, first, observed); result != heldContentReplay {
		t.Fatal("old press was not replay")
	}
	if next, result := reduceHeldFreshness(state, current, observed); result != heldContentFresh || len(next.Consumed) != 2 {
		t.Fatal("new revision was not independent")
	}
}
