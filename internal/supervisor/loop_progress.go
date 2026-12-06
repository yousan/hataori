package supervisor

import (
	"errors"
	"maps"
	"slices"

	"github.com/yousan/hataori/internal/control"
)

// This file reduces caller-supplied facts into the loop guard's counts when
// a cycle's worker made progress (#1712): a cycle whose worker turn ended on
// a different known workspace HEAD than the one it started on resets that
// worker's count for that home, the same way a person's message does. It is
// intentionally unwired: it runs no Git command, reads no event or
// workspace, and does not change LoopGuard, admission or notices.

type loopProgressFactKind string

const (
	// A completed cycle the caller found eligible under LoopGuard's rules:
	// a worker turn the supervisor started, its end, and the wake of the
	// worker's home that covers it.
	loopProgressCycle loopProgressFactKind = "cycle"
	// A person's action in the worker's own thread: it resets the worker's
	// counts in every home.
	loopProgressWorkerReset loopProgressFactKind = "worker_reset"
	// A person's action in a supervisor thread of the scope: it resets every
	// count of the scope.
	loopProgressScopeReset loopProgressFactKind = "scope_reset"
)

type loopProgressHeadState string

const (
	loopProgressHeadKnown   loopProgressHeadState = "known"
	loopProgressHeadUnknown loopProgressHeadState = "unknown" // not observed, or unsupported
	loopProgressHeadMissing loopProgressHeadState = "missing" // no repository, or no commit yet
	loopProgressHeadFailed  loopProgressHeadState = "failed"  // the read failed or was interrupted
)

// One read of a worker's workspace HEAD, at the start or the end of one
// turn. The identity says what it was read for; Head is meaningful only when
// State is known. An observation whose identity is not the cycle's is not
// compared.
type loopProgressObservation struct {
	Scope     string
	Worker    control.ThreadID
	Session   int64
	Turn      int64
	Workspace string // the workspace's identity; a replaced workspace has another
	State     loopProgressHeadState
	Head      string
}

// Position orders facts in one instance's event stream. A cycle fact names
// the worker turn (Session, Turn) and the worker's effective home at event
// time, as LoopGuard resolves it: a conversation thread, or 0 for the scope's
// supervisor thread. A worker reset names only Worker; a scope reset names
// neither.
type loopProgressFact struct {
	Position uint64
	Kind     loopProgressFactKind
	Scope    string
	Worker   control.ThreadID
	Home     control.ThreadID
	Session  int64
	Turn     int64
	Before   loopProgressObservation
	After    loopProgressObservation
}

type loopProgressKey struct {
	Worker control.ThreadID
	Home   control.ThreadID
}

// The caller owns serialization and durable retention of this state. Facts
// is the complete applied history, so that a reload can be checked; Counts
// holds the cycles counted since the last reset or progress, per worker and
// home, and leaves out zeros.
type loopProgressState struct {
	Scope  string
	Facts  []loopProgressFact
	Counts map[loopProgressKey]int
}

var errLoopProgress = errors.New("loop progress: unverified or conflicting facts")

// reduceLoopProgress applies one fact. Facts advance in event order; an exact
// replay of an applied fact, and a cycle fact for a turn already counted, are
// no-ops. Invalid state, another scope or a conflicting fact refuses without
// changing the caller's state.
func reduceLoopProgress(state loopProgressState, fact loopProgressFact) (loopProgressState, error) {
	if !state.valid() || !validLoopProgressFact(state.Scope, fact) {
		return state, errLoopProgress
	}
	// A used position is checked first, so that a turn seen again cannot
	// hide that another fact holds its position.
	for _, prior := range state.Facts {
		if prior.Position == fact.Position {
			if prior == fact {
				return state, nil
			}
			return state, errLoopProgress
		}
	}
	for _, prior := range state.Facts {
		if fact.Kind == loopProgressCycle && prior.Kind == loopProgressCycle && sameLoopProgressTurn(prior, fact) {
			if sameLoopProgressCycle(prior, fact) {
				return state, nil // the same cycle seen again, at another position
			}
			return state, errLoopProgress
		}
	}
	if len(state.Facts) > 0 && fact.Position <= state.Facts[len(state.Facts)-1].Position {
		return state, errLoopProgress
	}
	next := loopProgressState{Scope: state.Scope, Facts: slices.Clone(state.Facts), Counts: maps.Clone(state.Counts)}
	if next.Counts == nil {
		next.Counts = make(map[loopProgressKey]int)
	}
	next.Facts = append(next.Facts, fact)
	applyLoopProgress(next.Counts, fact)
	return next, nil
}

// replayLoopProgress rebuilds the state from retained facts in their order,
// as after a restart.
func replayLoopProgress(scope string, facts []loopProgressFact) (loopProgressState, error) {
	state := loopProgressState{Scope: scope}
	for _, fact := range facts {
		next, err := reduceLoopProgress(state, fact)
		if err != nil {
			return loopProgressState{Scope: scope}, err
		}
		state = next
	}
	return state, nil
}

func applyLoopProgress(counts map[loopProgressKey]int, fact loopProgressFact) {
	switch fact.Kind {
	case loopProgressScopeReset:
		clear(counts)
	case loopProgressWorkerReset:
		maps.DeleteFunc(counts, func(k loopProgressKey, _ int) bool { return k.Worker == fact.Worker })
	case loopProgressCycle:
		key := loopProgressKey{fact.Worker, fact.Home}
		if loopProgressMade(fact) {
			delete(counts, key)
		} else {
			counts[key]++
		}
	}
}

// loopProgressMade reports a known, different HEAD before and after the
// cycle's own turn in one workspace. Anything else is no progress.
func loopProgressMade(fact loopProgressFact) bool {
	b, a := fact.Before, fact.After
	for _, o := range []loopProgressObservation{b, a} {
		if o.Scope != fact.Scope || o.Worker != fact.Worker || o.Session != fact.Session || o.Turn != fact.Turn ||
			o.State != loopProgressHeadKnown || o.Head == "" || o.Workspace == "" {
			return false
		}
	}
	return b.Workspace == a.Workspace && b.Head != a.Head
}

func validLoopProgressFact(scope string, fact loopProgressFact) bool {
	if scope == "" || fact.Scope != scope || fact.Position == 0 {
		return false
	}
	var zero loopProgressObservation
	switch fact.Kind {
	case loopProgressCycle:
		return fact.Worker > 0 && fact.Home >= 0 && fact.Session > 0 && fact.Turn > 0 &&
			validLoopProgressObservation(fact.Before) && validLoopProgressObservation(fact.After)
	case loopProgressWorkerReset:
		return fact.Worker > 0 && fact.Home == 0 && fact.Session == 0 && fact.Turn == 0 &&
			fact.Before == zero && fact.After == zero
	case loopProgressScopeReset:
		return fact.Worker == 0 && fact.Home == 0 && fact.Session == 0 && fact.Turn == 0 &&
			fact.Before == zero && fact.After == zero
	}
	return false
}

// An observation's state must be one of the four; an absent one (the zero
// value) is not an observation. Its identity is checked only when compared.
func validLoopProgressObservation(o loopProgressObservation) bool {
	switch o.State {
	case loopProgressHeadKnown, loopProgressHeadUnknown, loopProgressHeadMissing, loopProgressHeadFailed:
		return true
	}
	return false
}

func sameLoopProgressTurn(a, b loopProgressFact) bool {
	return a.Scope == b.Scope && a.Worker == b.Worker && a.Session == b.Session && a.Turn == b.Turn
}

func sameLoopProgressCycle(a, b loopProgressFact) bool {
	a.Position, b.Position = 0, 0
	return a == b
}

// count returns the cycles counted for worker in home.
func (state loopProgressState) count(worker, home control.ThreadID) int {
	return state.Counts[loopProgressKey{worker, home}]
}

// stopped reports whether worker no longer wakes home's supervisor: its count
// reached cycles. Cycles 0 or less is the guard turned off.
func (state loopProgressState) stopped(worker, home control.ThreadID, cycles int) bool {
	return cycles > 0 && state.count(worker, home) >= cycles
}

// valid rebuilds the projection to reject inconsistent reloaded state. The
// caller must keep the complete history; this is not a persistent schema.
func (state loopProgressState) valid() bool {
	if state.Scope == "" {
		return false
	}
	counts := make(map[loopProgressKey]int)
	var position uint64
	for i, fact := range state.Facts {
		if !validLoopProgressFact(state.Scope, fact) || fact.Position <= position {
			return false
		}
		for _, prior := range state.Facts[:i] {
			if fact.Kind == loopProgressCycle && prior.Kind == loopProgressCycle && sameLoopProgressTurn(prior, fact) {
				return false
			}
		}
		applyLoopProgress(counts, fact)
		position = fact.Position
	}
	return maps.Equal(counts, state.Counts)
}
