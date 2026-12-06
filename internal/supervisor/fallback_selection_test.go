package supervisor

import (
	"testing"
	"time"
)

// fakeClock is the supplied clock of these tests.
type fakeClock struct{ now time.Time }

func (c *fakeClock) advance(d time.Duration) time.Time {
	c.now = c.now.Add(d)
	return c.now
}

func newFallbackClock() *fakeClock {
	return &fakeClock{now: time.Date(2026, 12, 3, 0, 25, 0, 0, time.UTC)}
}

var (
	fallbackTestMain     = fallbackAgent{Agent: "agent-a", Model: "model-a", Effort: "high"}
	fallbackTestFallback = fallbackAgent{Agent: "agent-b", Model: "model-b", Effort: "medium"}
)

func fallbackTestConfig() fallbackConfig {
	fb := fallbackTestFallback
	return fallbackConfig{Main: fallbackTestMain, Fallback: &fb, Confined: fallbackYes, Available: fallbackYes}
}

func fallbackTestState() fallbackSelectionState {
	return fallbackSelectionState{Thread: 7, Directory: "supervisor-dir", Generation: 1, Role: fallbackRoleMain}
}

func limitAt(gen uint64, role fallbackRole, at time.Time) fallbackObservation {
	return fallbackObservation{Kind: fallbackObservedLimit, Generation: gen, Role: role, At: at}
}

func windowAt(w mainWindowState, at time.Time) fallbackObservation {
	return fallbackObservation{Kind: fallbackObservedMainWindow, Window: w, At: at}
}

type fallbackStep struct {
	name   string
	obs    fallbackObservation
	want   fallbackReduction
	role   fallbackRole
	gen    uint64
	notice fallbackNotice
}

// runFallbackSteps reduces the steps in order, checking each decision and
// that every decision's wake keeps the thread's identity.
func runFallbackSteps(t *testing.T, state fallbackSelectionState, cfg fallbackConfig, now func() time.Time, steps []fallbackStep) fallbackSelectionState {
	t.Helper()
	for _, s := range steps {
		next, d, r := reduceFallbackSelection(state, cfg, s.obs, now())
		if r != s.want || d.Role != s.role || d.Generation != s.gen || d.Notice != s.notice {
			t.Fatalf("%s: got %s %+v, want %s role %s gen %d notice %q", s.name, r, d, s.want, s.role, s.gen, s.notice)
		}
		if next.Role != d.Role || next.Generation != d.Generation {
			t.Fatalf("%s: state %+v disagrees with decision %+v", s.name, next, d)
		}
		if (r == fallbackStale || r == fallbackInvalid) && next != state {
			t.Fatalf("%s: %s changed the state %+v to %+v", s.name, r, state, next)
		}
		state = next
	}
	return state
}

func planOrFail(t *testing.T, state fallbackSelectionState, cfg fallbackConfig, d fallbackDecision) fallbackWake {
	t.Helper()
	w, err := planFallbackWake(state, cfg, d, false)
	if err != nil {
		t.Fatalf("plan %+v: %v", d, err)
	}
	if w.Thread != 7 || w.Directory != "supervisor-dir" {
		t.Fatalf("plan changed the thread's identity: %+v", w)
	}
	return w
}

func TestFallbackSelectionLimitAndReopen(t *testing.T) {
	clock := newFallbackClock()
	cfg := fallbackTestConfig()
	state := fallbackTestState()
	limited := clock.now

	state = runFallbackSteps(t, state, cfg, func() time.Time { return clock.now }, []fallbackStep{
		{"main limit", limitAt(1, fallbackRoleMain, limited), fallbackSwitched, fallbackRoleFallback, 2, fallbackNoticeToFallback},
	})
	w := planOrFail(t, state, cfg, state.decision(fallbackNoticeNone))
	if w.Role != fallbackRoleFallback || w.Agent != fallbackTestFallback || w.Generation != 2 {
		t.Fatalf("next wake after the limit: %+v", w)
	}

	clock.advance(16 * time.Hour)
	state = runFallbackSteps(t, state, cfg, func() time.Time { return clock.now }, []fallbackStep{
		{"same limit again", limitAt(1, fallbackRoleMain, limited), fallbackStale, fallbackRoleFallback, 2, fallbackNoticeNone},
		{"window unknown", windowAt(mainWindowUnknown, clock.now), fallbackUnchanged, fallbackRoleFallback, 2, fallbackNoticeNone},
		{"window still exhausted", windowAt(mainWindowExhausted, clock.now), fallbackUnchanged, fallbackRoleFallback, 2, fallbackNoticeNone},
		{"reopened, reported before the limit", windowAt(mainWindowReopened, limited.Add(-time.Minute)), fallbackUnchanged, fallbackRoleFallback, 2, fallbackNoticeNone},
		{"reopened, reported at the limit", windowAt(mainWindowReopened, limited), fallbackUnchanged, fallbackRoleFallback, 2, fallbackNoticeNone},
		{"reopened", windowAt(mainWindowReopened, clock.advance(time.Minute)), fallbackSwitched, fallbackRoleMain, 3, fallbackNoticeToMain},
		{"reopened again", windowAt(mainWindowReopened, clock.advance(time.Minute)), fallbackUnchanged, fallbackRoleMain, 3, fallbackNoticeNone},
	})
	w = planOrFail(t, state, cfg, state.decision(fallbackNoticeNone))
	if w.Role != fallbackRoleMain || w.Agent != fallbackTestMain || w.Generation != 3 {
		t.Fatalf("following wake after the reopen: %+v", w)
	}

	// A second limit of the new generation switches again, with its notice.
	runFallbackSteps(t, state, cfg, func() time.Time { return clock.now }, []fallbackStep{
		{"stale fallback limit", limitAt(2, fallbackRoleFallback, clock.now), fallbackStale, fallbackRoleMain, 3, fallbackNoticeNone},
		{"main limit again", limitAt(3, fallbackRoleMain, clock.now), fallbackSwitched, fallbackRoleFallback, 4, fallbackNoticeToFallback},
	})
}

func TestFallbackSelectionWithoutFallback(t *testing.T) {
	clock := newFallbackClock()
	cfg := fallbackConfig{Main: fallbackTestMain}
	state := runFallbackSteps(t, fallbackTestState(), cfg, func() time.Time { return clock.now }, []fallbackStep{
		{"main limit", limitAt(1, fallbackRoleMain, clock.now), fallbackUnchanged, fallbackRoleMain, 1, fallbackNoticeNone},
		{"main limit again", limitAt(1, fallbackRoleMain, clock.advance(time.Minute)), fallbackUnchanged, fallbackRoleMain, 1, fallbackNoticeNone},
		{"reopened", windowAt(mainWindowReopened, clock.advance(time.Hour)), fallbackUnchanged, fallbackRoleMain, 1, fallbackNoticeNone},
	})
	// Only the time the main was known used up is kept; the selection is
	// as before.
	if want := fallbackTestState(); state.Role != want.Role || state.Generation != want.Generation || state.Refused {
		t.Fatalf("selection changed without a fallback: %+v", state)
	}
	if w := planOrFail(t, state, cfg, state.decision(fallbackNoticeNone)); w.Agent != fallbackTestMain {
		t.Fatalf("wake without a fallback: %+v", w)
	}
}

func TestFallbackSelectionFallbackLimited(t *testing.T) {
	clock := newFallbackClock()
	cfg := fallbackTestConfig()
	state := runFallbackSteps(t, fallbackTestState(), cfg, func() time.Time { return clock.now }, []fallbackStep{
		{"main limit", limitAt(1, fallbackRoleMain, clock.now), fallbackSwitched, fallbackRoleFallback, 2, fallbackNoticeToFallback},
		{"fallback limit", limitAt(2, fallbackRoleFallback, clock.advance(time.Hour)), fallbackUnchanged, fallbackRoleFallback, 2, fallbackNoticeNone},
		{"fallback limit again", limitAt(2, fallbackRoleFallback, clock.advance(time.Hour)), fallbackUnchanged, fallbackRoleFallback, 2, fallbackNoticeNone},
		{"exhausted, newer", windowAt(mainWindowExhausted, clock.advance(time.Hour)), fallbackUnchanged, fallbackRoleFallback, 2, fallbackNoticeNone},
		{"reopened, older than the exhausted report", windowAt(mainWindowReopened, clock.now.Add(-time.Minute)), fallbackUnchanged, fallbackRoleFallback, 2, fallbackNoticeNone},
		{"exhausted, older", windowAt(mainWindowExhausted, clock.now.Add(-2*time.Hour)), fallbackUnchanged, fallbackRoleFallback, 2, fallbackNoticeNone},
		{"reopened, still older than the newest exhausted report", windowAt(mainWindowReopened, clock.now.Add(-time.Minute)), fallbackUnchanged, fallbackRoleFallback, 2, fallbackNoticeNone},
		{"main limit reported as the fallback's", limitAt(2, fallbackRoleMain, clock.now), fallbackInvalid, fallbackRoleFallback, 2, fallbackNoticeNone},
		{"window unknown", windowAt(mainWindowUnknown, clock.advance(time.Hour)), fallbackUnchanged, fallbackRoleFallback, 2, fallbackNoticeNone},
		{"reopened", windowAt(mainWindowReopened, clock.advance(time.Hour)), fallbackSwitched, fallbackRoleMain, 3, fallbackNoticeToMain},
	})
	if state.Role != fallbackRoleMain {
		t.Fatalf("state: %+v", state)
	}
}

func TestFallbackSelectionRefusedSwitch(t *testing.T) {
	same := fallbackTestMain
	same.Model = "model-c"
	for _, tc := range []struct {
		name string
		edit func(*fallbackConfig)
	}{
		{"confinement unknown", func(c *fallbackConfig) { c.Confined = fallbackUnknown }},
		{"confinement unsupported", func(c *fallbackConfig) { c.Confined = fallbackNo }},
		{"availability unknown", func(c *fallbackConfig) { c.Available = fallbackUnknown }},
		{"unavailable", func(c *fallbackConfig) { c.Available = fallbackNo }},
		{"same agent as the main", func(c *fallbackConfig) { c.Fallback = &same }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock := newFallbackClock()
			cfg := fallbackTestConfig()
			tc.edit(&cfg)
			now := func() time.Time { return clock.now }
			refused := clock.now
			state := runFallbackSteps(t, fallbackTestState(), cfg, now, []fallbackStep{
				{"main limit", limitAt(1, fallbackRoleMain, clock.now), fallbackSwitchRefused, fallbackRoleMain, 1, fallbackNoticeRefused},
				{"main limit again", limitAt(1, fallbackRoleMain, clock.advance(time.Minute)), fallbackSwitchRefused, fallbackRoleMain, 1, fallbackNoticeNone},
				{"window unknown", windowAt(mainWindowUnknown, clock.advance(time.Hour)), fallbackUnchanged, fallbackRoleMain, 1, fallbackNoticeNone},
				{"main limit after unknown window", limitAt(1, fallbackRoleMain, clock.now), fallbackSwitchRefused, fallbackRoleMain, 1, fallbackNoticeNone},
			})
			if w := planOrFail(t, state, cfg, state.decision(fallbackNoticeNone)); w.Agent != fallbackTestMain {
				t.Fatalf("wake after a refused switch: %+v", w)
			}
			// Once the main reopened, the next refusal is noticed again,
			// but a replay of the refused failure is not.
			runFallbackSteps(t, state, cfg, now, []fallbackStep{
				{"reopened at the refusal", windowAt(mainWindowReopened, refused), fallbackUnchanged, fallbackRoleMain, 1, fallbackNoticeNone},
				{"reopened before the latest limit", windowAt(mainWindowReopened, refused.Add(30*time.Minute)), fallbackUnchanged, fallbackRoleMain, 1, fallbackNoticeNone},
				{"exhausted after the refusal", windowAt(mainWindowExhausted, clock.advance(time.Hour)), fallbackUnchanged, fallbackRoleMain, 1, fallbackNoticeNone},
				{"reopened, older than the exhausted report", windowAt(mainWindowReopened, clock.now.Add(-time.Minute)), fallbackUnchanged, fallbackRoleMain, 1, fallbackNoticeNone},
				{"reopened", windowAt(mainWindowReopened, clock.advance(time.Hour)), fallbackRearmed, fallbackRoleMain, 1, fallbackNoticeNone},
				{"reopened again", windowAt(mainWindowReopened, clock.advance(time.Minute)), fallbackUnchanged, fallbackRoleMain, 1, fallbackNoticeNone},
				{"replayed refused limit", limitAt(1, fallbackRoleMain, refused), fallbackUnchanged, fallbackRoleMain, 1, fallbackNoticeNone},
				{"main limit", limitAt(1, fallbackRoleMain, clock.advance(time.Hour)), fallbackSwitchRefused, fallbackRoleMain, 1, fallbackNoticeRefused},
				{"main limit again", limitAt(1, fallbackRoleMain, clock.advance(time.Minute)), fallbackSwitchRefused, fallbackRoleMain, 1, fallbackNoticeNone},
			})
		})
	}
}

// A main turn launched before a re-arm may still be running when the main
// reopens and the fallback becomes eligible. Its limit failure after the
// reopen switches to the fallback; a replay of the refused failure does not.
func TestFallbackSelectionLimitOfTurnRunningAcrossRearm(t *testing.T) {
	clock := newFallbackClock()
	cfg := fallbackTestConfig()
	cfg.Available = fallbackNo
	now := func() time.Time { return clock.now }
	refused := clock.now
	state := runFallbackSteps(t, fallbackTestState(), cfg, now, []fallbackStep{
		{"main limit, fallback unavailable", limitAt(1, fallbackRoleMain, refused), fallbackSwitchRefused, fallbackRoleMain, 1, fallbackNoticeRefused},
		{"reopened", windowAt(mainWindowReopened, clock.advance(time.Hour)), fallbackRearmed, fallbackRoleMain, 1, fallbackNoticeNone},
	})
	cfg.Available = fallbackYes
	runFallbackSteps(t, state, cfg, now, []fallbackStep{
		{"replayed refused limit", limitAt(1, fallbackRoleMain, refused), fallbackUnchanged, fallbackRoleMain, 1, fallbackNoticeNone},
		{"limit of the turn still running", limitAt(1, fallbackRoleMain, clock.advance(time.Minute)), fallbackSwitched, fallbackRoleFallback, 2, fallbackNoticeToFallback},
	})
}

func TestFallbackSelectionExhaustedBeforeDelayedLimit(t *testing.T) {
	clock := newFallbackClock()
	cfg := fallbackTestConfig()
	t1 := clock.now
	t2 := clock.advance(time.Hour)
	t3 := clock.advance(time.Hour)
	clock.advance(time.Minute)
	runFallbackSteps(t, fallbackTestState(), cfg, func() time.Time { return clock.now }, []fallbackStep{
		{"exhausted while on the main", windowAt(mainWindowExhausted, t3), fallbackUnchanged, fallbackRoleMain, 1, fallbackNoticeNone},
		{"delayed main limit", limitAt(1, fallbackRoleMain, t1), fallbackSwitched, fallbackRoleFallback, 2, fallbackNoticeToFallback},
		{"reopened, older than the exhausted report", windowAt(mainWindowReopened, t2), fallbackUnchanged, fallbackRoleFallback, 2, fallbackNoticeNone},
		{"reopened", windowAt(mainWindowReopened, clock.now), fallbackSwitched, fallbackRoleMain, 3, fallbackNoticeToMain},
		{"reopened, replayed", windowAt(mainWindowReopened, t2), fallbackUnchanged, fallbackRoleMain, 3, fallbackNoticeNone},
	})
}

func TestFallbackSelectionReopenedBeforeDelayedLimit(t *testing.T) {
	clock := newFallbackClock()
	cfg := fallbackTestConfig()
	t1 := clock.now
	t2 := clock.advance(time.Hour)
	clock.advance(time.Minute)
	runFallbackSteps(t, fallbackTestState(), cfg, func() time.Time { return clock.now }, []fallbackStep{
		{"reopened while on the main", windowAt(mainWindowReopened, t2), fallbackUnchanged, fallbackRoleMain, 1, fallbackNoticeNone},
		{"older reopen, delayed", windowAt(mainWindowReopened, t1), fallbackUnchanged, fallbackRoleMain, 1, fallbackNoticeNone},
		{"delayed main limit, between the reopens", limitAt(1, fallbackRoleMain, t1.Add(30*time.Minute)), fallbackUnchanged, fallbackRoleMain, 1, fallbackNoticeNone},
		{"delayed main limit, older than the reopen", limitAt(1, fallbackRoleMain, t1), fallbackUnchanged, fallbackRoleMain, 1, fallbackNoticeNone},
		{"main limit after the reopen", limitAt(1, fallbackRoleMain, clock.now), fallbackSwitched, fallbackRoleFallback, 2, fallbackNoticeToFallback},
		{"reopened, replayed", windowAt(mainWindowReopened, t2), fallbackUnchanged, fallbackRoleFallback, 2, fallbackNoticeNone},
	})
	// Without an eligible fallback, the delayed failure is not refused either.
	cfg.Available = fallbackNo
	runFallbackSteps(t, fallbackTestState(), cfg, func() time.Time { return clock.now }, []fallbackStep{
		{"reopened while on the main", windowAt(mainWindowReopened, t2), fallbackUnchanged, fallbackRoleMain, 1, fallbackNoticeNone},
		{"delayed main limit, older than the reopen", limitAt(1, fallbackRoleMain, t1), fallbackUnchanged, fallbackRoleMain, 1, fallbackNoticeNone},
		{"main limit after the reopen", limitAt(1, fallbackRoleMain, clock.now), fallbackSwitchRefused, fallbackRoleMain, 1, fallbackNoticeRefused},
	})
}

func TestFallbackSelectionStaleApplication(t *testing.T) {
	clock := newFallbackClock()
	cfg := fallbackTestConfig()
	state := fallbackTestState()
	before := state.decision(fallbackNoticeNone)
	state, after, _ := reduceFallbackSelection(state, cfg, limitAt(1, fallbackRoleMain, clock.now), clock.now)

	if _, err := planFallbackWake(state, cfg, before, false); err == nil {
		t.Fatal("a decision of an older generation was applied")
	}
	forged := after
	forged.Role = fallbackRoleMain
	if _, err := planFallbackWake(state, cfg, forged, false); err == nil {
		t.Fatal("a decision with another role was applied")
	}
	// A running turn is never replaced; the next wake takes the selection.
	if _, err := planFallbackWake(state, cfg, after, true); err == nil {
		t.Fatal("a wake was planned while a turn runs")
	}
	if w := planOrFail(t, state, cfg, after); w.Agent != fallbackTestFallback {
		t.Fatalf("wake: %+v", w)
	}
	// The fallback became unavailable between the decision and the wake.
	unavailable := cfg
	unavailable.Available = fallbackNo
	if _, err := planFallbackWake(state, unavailable, after, false); err == nil {
		t.Fatal("a wake was planned on an unavailable fallback")
	}
	removed := cfg
	removed.Fallback = nil
	if _, err := planFallbackWake(state, removed, after, false); err == nil {
		t.Fatal("a wake was planned on a removed fallback")
	}
	// Back on the main, a main decision of generation 1 has the same role
	// as the current one and is still stale.
	state, current, _ := reduceFallbackSelection(state, cfg, windowAt(mainWindowReopened, clock.advance(time.Hour)), clock.now)
	if current.Role != before.Role || current.Generation == before.Generation {
		t.Fatalf("setup: %+v %+v", current, before)
	}
	if _, err := planFallbackWake(state, cfg, before, false); err == nil {
		t.Fatal("a main decision of an older generation was applied")
	}
	planOrFail(t, state, cfg, current)
}

func TestFallbackSelectionInvalidInput(t *testing.T) {
	clock := newFallbackClock()
	cfg := fallbackTestConfig()
	state := fallbackTestState()
	limited := state
	limited.Role = fallbackRoleFallback
	limited.MainUsedUpAt = clock.now
	for _, tc := range []struct {
		name  string
		state fallbackSelectionState
		cfg   fallbackConfig
		obs   fallbackObservation
	}{
		{"observed after now", state, cfg, limitAt(1, fallbackRoleMain, clock.now.Add(time.Second))},
		{"reopen observed after now", limited, cfg, windowAt(mainWindowReopened, clock.now.Add(time.Second))},
		{"no time", state, cfg, limitAt(1, fallbackRoleMain, time.Time{})},
		{"no role", state, cfg, limitAt(1, "", clock.now)},
		{"unknown kind", state, cfg, fallbackObservation{Kind: "other", At: clock.now}},
		{"unknown window", limited, cfg, windowAt("open-ish", clock.now)},
		{"no thread", fallbackSelectionState{Directory: "d", Generation: 1, Role: fallbackRoleMain}, cfg, limitAt(1, fallbackRoleMain, clock.now)},
		{"no directory", fallbackSelectionState{Thread: 7, Generation: 1, Role: fallbackRoleMain}, cfg, limitAt(1, fallbackRoleMain, clock.now)},
		{"fallback without limit time", fallbackSelectionState{Thread: 7, Directory: "d", Generation: 1, Role: fallbackRoleFallback}, cfg, limitAt(1, fallbackRoleFallback, clock.now)},
		{"no main agent", state, fallbackConfig{}, limitAt(1, fallbackRoleMain, clock.now)},
	} {
		next, d, r := reduceFallbackSelection(tc.state, tc.cfg, tc.obs, clock.now)
		if r != fallbackInvalid || next != tc.state || d.Notice != fallbackNoticeNone {
			t.Errorf("%s: got %s %+v %+v", tc.name, r, d, next)
		}
	}
}
