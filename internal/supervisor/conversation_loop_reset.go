package supervisor

import (
	"errors"
	"maps"
	"slices"

	"github.com/yousan/hataori/internal/control"
)

type conversationLoopResetAction string

const (
	conversationLoopResetInput  conversationLoopResetAction = "input"
	conversationLoopResetAnswer conversationLoopResetAction = "answer"
)

type conversationLoopResetSource string

const (
	conversationLoopResetPerson  conversationLoopResetSource = "person"
	conversationLoopResetWake    conversationLoopResetSource = "wake"
	conversationLoopResetStartup conversationLoopResetSource = "startup"
)

// These are authoritative event-time facts, not current home lookups. Home=0
// is unknown: it cannot match a conversation or the supervisor's own thread.
// A confirmed person addressing Worker directly needs no home discovery.
type conversationLoopResetWorker struct {
	Worker control.ThreadID
	Scope  string
	Home   control.ThreadID
}

// Position identifies one input/answer in one instance's ordered event stream.
// Kind describes Thread, not a worker's home. Source must be confirmed by the
// caller; absent provenance is never interpreted as a person's action.
// Workers is the caller's complete event-time set of candidate workers.
type conversationLoopResetFact struct {
	Position uint64
	Scope    string
	Thread   control.ThreadID
	Kind     control.ThreadKind
	Action   conversationLoopResetAction
	Source   conversationLoopResetSource
	Workers  []conversationLoopResetWorker
}

// The parent owns serialization and durable retention of this normalized state,
// including every fact (even synthetic ones) for identity checks after reload.
// Resets contains only person-reset positions, not terminal resets or cycles.
type conversationLoopResetState struct {
	Scope  string
	Facts  []conversationLoopResetFact
	Resets map[control.ThreadID]uint64
}

var errConversationLoopReset = errors.New("conversation loop reset: unverified or conflicting facts")

// reduceConversationLoopReset applies verified person-reset facts. LoopGuard
// projects durable events through it using event-time home resolution. New facts
// must advance in event order; exact replays are no-ops. Any invalid state,
// scope mismatch or identity conflict refuses without changing caller state.
func reduceConversationLoopReset(state conversationLoopResetState, fact conversationLoopResetFact) (conversationLoopResetState, error) {
	if !state.valid() {
		return state, errConversationLoopReset
	}
	fact, ok := normalizeConversationLoopResetFact(state.Scope, fact)
	if !ok {
		return state, errConversationLoopReset
	}
	for _, prior := range state.Facts {
		if prior.Position == fact.Position {
			if sameConversationLoopResetFact(prior, fact) {
				return state, nil
			}
			return state, errConversationLoopReset
		}
	}
	if len(state.Facts) > 0 && fact.Position <= state.Facts[len(state.Facts)-1].Position {
		return state, errConversationLoopReset
	}
	next := conversationLoopResetState{
		Scope: state.Scope, Facts: slices.Clone(state.Facts), Resets: maps.Clone(state.Resets),
	}
	if next.Resets == nil {
		next.Resets = make(map[control.ThreadID]uint64)
	}
	next.Facts = append(next.Facts, fact)
	applyConversationLoopReset(next.Resets, fact)
	return next, nil
}

func applyConversationLoopReset(resets map[control.ThreadID]uint64, fact conversationLoopResetFact) {
	if fact.Source != conversationLoopResetPerson {
		return
	}
	for _, w := range fact.Workers {
		direct := fact.Kind == control.KindOrdinary && fact.Thread == w.Worker
		home := (fact.Kind == control.KindConversation || fact.Kind == control.KindSupervisor) &&
			w.Home > 0 && fact.Thread == w.Home
		if direct || home {
			resets[w.Worker] = max(resets[w.Worker], fact.Position)
		}
	}
}

func normalizeConversationLoopResetFact(scope string, fact conversationLoopResetFact) (conversationLoopResetFact, bool) {
	if scope == "" || fact.Scope != scope || fact.Position == 0 || fact.Thread <= 0 ||
		(fact.Kind != control.KindOrdinary && fact.Kind != control.KindConversation && fact.Kind != control.KindSupervisor) ||
		(fact.Action != conversationLoopResetInput && fact.Action != conversationLoopResetAnswer) ||
		(fact.Source != conversationLoopResetPerson && fact.Source != conversationLoopResetWake && fact.Source != conversationLoopResetStartup) {
		return fact, false
	}
	fact.Workers = slices.Clone(fact.Workers)
	slices.SortFunc(fact.Workers, func(a, b conversationLoopResetWorker) int {
		if a.Worker < b.Worker {
			return -1
		}
		if a.Worker > b.Worker {
			return 1
		}
		return 0
	})
	for i, w := range fact.Workers {
		if w.Worker <= 0 || w.Scope != scope || w.Home < 0 ||
			(i > 0 && fact.Workers[i-1].Worker == w.Worker) {
			return fact, false
		}
	}
	return fact, true
}

func sameConversationLoopResetFact(a, b conversationLoopResetFact) bool {
	return a.Position == b.Position && a.Scope == b.Scope && a.Thread == b.Thread && a.Kind == b.Kind &&
		a.Action == b.Action && a.Source == b.Source && slices.Equal(a.Workers, b.Workers)
}

// Rebuild the projection to reject inconsistent reloaded state. A caller must
// preserve the complete normalized history; this is not a persistent schema.
func (state conversationLoopResetState) valid() bool {
	if state.Scope == "" {
		return false
	}
	resets := make(map[control.ThreadID]uint64)
	var position uint64
	for _, fact := range state.Facts {
		normalized, ok := normalizeConversationLoopResetFact(state.Scope, fact)
		if !ok || fact.Position <= position || !sameConversationLoopResetFact(fact, normalized) {
			return false
		}
		applyConversationLoopReset(resets, fact)
		position = fact.Position
	}
	return maps.Equal(resets, state.Resets)
}
