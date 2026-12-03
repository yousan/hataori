package supervisor

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
)

// These are normalized policy facts, not service/agent payload captures.
func approvedOrder(action string, provenance workerOrderTextOrigin) workerOrderFact {
	return workerOrderFact{Origin: workerOrderOrigin{Scope: "scope", Thread: 1, Turn: "turn", Action: action}, Worker: 2, Kind: workerOrderSend, Approved: true, Confirmed: true, Provenance: provenance}
}

func TestWorkerOrderAdmission(t *testing.T) {
	cases := []struct {
		name   string
		change func(*workerOrderHistory, *workerOrderFact)
	}{
		{"proposed", func(_ *workerOrderHistory, f *workerOrderFact) { f.Approved = false; f.Confirmed = false }},
		{"refused or unknown outcome", func(_ *workerOrderHistory, f *workerOrderFact) { f.Confirmed = false }},
		{"unapproved", func(_ *workerOrderHistory, f *workerOrderFact) { f.Approved = false }},
		{"unknown action", func(_ *workerOrderHistory, f *workerOrderFact) { f.Kind = "" }},
		{"other action", func(_ *workerOrderHistory, f *workerOrderFact) { f.Kind = "stop" }},
		{"missing provenance", func(_ *workerOrderHistory, f *workerOrderFact) { f.Provenance = "" }},
		{"unknown provenance", func(_ *workerOrderHistory, f *workerOrderFact) { f.Provenance = "unknown" }},
		{"cross scope", func(_ *workerOrderHistory, f *workerOrderFact) { f.Origin.Scope = "other" }},
		{"cross worker", func(_ *workerOrderHistory, f *workerOrderFact) { f.Worker++ }},
		{"missing thread", func(_ *workerOrderHistory, f *workerOrderFact) { f.Origin.Thread = 0 }},
		{"negative thread", func(_ *workerOrderHistory, f *workerOrderFact) { f.Origin.Thread = -1 }},
		{"missing turn", func(_ *workerOrderHistory, f *workerOrderFact) { f.Origin.Turn = "" }},
		{"missing action identity", func(_ *workerOrderHistory, f *workerOrderFact) { f.Origin.Action = "" }},
		{"unbound scope", func(s *workerOrderHistory, f *workerOrderFact) { s.Scope = ""; f.Origin.Scope = "" }},
		{"unbound worker", func(s *workerOrderHistory, f *workerOrderFact) { s.Worker = 0; f.Worker = 0 }},
		{"negative worker", func(s *workerOrderHistory, f *workerOrderFact) { s.Worker = -1; f.Worker = -1 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			first := approvedOrder("first", workerOrderOutside)
			state := workerOrderHistory{Scope: first.Origin.Scope, Worker: first.Worker, Accepted: []workerOrderFact{first}}
			fact := approvedOrder("next", workerOrderOutside)
			tc.change(&state, &fact)
			before, _ := json.Marshal(state)
			next, result := reduceWorkerOrder(state, fact)
			after, _ := json.Marshal(state)
			if result != workerOrderRefused || !reflect.DeepEqual(next, state) || string(before) != string(after) {
				t.Fatalf("admitted or changed invalid fact: %s", result)
			}
		})
	}
	for _, kind := range []workerOrderKind{workerOrderStart, workerOrderSend} {
		for _, provenance := range []workerOrderTextOrigin{workerOrderClean, workerOrderOutside} {
			t.Run(string(kind)+"/"+string(provenance), func(t *testing.T) {
				fact := approvedOrder("action", provenance)
				fact.Kind = kind
				state := workerOrderHistory{Scope: fact.Origin.Scope, Worker: fact.Worker}
				next, result := reduceWorkerOrder(state, fact)
				if result != workerOrderRecorded || !reflect.DeepEqual(next.Accepted, []workerOrderFact{fact}) {
					t.Fatal("valid order not retained")
				}
				origins, known := next.outsideOrigins()
				if !known || (provenance == workerOrderOutside && !reflect.DeepEqual(origins, []workerOrderOrigin{fact.Origin})) || (provenance == workerOrderClean && len(origins) != 0) {
					t.Fatal("wrong provenance")
				}
			})
		}
	}
}

func TestWorkerOrderReplayConflicts(t *testing.T) {
	fact := approvedOrder("action", workerOrderOutside)
	state := workerOrderHistory{Scope: fact.Origin.Scope, Worker: fact.Worker, Accepted: []workerOrderFact{fact}}
	for _, name := range []string{"identical", "thread", "turn", "scope", "worker", "kind", "provenance", "approval", "confirmation"} {
		t.Run(name, func(t *testing.T) {
			changed := fact
			want := workerOrderRefused
			switch name {
			case "identical":
				want = workerOrderReplay
			case "thread":
				changed.Origin.Thread++
			case "turn":
				changed.Origin.Turn = "later"
			case "scope":
				changed.Origin.Scope = "other"
			case "worker":
				changed.Worker++
			case "kind":
				changed.Kind = workerOrderStart
			case "provenance":
				changed.Provenance = workerOrderClean
			case "approval":
				changed.Approved = false
			case "confirmation":
				changed.Confirmed = false
			}
			next, result := reduceWorkerOrder(state, changed)
			if result != want || !reflect.DeepEqual(next, state) {
				t.Fatalf("got %s, want %s; history must not change", result, want)
			}
		})
	}
	// Clean identities also remain consumed; a changed marked replay is a conflict.
	clean := approvedOrder("clean", workerOrderClean)
	next, _ := reduceWorkerOrder(state, clean)
	clean.Provenance = workerOrderOutside
	if unchanged, result := reduceWorkerOrder(next, clean); result != workerOrderRefused || !reflect.DeepEqual(unchanged, next) {
		t.Fatal("clean identity forgotten")
	}
}

func TestWorkerOrderMonotonicInterleavings(t *testing.T) {
	facts := []workerOrderFact{approvedOrder("b", workerOrderOutside), approvedOrder("a", workerOrderClean), approvedOrder("d", workerOrderOutside), approvedOrder("c", workerOrderClean)}
	facts[0].Kind = workerOrderStart
	facts[1].Origin.Turn = "later-clean"
	facts[2].Origin.Thread, facts[2].Origin.Turn = 3, "another-conversation"
	facts[3].Origin.Thread, facts[3].Origin.Turn = 4, "replacement-clean"
	expected := slices.Clone(facts)
	slices.SortFunc(expected, func(a, b workerOrderFact) int {
		if a.Origin.Action < b.Origin.Action {
			return -1
		}
		if a.Origin.Action > b.Origin.Action {
			return 1
		}
		return 0
	})
	var visit func([]workerOrderFact, []workerOrderFact)
	count := 0
	visit = func(prefix, remaining []workerOrderFact) {
		if len(remaining) != 0 {
			for i, f := range remaining {
				rest := append(slices.Clone(remaining[:i]), remaining[i+1:]...)
				visit(append(slices.Clone(prefix), f), rest)
			}
			return
		}
		count++
		state := workerOrderHistory{Scope: "scope", Worker: 2}
		retained := map[workerOrderOrigin]bool{}
		for _, fact := range prefix {
			prior := slices.Clone(state.Accepted)
			next, result := reduceWorkerOrder(state, fact)
			if result != workerOrderRecorded {
				t.Fatalf("permutation %d refused", count)
			}
			if !reflect.DeepEqual(prior, state.Accepted) {
				t.Fatal("prior history changed")
			}
			if fact.Provenance == workerOrderOutside {
				retained[fact.Origin] = true
			}
			origins, known := next.outsideOrigins()
			if !known || len(origins) != len(retained) {
				t.Fatal("origin lost or invented")
			}
			for _, origin := range origins {
				if !retained[origin] {
					t.Fatal("wrong origin")
				}
			}
			raw, err := json.Marshal(next)
			if err != nil {
				t.Fatal(err)
			}
			var loaded workerOrderHistory
			if err := json.Unmarshal(raw, &loaded); err != nil {
				t.Fatal(err)
			}
			state = loaded
			reloaded, known := state.outsideOrigins()
			if !known || !reflect.DeepEqual(origins, reloaded) {
				t.Fatal("reload changed origins")
			}
			for _, accepted := range state.Accepted {
				if replay, result := reduceWorkerOrder(state, accepted); result != workerOrderReplay || !reflect.DeepEqual(replay, state) {
					t.Fatal("replay after reload changed history")
				}
			}
		}
		if !reflect.DeepEqual(state.Accepted, expected) {
			t.Fatal("arrival order changed final state")
		}
	}
	visit(nil, facts)
	if count != 24 {
		t.Fatalf("tested %d permutations", count)
	}
}

func TestWorkerOrderIsolation(t *testing.T) {
	fact := approvedOrder("same-action", workerOrderOutside)
	state := workerOrderHistory{Scope: "scope", Worker: 2, Accepted: make([]workerOrderFact, 0, 4)}
	backing := state.Accepted[:cap(state.Accepted)]
	next, result := reduceWorkerOrder(state, fact)
	if result != workerOrderRecorded || backing[0] != (workerOrderFact{}) {
		t.Fatal("input backing storage changed")
	}
	clean := approvedOrder("a-clean", workerOrderClean)
	later, _ := reduceWorkerOrder(next, clean)
	later.Accepted[1].Origin.Turn = "mutated"
	if next.Accepted[0] != fact {
		t.Fatal("output aliases input")
	}
	origins, _ := next.outsideOrigins()
	origins[0].Turn = "mutated"
	if next.Accepted[0] != fact {
		t.Fatal("origin projection aliases history")
	}
	for _, separate := range []workerOrderHistory{{Scope: "other", Worker: 2}, {Scope: "scope", Worker: 3}} {
		other := fact
		other.Origin.Scope, other.Worker, other.Provenance = separate.Scope, separate.Worker, workerOrderClean
		accepted, result := reduceWorkerOrder(separate, other)
		origins, known := accepted.outsideOrigins()
		if result != workerOrderRecorded || !known || len(origins) != 0 || next.Accepted[0] != fact {
			t.Fatal("unrelated history contaminated")
		}
	}
}

func TestWorkerOrderInvalidHistory(t *testing.T) {
	for _, name := range []string{"duplicate", "approval", "confirmation", "provenance", "scope", "worker", "action", "turn", "kind", "thread", "negative thread", "unknown provenance", "empty kind", "negative worker"} {
		t.Run(name, func(t *testing.T) {
			prior := approvedOrder("prior", workerOrderOutside)
			state := workerOrderHistory{Scope: "scope", Worker: 2, Accepted: []workerOrderFact{prior}}
			switch name {
			case "duplicate":
				state.Accepted = append(state.Accepted, prior)
			case "approval":
				state.Accepted[0].Approved = false
			case "confirmation":
				state.Accepted[0].Confirmed = false
			case "provenance":
				state.Accepted[0].Provenance = ""
			case "scope":
				state.Accepted[0].Origin.Scope = "other"
			case "worker":
				state.Accepted[0].Worker++
			case "action":
				state.Accepted[0].Origin.Action = ""
			case "turn":
				state.Accepted[0].Origin.Turn = ""
			case "kind":
				state.Accepted[0].Kind = "stop"
			case "thread":
				state.Accepted[0].Origin.Thread = 0
			case "negative thread":
				state.Accepted[0].Origin.Thread = -1
			case "unknown provenance":
				state.Accepted[0].Provenance = "unknown"
			case "empty kind":
				state.Accepted[0].Kind = ""
			case "negative worker":
				state.Worker = -1
				state.Accepted[0].Worker = -1
			}
			next, result := reduceWorkerOrder(state, approvedOrder("next", workerOrderClean))
			if result != workerOrderRefused || !reflect.DeepEqual(next, state) {
				t.Fatal("invalid history accepted or changed")
			}
			if origins, known := state.outsideOrigins(); known || origins != nil {
				t.Fatal("invalid history reported known provenance")
			}
		})
	}
	if origins, known := (workerOrderHistory{}).outsideOrigins(); known || origins != nil {
		t.Fatal("unbound history reported clean")
	}
}

func TestWorkerOrderConflictingInterleavings(t *testing.T) {
	for _, firstOrigin := range []workerOrderTextOrigin{workerOrderClean, workerOrderOutside} {
		first := approvedOrder("same", firstOrigin)
		state, result := reduceWorkerOrder(workerOrderHistory{Scope: "scope", Worker: 2}, first)
		if result != workerOrderRecorded {
			t.Fatal("first fact refused")
		}
		conflict := first
		if firstOrigin == workerOrderClean {
			conflict.Provenance = workerOrderOutside
		} else {
			conflict.Provenance = workerOrderClean
		}
		next, result := reduceWorkerOrder(state, conflict)
		if result != workerOrderRefused || !reflect.DeepEqual(next, state) {
			t.Fatal("conflict changed established history")
		}
		// Refusal is not clean and must stop integration; it cannot establish which
		// of two contradictory caller assertions is authoritative.
	}
}

func TestWorkerOrderUnsortedHistory(t *testing.T) {
	b, a := approvedOrder("b", workerOrderOutside), approvedOrder("a", workerOrderOutside)
	state := workerOrderHistory{Scope: "scope", Worker: 2, Accepted: []workerOrderFact{b, a}}
	for _, fact := range []workerOrderFact{a, b} {
		next, result := reduceWorkerOrder(state, fact)
		if result != workerOrderReplay || !reflect.DeepEqual(next, state) {
			t.Fatal("replay reordered supplied history")
		}
	}
	invalid := a
	invalid.Approved = false
	if next, result := reduceWorkerOrder(state, invalid); result != workerOrderRefused || !reflect.DeepEqual(next, state) {
		t.Fatal("refusal changed supplied history")
	}
	origins, known := state.outsideOrigins()
	if !known || !reflect.DeepEqual(origins, []workerOrderOrigin{a.Origin, b.Origin}) {
		t.Fatal("projection is not deterministic")
	}
}
