package supervisor

import (
	"encoding/json"
	"reflect"
	"testing"
)

// Explicit normalized facts, not service/API/event captures.
func requestOutcomeFixture() requestCreation {
	return requestCreation{requestProducer{"scope", "request", requestProvenanceProposal, WakeOrigin{Thread: 7, Turn: 1}, WakeOutside}, "request-marker"}
}

func TestRequestOutcomeRetainsProducerAcrossReloadAndReplacement(t *testing.T) {
	for _, kind := range []requestProvenanceKind{requestProvenanceProposal, requestProvenanceInterrupt} {
		for _, terminal := range []requestTerminalKind{requestTerminalAllowed, requestTerminalDenied, requestTerminalCancelled, requestTerminalFailed} {
			t.Run(string(kind)+"/"+string(terminal), func(t *testing.T) {
				creation := requestOutcomeFixture()
				creation.Producer.Kind = kind
				state, result := reduceRequestCreation(requestOutcomeHistory{Scope: "scope"}, creation)
				if result != requestOutcomeRecorded {
					t.Fatal(result)
				}
				// A replacement conversation in the same thread is explicitly clean.
				replacement := creation
				replacement.Producer.ID = "replacement"
				replacement.Producer.Origin.Turn++
				replacement.Producer.Provenance = WakeClean
				state, result = reduceRequestCreation(state, replacement)
				if result != requestOutcomeRecorded {
					t.Fatal(result)
				}
				raw, _ := json.Marshal(state)
				var reopened requestOutcomeHistory
				if err := json.Unmarshal(raw, &reopened); err != nil {
					t.Fatal(err)
				}
				outcome := requestTerminalOutcome{creation.Producer, terminal, "outcome-marker"}
				reopened, result = reduceRequestOutcome(reopened, outcome)
				if result != requestOutcomeRecorded {
					t.Fatal(result)
				}
				raw, _ = json.Marshal(reopened)
				if err := json.Unmarshal(raw, &state); err != nil {
					t.Fatal(err)
				}
				var items []WakeItem
				for i, c := range []requestCreation{creation, replacement} {
					if i == 1 {
						state, result = reduceRequestOutcome(state, requestTerminalOutcome{c.Producer, terminal, "clean-outcome"})
						if result != requestOutcomeRecorded {
							t.Fatal(result)
						}
					}
					item, err := state.outcomeWake(c.Producer.ID, WakeItemID{Position: uint64(i + 1)}, 9)
					if err != nil || item.Origin != c.Producer.Origin || item.Provenance != c.Producer.Provenance {
						t.Fatalf("lost producer: %+v %v", item, err)
					}
					items = append(items, item)
				}
				groups, err := PartitionWakeItems(items)
				if err != nil || len(groups) != 2 || groups[0].Provenance != WakeOutside || groups[1].Provenance != WakeClean {
					t.Fatalf("provenance mixed: %+v %v", groups, err)
				}
				for _, r := range state.Requests {
					if r.Creation.Producer.ID == creation.Producer.ID && (r.Creation != creation || *r.Outcome != outcome) {
						t.Fatalf("lost request/outcome text or origin: %+v", r)
					}
				}
			})
		}
	}
}

func TestRequestOutcomeCreationReplayAndIDConflicts(t *testing.T) {
	creation := requestOutcomeFixture()
	state, _ := reduceRequestCreation(requestOutcomeHistory{Scope: "scope"}, creation)
	for name, change := range map[string]func(*requestCreation){
		"identical":  func(*requestCreation) {},
		"scope":      func(c *requestCreation) { c.Producer.Scope = "other" },
		"kind":       func(c *requestCreation) { c.Producer.Kind = requestProvenanceInterrupt },
		"thread":     func(c *requestCreation) { c.Producer.Origin.Thread++ },
		"turn":       func(c *requestCreation) { c.Producer.Origin.Turn++ },
		"provenance": func(c *requestCreation) { c.Producer.Provenance = WakeClean },
		"text":       func(c *requestCreation) { c.Text = "changed" },
	} {
		t.Run(name, func(t *testing.T) {
			changed := creation
			change(&changed)
			next, result := reduceRequestCreation(state, changed)
			want := requestOutcomeRefused
			if name == "identical" {
				want = requestOutcomeReplay
			}
			if result != want || !reflect.DeepEqual(next, state) {
				t.Fatalf("%s: %s %+v", name, result, next)
			}
		})
	}
}

func TestRequestOutcomeBindingAndTerminalReplay(t *testing.T) {
	creation := requestOutcomeFixture()
	state, _ := reduceRequestCreation(requestOutcomeHistory{Scope: "scope"}, creation)
	base := requestTerminalOutcome{creation.Producer, requestTerminalDenied, "refusal-marker"}
	for name, change := range map[string]func(*requestTerminalOutcome){
		"wrong scope":        func(o *requestTerminalOutcome) { o.Producer.Scope = "other" },
		"missing request":    func(o *requestTerminalOutcome) { o.Producer.ID = "missing" },
		"wrong kind":         func(o *requestTerminalOutcome) { o.Producer.Kind = requestProvenanceInterrupt },
		"wrong thread":       func(o *requestTerminalOutcome) { o.Producer.Origin.Thread++ },
		"wrong turn":         func(o *requestTerminalOutcome) { o.Producer.Origin.Turn++ },
		"later clean":        func(o *requestTerminalOutcome) { o.Producer.Provenance = WakeClean },
		"unknown provenance": func(o *requestTerminalOutcome) { o.Producer.Provenance = WakeProvenanceUnknown },
		"not terminal":       func(o *requestTerminalOutcome) { o.Kind = "pending" },
	} {
		t.Run(name, func(t *testing.T) {
			outcome := base
			change(&outcome)
			next, result := reduceRequestOutcome(state, outcome)
			if result != requestOutcomeRefused || !reflect.DeepEqual(next, state) {
				t.Fatalf("accepted wrong binding: %s %+v", result, next)
			}
		})
	}
	next, result := reduceRequestOutcome(requestOutcomeHistory{Scope: "scope"}, base)
	if result != requestOutcomeRefused || len(next.Requests) != 0 {
		t.Fatal("outcome without creation admitted")
	}
	finished, result := reduceRequestOutcome(state, base)
	if result != requestOutcomeRecorded || state.Requests[0].Outcome != nil {
		t.Fatal("outcome mutated prior state")
	}
	for _, changed := range []requestTerminalOutcome{base, {base.Producer, requestTerminalAllowed, base.Text}, {base.Producer, base.Kind, "changed"}} {
		next, result := reduceRequestOutcome(finished, changed)
		want := requestOutcomeRefused
		if changed == base {
			want = requestOutcomeReplay
		}
		if result != want || !reflect.DeepEqual(next, finished) {
			t.Fatalf("terminal replay: %s %+v", result, next)
		}
	}
	// A later creation replay is idempotent even after the terminal outcome.
	next, result = reduceRequestCreation(finished, creation)
	if result != requestOutcomeReplay || !reflect.DeepEqual(next, finished) {
		t.Fatal("creation replay lost terminal state")
	}
	newCreation := creation
	newCreation.Producer.ID = "next"
	next, result = reduceRequestCreation(finished, newCreation)
	if result != requestOutcomeRecorded {
		t.Fatal(result)
	}
	for i := range next.Requests {
		if next.Requests[i].Outcome != nil {
			next.Requests[i].Outcome.Text = "mutated"
		}
	}
	if finished.Requests[0].Outcome.Text != base.Text {
		t.Fatal("new state aliases old outcome")
	}
}

func TestRequestOutcomeUnknownProducerAndInvalidReloadRefuse(t *testing.T) {
	creation := requestOutcomeFixture()
	for name, change := range map[string]func(*requestCreation){
		"scope":              func(c *requestCreation) { c.Producer.Scope = "" },
		"id":                 func(c *requestCreation) { c.Producer.ID = "" },
		"kind":               func(c *requestCreation) { c.Producer.Kind = "unknown" },
		"thread":             func(c *requestCreation) { c.Producer.Origin.Thread = 0 },
		"turn":               func(c *requestCreation) { c.Producer.Origin.Turn = 0 },
		"provenance":         func(c *requestCreation) { c.Producer.Provenance = WakeProvenanceUnknown },
		"invalid provenance": func(c *requestCreation) { c.Producer.Provenance = WakeProvenance(99) },
	} {
		t.Run(name, func(t *testing.T) {
			invalid := creation
			change(&invalid)
			empty := requestOutcomeHistory{Scope: "scope"}
			next, result := reduceRequestCreation(empty, invalid)
			if result != requestOutcomeRefused || !reflect.DeepEqual(next, empty) {
				t.Fatal("unknown producer admitted")
			}
			bad := requestOutcomeHistory{Scope: "scope", Requests: []requestOutcomeRecord{{Creation: invalid}}}
			next, result = reduceRequestCreation(bad, creation)
			if result != requestOutcomeRefused || !reflect.DeepEqual(next, bad) {
				t.Fatal("invalid reload accepted")
			}
			if item, err := bad.outcomeWake("request", WakeItemID{Position: 1}, 9); err == nil || item != (WakeItem{}) {
				t.Fatal("invalid history projected")
			}
		})
	}
	state, _ := reduceRequestCreation(requestOutcomeHistory{Scope: "scope"}, creation)
	conflicting := creation
	conflicting.Producer.ID = "other"
	conflicting.Producer.Provenance = WakeClean
	if next, result := reduceRequestCreation(state, conflicting); result != requestOutcomeRefused || !reflect.DeepEqual(next, state) {
		t.Fatal("same producer relabelled clean")
	}
	duplicate := state.clone()
	duplicate.Requests = append(duplicate.Requests, duplicate.Requests[0])
	if duplicate.valid() {
		t.Fatal("duplicate history accepted")
	}
	corrupt := state.clone()
	corrupt.Requests[0].Outcome = &requestTerminalOutcome{conflicting.Producer, requestTerminalAllowed, "bad"}
	if corrupt.valid() {
		t.Fatal("mismatched outcome in history accepted")
	}
	if _, err := state.outcomeWake("request", WakeItemID{Position: 1}, 9); err == nil {
		t.Fatal("pending outcome projected")
	}
	finished, _ := reduceRequestOutcome(state, requestTerminalOutcome{creation.Producer, requestTerminalDenied, "no"})
	if _, err := finished.outcomeWake("request", WakeItemID{}, 9); err == nil {
		t.Fatal("unknown event projected")
	}
	if _, err := finished.outcomeWake("request", WakeItemID{Position: 1}, 0); err == nil {
		t.Fatal("unknown destination projected")
	}
}

func TestRequestOutcomeCorruptReloadBlocksOtherwiseValidOutcomeAndWake(t *testing.T) {
	creation := requestOutcomeFixture()
	good := creation
	good.Producer.ID = "valid"
	good.Producer.Origin.Turn++
	for _, corrupt := range []func(*requestOutcomeHistory){
		func(s *requestOutcomeHistory) { s.Requests[0].Creation.Producer.Provenance = WakeProvenanceUnknown },
		func(s *requestOutcomeHistory) { s.Requests[0].Outcome.Producer.Origin.Turn++ },
		func(s *requestOutcomeHistory) { s.Requests = append(s.Requests, s.Requests[0]) },
	} {
		bad := requestOutcomeHistory{Scope: "scope", Requests: []requestOutcomeRecord{
			{creation, &requestTerminalOutcome{creation.Producer, requestTerminalDenied, "old"}},
			{Creation: good},
		}}
		corrupt(&bad)
		raw, err := json.Marshal(bad)
		if err != nil {
			t.Fatal(err)
		}
		var reopened requestOutcomeHistory
		if err := json.Unmarshal(raw, &reopened); err != nil {
			t.Fatal(err)
		}
		outcome := requestTerminalOutcome{good.Producer, requestTerminalAllowed, "new"}
		next, result := reduceRequestOutcome(reopened, outcome)
		if result != requestOutcomeRefused || !reflect.DeepEqual(next, reopened) {
			t.Fatal("invalid reloaded history accepted an otherwise valid outcome")
		}
		// A fully matching completed record must still not hide corruption in
		// another record; outcome presence alone cannot explain this refusal.
		reopened.Requests[1].Outcome = &outcome
		if item, err := reopened.outcomeWake(good.Producer.ID, WakeItemID{Position: 1}, 9); err == nil || item != (WakeItem{}) {
			t.Fatal("invalid reloaded history projected an otherwise valid wake")
		}
	}
}
