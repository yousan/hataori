package supervisor

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// These are normalized policy facts, not captures or agent/service parsers.
func loopResetFact(position uint64, thread control.ThreadID, kind control.ThreadKind) conversationLoopResetFact {
	return conversationLoopResetFact{
		Position: position, Scope: "scope", Thread: thread, Kind: kind,
		Action: conversationLoopResetInput, Source: conversationLoopResetPerson,
		Workers: []conversationLoopResetWorker{
			{Worker: 1, Scope: "scope", Home: 101},
			{Worker: 2, Scope: "scope", Home: 102},
			{Worker: 3, Scope: "scope", Home: 100},
			{Worker: 4, Scope: "scope"}, // unknown home
		},
	}
}

func mustLoopReset(t *testing.T, state conversationLoopResetState, fact conversationLoopResetFact) conversationLoopResetState {
	t.Helper()
	next, err := reduceConversationLoopReset(state, fact)
	if err != nil {
		t.Fatal(err)
	}
	return next
}

func wantLoopResets(t *testing.T, state conversationLoopResetState, want map[control.ThreadID]uint64) {
	t.Helper()
	if !maps.Equal(state.Resets, want) {
		t.Fatalf("resets = %v, want %v", state.Resets, want)
	}
}

func reloadLoopResets(t *testing.T, state conversationLoopResetState) conversationLoopResetState {
	t.Helper()
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	var reloaded conversationLoopResetState
	if err := json.Unmarshal(raw, &reloaded); err != nil {
		t.Fatal(err)
	}
	return reloaded
}

func TestConversationLoopResetHomesAndTransfer(t *testing.T) {
	state := conversationLoopResetState{Scope: "scope"}
	a := loopResetFact(10, 101, control.KindConversation)
	state = mustLoopReset(t, state, a)
	wantLoopResets(t, state, map[control.ThreadID]uint64{1: 10})

	b := loopResetFact(20, 102, control.KindConversation)
	b.Action = conversationLoopResetAnswer
	state = mustLoopReset(t, state, b)
	wantLoopResets(t, state, map[control.ThreadID]uint64{1: 10, 2: 20})

	own := loopResetFact(30, 100, control.KindSupervisor)
	state = mustLoopReset(t, state, own)
	wantLoopResets(t, state, map[control.ThreadID]uint64{1: 10, 2: 20, 3: 30})

	// The transfer is an explicit fact at this position. It cannot rewrite
	// earlier applicability or make the old home reset worker 1 again.
	afterTransfer := loopResetFact(40, 101, control.KindConversation)
	afterTransfer.Workers[0].Home = 102
	state = mustLoopReset(t, reloadLoopResets(t, state), afterTransfer)
	wantLoopResets(t, state, map[control.ThreadID]uint64{1: 10, 2: 20, 3: 30})
	afterTransfer.Position, afterTransfer.Thread = 50, 102
	state = mustLoopReset(t, state, afterTransfer)
	wantLoopResets(t, state, map[control.ThreadID]uint64{1: 50, 2: 50, 3: 30})

	// An unrelated own thread never resets these workers, including one
	// whose home is unknown. An old exact replay never lowers a reset.
	state = mustLoopReset(t, state, loopResetFact(60, 200, control.KindSupervisor))
	state = mustLoopReset(t, state, a)
	wantLoopResets(t, state, map[control.ThreadID]uint64{1: 50, 2: 50, 3: 30})
}

func TestConversationLoopResetDirectPersonAndSynthetic(t *testing.T) {
	for _, action := range []conversationLoopResetAction{conversationLoopResetInput, conversationLoopResetAnswer} {
		for _, source := range []conversationLoopResetSource{conversationLoopResetPerson, conversationLoopResetWake, conversationLoopResetStartup} {
			t.Run(string(action)+"/"+string(source), func(t *testing.T) {
				for _, target := range []struct {
					thread control.ThreadID
					kind   control.ThreadKind
					worker control.ThreadID
				}{{1, control.KindOrdinary, 1}, {4, control.KindOrdinary, 4}, {101, control.KindConversation, 1}, {100, control.KindSupervisor, 3}} {
					fact := loopResetFact(10, target.thread, target.kind)
					fact.Action, fact.Source = action, source
					state := mustLoopReset(t, conversationLoopResetState{Scope: "scope"}, fact)
					want := map[control.ThreadID]uint64{}
					if source == conversationLoopResetPerson {
						want[target.worker] = 10
					}
					wantLoopResets(t, state, want)
				}
			})
		}
	}
}

func TestConversationLoopResetRejectsUnverifiedFacts(t *testing.T) {
	cases := map[string]func(*conversationLoopResetFact){
		"event scope":          func(f *conversationLoopResetFact) { f.Scope = "other" },
		"unknown scope":        func(f *conversationLoopResetFact) { f.Scope = "" },
		"worker scope":         func(f *conversationLoopResetFact) { f.Workers[0].Scope = "other" },
		"unknown worker scope": func(f *conversationLoopResetFact) { f.Workers[0].Scope = "" },
		"unknown position":     func(f *conversationLoopResetFact) { f.Position = 0 },
		"unknown thread":       func(f *conversationLoopResetFact) { f.Thread = 0 },
		"unknown kind":         func(f *conversationLoopResetFact) { f.Kind = "" },
		"lookup kind":          func(f *conversationLoopResetFact) { f.Kind = control.KindLookup },
		"unknown action":       func(f *conversationLoopResetFact) { f.Action = "" },
		"unknown source":       func(f *conversationLoopResetFact) { f.Source = "" },
		"nonperson source":     func(f *conversationLoopResetFact) { f.Source = "agent" },
		"unknown worker":       func(f *conversationLoopResetFact) { f.Workers[0].Worker = 0 },
		"invalid home":         func(f *conversationLoopResetFact) { f.Workers[0].Home = -1 },
		"duplicate worker":     func(f *conversationLoopResetFact) { f.Workers = append(f.Workers, f.Workers[0]) },
		"conflicting worker":   func(f *conversationLoopResetFact) { w := f.Workers[0]; w.Home = 102; f.Workers = append(f.Workers, w) },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			state := mustLoopReset(t, conversationLoopResetState{Scope: "scope"}, loopResetFact(10, 101, control.KindConversation))
			before := reloadLoopResets(t, state)
			fact := loopResetFact(20, 101, control.KindConversation)
			change(&fact)
			next, err := reduceConversationLoopReset(state, fact)
			if err == nil || !reflect.DeepEqual(next, before) || !reflect.DeepEqual(state, before) {
				t.Fatalf("unverified fact changed state or succeeded: err=%v, state=%+v", err, next)
			}
		})
	}
}

func TestConversationLoopResetIdentityAfterReplayAndReload(t *testing.T) {
	first := loopResetFact(10, 101, control.KindConversation)
	second := loopResetFact(20, 102, control.KindConversation)
	state := mustLoopReset(t, conversationLoopResetState{Scope: "scope"}, first)
	state = mustLoopReset(t, state, second)
	state = reloadLoopResets(t, state)
	for _, fact := range []conversationLoopResetFact{first, second, first, second} {
		slices.Reverse(fact.Workers) // worker order is not event identity
		next := mustLoopReset(t, state, fact)
		if !reflect.DeepEqual(next, state) {
			t.Fatal("duplicate replay changed normalized state")
		}
	}
	// Every attribution field and the event-time candidate set are identity
	// witnesses, even when changing a field would not change today's reset set.
	for name, change := range map[string]func(*conversationLoopResetFact){
		"thread": func(f *conversationLoopResetFact) { f.Thread = 102 },
		"kind":   func(f *conversationLoopResetFact) { f.Kind = control.KindSupervisor },
		"action": func(f *conversationLoopResetFact) { f.Action = conversationLoopResetAnswer },
		"source": func(f *conversationLoopResetFact) { f.Source = conversationLoopResetStartup },
		"home":   func(f *conversationLoopResetFact) { f.Workers[0].Home = 102 },
		"set":    func(f *conversationLoopResetFact) { f.Workers = f.Workers[:1] },
	} {
		t.Run(name, func(t *testing.T) {
			fact := loopResetFact(10, 101, control.KindConversation)
			change(&fact)
			next, err := reduceConversationLoopReset(state, fact)
			if err == nil || !reflect.DeepEqual(next, state) {
				t.Fatal("conflicting identity was accepted after reload")
			}
		})
	}
	// Synthetic identities must survive reload too: they cannot later be
	// reinterpreted as people and introduce a new reset at that position.
	synthetic := loopResetFact(30, 101, control.KindConversation)
	synthetic.Source = conversationLoopResetWake
	state = reloadLoopResets(t, mustLoopReset(t, state, synthetic))
	synthetic.Source = conversationLoopResetPerson
	if _, err := reduceConversationLoopReset(state, synthetic); err == nil {
		t.Fatal("synthetic event identity was widened to person")
	}
	if _, err := reduceConversationLoopReset(state, loopResetFact(15, 101, control.KindConversation)); err == nil {
		t.Fatal("unseen out-of-order event was accepted")
	}
}

func TestConversationLoopResetReloadValidationAndInputOwnership(t *testing.T) {
	fact := loopResetFact(10, 101, control.KindConversation)
	state := mustLoopReset(t, conversationLoopResetState{Scope: "scope"}, fact)
	fact.Workers[0].Home = 102
	if state.Facts[0].Workers[0].Home != 101 {
		t.Fatal("state aliases supplied worker facts")
	}
	for name, change := range map[string]func(*conversationLoopResetState){
		"scope":          func(s *conversationLoopResetState) { s.Scope = "" },
		"position":       func(s *conversationLoopResetState) { s.Resets[1] = 99 },
		"extra reset":    func(s *conversationLoopResetState) { s.Resets[4] = 10 },
		"missing reset":  func(s *conversationLoopResetState) { delete(s.Resets, 1) },
		"duplicate fact": func(s *conversationLoopResetState) { s.Facts = append(s.Facts, s.Facts[0]) },
	} {
		t.Run(name, func(t *testing.T) {
			invalid := reloadLoopResets(t, state)
			change(&invalid)
			if _, err := reduceConversationLoopReset(invalid, loopResetFact(20, 102, control.KindConversation)); err == nil {
				t.Fatal("inconsistent reloaded state was accepted")
			}
		})
	}
	next := mustLoopReset(t, state, loopResetFact(20, 102, control.KindConversation))
	wantLoopResets(t, state, map[control.ThreadID]uint64{1: 10})
	wantLoopResets(t, next, map[control.ThreadID]uint64{1: 10, 2: 20})
}
