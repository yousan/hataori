package supervisor

import (
	"cmp"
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
	// A completed turn end the caller found eligible under LoopGuard's
	// rules: a worker turn the supervisor started, its end, and the wake of
	// the worker's home that covers it. Several turn ends covered by one
	// wake are one cycle, as in LoopGuard.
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
// the worker turn (Session, Turn), the worker's effective home at event
// time, as LoopGuard resolves it: a conversation thread, or 0 for the scope's
// supervisor thread, and the wake that covers the turn end (Wake): the last
// position the wake's key covers, which with Home is how LoopGuard tells
// wakes apart. A worker reset names only Worker; a scope reset names
// neither.
type loopProgressFact struct {
	Position uint64
	Kind     loopProgressFactKind
	Scope    string
	Worker   control.ThreadID
	Home     control.ThreadID
	Session  int64
	Turn     int64
	Wake     uint64
	Before   loopProgressObservation
	After    loopProgressObservation
}

type loopProgressKey struct {
	Worker control.ThreadID
	Home   control.ThreadID
}

// The caller owns serialization and durable retention of this state. Facts
// is the complete applied history, so that a reload can be checked and every
// used position stays used; the caller must keep all of it. Counts
// holds the cycles counted since the last reset or progress, per worker and
// home, and leaves out zeros.
type loopProgressState struct {
	Scope  string
	Facts  []loopProgressFact
	Counts map[loopProgressKey]int
}

var errLoopProgress = errors.New("loop progress: unverified or conflicting facts")

// reduceLoopProgress applies one fact. Facts advance in event order, and an
// exact replay of an applied fact is a no-op. A cycle fact for a turn already
// applied is kept, so that its position stays used, but counts once. Invalid
// state, another scope or a conflicting fact refuses without changing the
// caller's state.
func reduceLoopProgress(state loopProgressState, fact loopProgressFact) (loopProgressState, error) {
	r, ok := rebuildLoopProgress(state.Scope, state.Facts)
	if !ok || !maps.Equal(r.counts, state.Counts) {
		return state, errLoopProgress
	}
	switch r.step(state.Facts, fact) {
	case loopProgressReplayed:
		return state, nil
	case loopProgressRefused:
		return state, errLoopProgress
	}
	return loopProgressState{Scope: state.Scope, Facts: append(slices.Clone(state.Facts), fact), Counts: r.counts}, nil
}

// replayLoopProgress rebuilds the state from retained facts in their order,
// as after a restart: the same as reducing them one by one.
func replayLoopProgress(scope string, facts []loopProgressFact) (loopProgressState, error) {
	r := newLoopProgressReplay(scope)
	var applied []loopProgressFact
	for _, fact := range facts {
		switch r.step(applied, fact) {
		case loopProgressRefused:
			return loopProgressState{Scope: scope}, errLoopProgress
		case loopProgressApplied:
			applied = append(applied, fact)
		}
	}
	if scope == "" {
		return loopProgressState{}, errLoopProgress
	}
	return loopProgressState{Scope: scope, Facts: applied, Counts: r.counts}, nil
}

type loopProgressTurn struct {
	Worker        control.ThreadID
	Session, Turn int64
}

// One covering wake of a worker's home: one cycle, however many of the
// worker's turn ends it covers.
type loopProgressWake struct {
	Worker control.ThreadID
	Home   control.ThreadID
	Wake   uint64
}

// loopProgressReplay is the projection of an applied history, built in one
// pass.
type loopProgressReplay struct {
	scope  string
	counts map[loopProgressKey]int
	cycles map[loopProgressTurn]loopProgressFact // the first cycle fact of each turn
	// The wakes seen since their worker's last reset, and whether one of
	// their turns made progress. A wake seen already adds no cycle.
	wakes    map[loopProgressWake]bool
	position uint64 // the last applied fact's
}

func newLoopProgressReplay(scope string) *loopProgressReplay {
	return &loopProgressReplay{
		scope: scope, counts: map[loopProgressKey]int{},
		cycles: map[loopProgressTurn]loopProgressFact{}, wakes: map[loopProgressWake]bool{},
	}
}

// rebuildLoopProgress projects a reloaded history, refusing one that the
// reducer could not have built.
func rebuildLoopProgress(scope string, facts []loopProgressFact) (*loopProgressReplay, bool) {
	if scope == "" {
		return nil, false
	}
	r := newLoopProgressReplay(scope)
	for _, fact := range facts {
		if !r.add(fact) {
			return nil, false
		}
	}
	return r, true
}

type loopProgressOutcome int

const (
	loopProgressApplied loopProgressOutcome = iota
	loopProgressReplayed
	loopProgressRefused
)

// step takes the next fact after the applied ones, which r projects. A used
// position is checked first: only the same fact may come at it again.
func (r *loopProgressReplay) step(applied []loopProgressFact, fact loopProgressFact) loopProgressOutcome {
	if fact.Position <= r.position {
		i, found := slices.BinarySearchFunc(applied, fact.Position, func(f loopProgressFact, p uint64) int {
			return cmp.Compare(f.Position, p)
		})
		if found && applied[i] == fact {
			return loopProgressReplayed
		}
		return loopProgressRefused
	}
	if !r.add(fact) {
		return loopProgressRefused
	}
	return loopProgressApplied
}

// add applies fact after the facts added before. It changes r only when the
// fact is valid and comes after them.
func (r *loopProgressReplay) add(fact loopProgressFact) bool {
	if !validLoopProgressFact(r.scope, fact) || fact.Position <= r.position {
		return false
	}
	if fact.Kind == loopProgressCycle {
		turn := loopProgressTurn{fact.Worker, fact.Session, fact.Turn}
		if first, seen := r.cycles[turn]; seen {
			if !sameLoopProgressCycle(first, fact) {
				return false
			}
			r.position = fact.Position
			return true // the same cycle seen again: it counted already
		}
		r.cycles[turn] = fact
	}
	r.apply(fact)
	r.position = fact.Position
	return true
}

// apply changes the counts by one valid fact. A cycle with progress resets
// its worker and home, and so does any later turn end of a wake one of
// whose turns made progress. Otherwise a wake adds one cycle, at its first
// turn end since the worker's last reset.
func (r *loopProgressReplay) apply(fact loopProgressFact) {
	switch fact.Kind {
	case loopProgressScopeReset:
		clear(r.counts)
		clear(r.wakes)
	case loopProgressWorkerReset:
		maps.DeleteFunc(r.counts, func(k loopProgressKey, _ int) bool { return k.Worker == fact.Worker })
		maps.DeleteFunc(r.wakes, func(k loopProgressWake, _ bool) bool { return k.Worker == fact.Worker })
	case loopProgressCycle:
		key := loopProgressKey{fact.Worker, fact.Home}
		wake := loopProgressWake{fact.Worker, fact.Home, fact.Wake}
		progressed, seen := r.wakes[wake]
		switch {
		case loopProgressMade(fact) || progressed:
			delete(r.counts, key)
			r.wakes[wake] = true
		case !seen:
			r.counts[key]++
			r.wakes[wake] = false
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
		return fact.Worker > 0 && fact.Home >= 0 && fact.Session > 0 && fact.Turn > 0 && fact.Wake > 0 &&
			validLoopProgressObservation(fact.Before) && validLoopProgressObservation(fact.After)
	case loopProgressWorkerReset:
		return fact.Worker > 0 && fact.Home == 0 && fact.Session == 0 && fact.Turn == 0 && fact.Wake == 0 &&
			fact.Before == zero && fact.After == zero
	case loopProgressScopeReset:
		return fact.Worker == 0 && fact.Home == 0 && fact.Session == 0 && fact.Turn == 0 && fact.Wake == 0 &&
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
