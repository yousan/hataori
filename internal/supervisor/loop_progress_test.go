package supervisor

import (
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// These are normalized facts a caller hands the reducer, not captures or
// parsers of agent or Git output.

const progressScope = "scope"

func progressHead(worker control.ThreadID, turn int64, head string) loopProgressObservation {
	return loopProgressObservation{
		Scope: progressScope, Worker: worker, Session: 7, Turn: turn,
		Workspace: "ws-" + string(rune('a'+worker)), State: loopProgressHeadKnown, Head: head,
	}
}

// progressCycle is worker's cycle with home at position, on turn, whose HEAD
// went from before to after. Its own wake covers it, up to position.
func progressCycle(position uint64, worker, home control.ThreadID, turn int64, before, after string) loopProgressFact {
	return progressEnd(position, position, worker, home, turn, before, after)
}

// progressEnd is like progressCycle, for a turn end covered by wake.
func progressEnd(position, wake uint64, worker, home control.ThreadID, turn int64, before, after string) loopProgressFact {
	return loopProgressFact{
		Position: position, Kind: loopProgressCycle, Scope: progressScope,
		Worker: worker, Home: home, Session: 7, Turn: turn, Wake: wake,
		Before: progressHead(worker, turn, before), After: progressHead(worker, turn, after),
	}
}

func mustProgress(t *testing.T, state loopProgressState, facts ...loopProgressFact) loopProgressState {
	t.Helper()
	for _, fact := range facts {
		next, err := reduceLoopProgress(state, fact)
		if err != nil {
			t.Fatalf("fact at %d: %v", fact.Position, err)
		}
		state = next
	}
	return state
}

func wantProgressCounts(t *testing.T, state loopProgressState, want map[loopProgressKey]int) {
	t.Helper()
	if !maps.Equal(state.Counts, want) {
		t.Fatalf("counts = %v, want %v", state.Counts, want)
	}
}

func TestLoopProgressResetsOnlyItsWorkerAndHome(t *testing.T) {
	state := mustProgress(t, loopProgressState{Scope: progressScope},
		progressCycle(10, 1, 100, 1, "a1", "a1"),
		progressCycle(11, 1, 101, 2, "a1", "a1"), // the same worker in another home
		progressCycle(12, 2, 100, 1, "b1", "b1"), // another worker in the same home
		progressCycle(20, 1, 100, 3, "a1", "a1"),
	)
	wantProgressCounts(t, state, map[loopProgressKey]int{{1, 100}: 2, {1, 101}: 1, {2, 100}: 1})

	// Progress before the threshold: a new commit resets only worker 1 in
	// home 100.
	state = mustProgress(t, state, progressCycle(30, 1, 100, 4, "a1", "a2"))
	wantProgressCounts(t, state, map[loopProgressKey]int{{1, 101}: 1, {2, 100}: 1})
	if state.stopped(1, 100, 3) {
		t.Fatal("a worker making progress is stopped")
	}

	// A worker that commits every cycle keeps waking past the threshold.
	state = mustProgress(t, state,
		progressCycle(40, 1, 100, 5, "a2", "a3"),
		progressCycle(41, 1, 100, 6, "a3", "a4"),
		progressCycle(42, 1, 100, 7, "a4", "a5"),
	)
	if n := state.count(1, 100); n != 0 || state.stopped(1, 100, 3) {
		t.Fatalf("count after progress cycles = %d, want 0", n)
	}
}

// Home 0 is the scope's supervisor thread, LoopGuard's home for a worker
// with no conversation home.
func TestLoopProgressSupervisorThreadHome(t *testing.T) {
	state := mustProgress(t, loopProgressState{Scope: progressScope},
		progressCycle(10, 1, 0, 1, "a1", "a1"),
		progressCycle(20, 1, 0, 2, "a1", "a1"),
		progressCycle(21, 1, 100, 3, "a1", "a1"),
		progressCycle(30, 1, 0, 4, "a1", "a1"),
	)
	if !state.stopped(1, 0, 3) {
		t.Fatalf("count = %d, want stopped at 3", state.count(1, 0))
	}
	state = mustProgress(t, state, progressCycle(40, 1, 0, 5, "a1", "a2"))
	wantProgressCounts(t, state, map[loopProgressKey]int{{1, 100}: 1})
}

func TestLoopProgressSameHeadReachesThreshold(t *testing.T) {
	state := mustProgress(t, loopProgressState{Scope: progressScope},
		progressCycle(10, 1, 100, 1, "a1", "a2"), // progress, then a loop
		progressCycle(20, 1, 100, 2, "a2", "a2"),
		progressCycle(30, 1, 100, 3, "a2", "a2"),
	)
	if state.count(1, 100) != 2 || state.stopped(1, 100, 3) {
		t.Fatalf("count = %d, want 2 and not stopped", state.count(1, 100))
	}
	state = mustProgress(t, state, progressCycle(40, 1, 100, 4, "a2", "a2"))
	if state.count(1, 100) != 3 || !state.stopped(1, 100, 3) {
		t.Fatalf("count = %d, want 3 and stopped", state.count(1, 100))
	}
	state = mustProgress(t, state, progressCycle(50, 1, 100, 5, "a2", "a2"))
	if state.count(1, 100) != 4 || !state.stopped(1, 100, 3) {
		t.Fatalf("count = %d, want 4 and stopped", state.count(1, 100))
	}
}

// LoopGuard counts one cycle for each wake that covers turn ends of the
// worker, not one for each turn end (#1825).
func TestLoopProgressOneWakeIsOneCycle(t *testing.T) {
	state := mustProgress(t, loopProgressState{Scope: progressScope},
		progressEnd(10, 30, 1, 100, 1, "a1", "a1"),
		progressEnd(20, 30, 1, 100, 2, "a1", "a1"), // the same wake covers both
		progressEnd(25, 30, 1, 101, 3, "a1", "a1"), // the same position read by another home's wake
	)
	wantProgressCounts(t, state, map[loopProgressKey]int{{1, 100}: 1, {1, 101}: 1})
	if state.stopped(1, 100, 2) {
		t.Fatal("two turn ends under one wake stopped the worker at Cycles=2")
	}
	state = mustProgress(t, state, progressEnd(40, 50, 1, 100, 4, "a1", "a1"))
	if !state.stopped(1, 100, 2) {
		t.Fatalf("count = %d, want stopped at the second wake", state.count(1, 100))
	}
	replayed, err := replayLoopProgress(progressScope, state.Facts)
	if err != nil || !reflect.DeepEqual(replayed, state) {
		t.Fatalf("replayed %+v (%v), live %+v", replayed, err, state)
	}

	// The same turn under another wake conflicts.
	moved := state.Facts[0]
	moved.Position, moved.Wake = 60, 50
	if next, err := reduceLoopProgress(state, moved); err == nil || !reflect.DeepEqual(next, state) {
		t.Fatalf("a turn under two wakes: err %v, state %+v", err, next)
	}
}

// Progress in any turn a wake covers makes that wake's cycle one with
// progress, in whichever order its turn ends come.
func TestLoopProgressWakeWithProgressResets(t *testing.T) {
	for name, ends := range map[string][2][2]string{
		"progress last":  {{"a2", "a2"}, {"a2", "a3"}},
		"progress first": {{"a2", "a3"}, {"a3", "a3"}},
	} {
		t.Run(name, func(t *testing.T) {
			state := mustProgress(t, loopProgressState{Scope: progressScope},
				progressCycle(10, 1, 100, 1, "a1", "a1"),
				progressCycle(15, 1, 100, 2, "a1", "a1"),
				progressEnd(20, 40, 1, 100, 3, ends[0][0], ends[0][1]),
				progressEnd(30, 40, 1, 100, 4, ends[1][0], ends[1][1]),
			)
			if n := state.count(1, 100); n != 0 {
				t.Fatalf("count = %d, want 0 after a wake with progress", n)
			}
			state = mustProgress(t, state, progressCycle(50, 1, 100, 5, "a3", "a3"))
			if n := state.count(1, 100); n != 1 {
				t.Fatalf("count = %d, want 1 for the next wake", n)
			}
		})
	}
}

// A person's reset between two turn ends of one wake lets the later end
// count, as LoopGuard counts only what follows the last reset.
func TestLoopProgressResetWithinWake(t *testing.T) {
	for name, reset := range map[string]loopProgressFact{
		"worker": {Position: 15, Kind: loopProgressWorkerReset, Scope: progressScope, Worker: 1},
		"scope":  {Position: 15, Kind: loopProgressScopeReset, Scope: progressScope},
	} {
		t.Run(name, func(t *testing.T) {
			state := mustProgress(t, loopProgressState{Scope: progressScope},
				progressEnd(10, 30, 1, 100, 1, "a1", "a1"),
				reset,
				progressEnd(20, 30, 1, 100, 2, "a1", "a1"),
			)
			wantProgressCounts(t, state, map[loopProgressKey]int{{1, 100}: 1})
		})
	}
}

func TestLoopProgressUnknownAndMismatchedObservationsCount(t *testing.T) {
	for name, edit := range map[string]func(*loopProgressFact){
		"unknown before":      func(f *loopProgressFact) { f.Before.State, f.Before.Head = loopProgressHeadUnknown, "" },
		"missing after":       func(f *loopProgressFact) { f.After.State, f.After.Head = loopProgressHeadMissing, "" },
		"failed after":        func(f *loopProgressFact) { f.After.State = loopProgressHeadFailed },
		"unknown with a head": func(f *loopProgressFact) { f.After.State = loopProgressHeadUnknown },
		"known without head":  func(f *loopProgressFact) { f.After.Head = "" },
		"before scope":        func(f *loopProgressFact) { f.Before.Scope = "other" },
		"after worker":        func(f *loopProgressFact) { f.After.Worker = 2 },
		"before session":      func(f *loopProgressFact) { f.Before.Session = 8 },
		"after turn":          func(f *loopProgressFact) { f.After.Turn = 9 },
		"replaced workspace":  func(f *loopProgressFact) { f.After.Workspace = "ws-replaced" },
		"no workspace":        func(f *loopProgressFact) { f.Before.Workspace, f.After.Workspace = "", "" },
	} {
		t.Run(name, func(t *testing.T) {
			state := mustProgress(t, loopProgressState{Scope: progressScope},
				progressCycle(10, 1, 100, 1, "a1", "a1"),
				progressCycle(20, 1, 100, 2, "a1", "a1"),
			)
			cycle := progressCycle(30, 1, 100, 3, "a1", "a2")
			edit(&cycle)
			state = mustProgress(t, state, cycle)
			if state.count(1, 100) != 3 || !state.stopped(1, 100, 3) {
				t.Fatalf("count = %d, want 3: no progress is made from %+v", state.count(1, 100), cycle)
			}
		})
	}
}

func TestLoopProgressDuplicateCycleCountsOnce(t *testing.T) {
	cycle := progressCycle(10, 1, 100, 1, "a1", "a1")
	state := mustProgress(t, loopProgressState{Scope: progressScope}, cycle, cycle)
	again := cycle
	again.Position = 20 // the same turn's cycle, seen once more
	state = mustProgress(t, state, again, again)
	if state.count(1, 100) != 1 || len(state.Facts) != 2 {
		t.Fatalf("count = %d with %d facts, want 1 and 2", state.count(1, 100), len(state.Facts))
	}
	state = mustProgress(t, state, progressCycle(30, 2, 100, 1, "b1", "b1"))
	replayed, err := replayLoopProgress(progressScope, []loopProgressFact{cycle, again, cycle, state.Facts[2]})
	if err != nil || !reflect.DeepEqual(replayed, state) {
		t.Fatalf("replayed %+v (%v), live %+v", replayed, err, state)
	}

	// The same turn with other facts, another fact at a used position (also
	// one only a repeated cycle holds), the same turn seen again at another
	// fact's position, or a fact before the last one conflicts and changes
	// nothing.
	conflict := again
	conflict.Position = 40
	conflict.After.Head = "a2"
	samePos := progressCycle(10, 1, 100, 2, "a1", "a1")
	takenPos := cycle
	takenPos.Position = 30
	resetAtRepeat := loopProgressFact{Position: 20, Kind: loopProgressWorkerReset, Scope: progressScope, Worker: 1}
	resetBefore := loopProgressFact{Position: 25, Kind: loopProgressWorkerReset, Scope: progressScope, Worker: 1}
	for _, bad := range []loopProgressFact{conflict, samePos, takenPos, resetAtRepeat, resetBefore} {
		next, err := reduceLoopProgress(state, bad)
		if err == nil || !reflect.DeepEqual(next, state) {
			t.Fatalf("conflicting %+v: err %v, state %+v", bad, err, next)
		}
		if _, err := replayLoopProgress(progressScope, append(slices.Clone(state.Facts), bad)); err == nil {
			t.Fatalf("replay accepted conflicting %+v", bad)
		}
	}
}

func TestLoopProgressPersonResetsAndDisabledGuard(t *testing.T) {
	state := mustProgress(t, loopProgressState{Scope: progressScope},
		progressCycle(10, 1, 100, 1, "a1", "a1"),
		progressCycle(11, 1, 101, 2, "a1", "a1"),
		progressCycle(12, 2, 100, 1, "b1", "b1"),
		loopProgressFact{Position: 20, Kind: loopProgressWorkerReset, Scope: progressScope, Worker: 1},
	)
	wantProgressCounts(t, state, map[loopProgressKey]int{{2, 100}: 1})

	state = mustProgress(t, state,
		progressCycle(30, 1, 100, 3, "a1", "a1"),
		loopProgressFact{Position: 40, Kind: loopProgressScopeReset, Scope: progressScope},
	)
	wantProgressCounts(t, state, map[loopProgressKey]int{})

	state = mustProgress(t, state,
		progressCycle(50, 2, 100, 2, "b1", "b1"),
		progressCycle(51, 2, 100, 3, "b1", "b1"),
		progressCycle(52, 2, 100, 4, "b1", "b1"),
	)
	if !state.stopped(2, 100, 3) {
		t.Fatal("not stopped at the threshold")
	}
	for _, cycles := range []int{0, -1} {
		if state.stopped(2, 100, cycles) {
			t.Fatalf("stopped with the guard off (%d)", cycles)
		}
	}
}

func TestLoopProgressReplayAfterRestart(t *testing.T) {
	facts := []loopProgressFact{
		progressCycle(10, 1, 100, 1, "a1", "a1"),
		progressCycle(11, 2, 101, 1, "b1", "b1"),
		progressCycle(20, 1, 100, 2, "a1", "a2"),
		progressCycle(21, 2, 101, 2, "b1", "b1"),
		loopProgressFact{Position: 30, Kind: loopProgressWorkerReset, Scope: progressScope, Worker: 3},
		progressCycle(40, 1, 100, 3, "a2", "a2"),
	}
	live := mustProgress(t, loopProgressState{Scope: progressScope}, facts...)
	replayed, err := replayLoopProgress(progressScope, live.Facts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(replayed, live) {
		t.Fatalf("replayed %+v, live %+v", replayed, live)
	}
	wantProgressCounts(t, replayed, map[loopProgressKey]int{{1, 100}: 1, {2, 101}: 2})

	// A reloaded state whose counts do not follow from its facts is refused.
	tampered := loopProgressState{Scope: progressScope, Facts: live.Facts, Counts: maps.Clone(live.Counts)}
	tampered.Counts[loopProgressKey{2, 101}] = 0
	if _, err := reduceLoopProgress(tampered, progressCycle(50, 1, 100, 4, "a2", "a2")); err == nil {
		t.Fatal("tampered state accepted")
	}
}

func TestLoopProgressRefusesInvalidFacts(t *testing.T) {
	state := mustProgress(t, loopProgressState{Scope: progressScope}, progressCycle(20, 1, 100, 1, "a1", "a1"))
	for name, bad := range map[string]loopProgressFact{
		"other scope":          func() loopProgressFact { f := progressCycle(30, 1, 100, 2, "a1", "a2"); f.Scope = "other"; return f }(),
		"out of order":         progressCycle(10, 1, 100, 2, "a1", "a2"),
		"no position":          progressCycle(0, 1, 100, 2, "a1", "a2"),
		"negative home":        progressCycle(30, 1, -1, 2, "a1", "a2"),
		"no turn":              progressCycle(30, 1, 100, 0, "a1", "a2"),
		"no wake":              progressEnd(30, 0, 1, 100, 2, "a1", "a2"),
		"reset naming a wake":  {Position: 30, Kind: loopProgressWorkerReset, Scope: progressScope, Worker: 1, Wake: 30},
		"no observation":       {Position: 30, Kind: loopProgressCycle, Scope: progressScope, Worker: 1, Home: 100, Session: 7, Turn: 2},
		"unknown kind":         {Position: 30, Kind: "other", Scope: progressScope, Worker: 1},
		"reset without worker": {Position: 30, Kind: loopProgressWorkerReset, Scope: progressScope},
		"scope reset naming a worker": {
			Position: 30, Kind: loopProgressScopeReset, Scope: progressScope, Worker: 1,
		},
	} {
		next, err := reduceLoopProgress(state, bad)
		if err == nil || !reflect.DeepEqual(next, state) {
			t.Errorf("%s: err %v, state %+v", name, err, next)
		}
	}
	if _, err := reduceLoopProgress(loopProgressState{}, progressCycle(30, 1, 100, 2, "a1", "a2")); err == nil {
		t.Error("state without a scope accepted")
	}
}
