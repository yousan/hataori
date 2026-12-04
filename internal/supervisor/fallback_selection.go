package supervisor

import (
	"errors"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// This file is the selection half of #1462: which agent a scope's supervisor
// runs its next wake on when the main agent's usage window is used up. It is
// a pure reducer over normalized facts that a caller supplies; nothing here
// reads the config, decodes a usage line or a turn's reason, starts, stops or
// replaces a session, or posts. It is not wired to the waker yet.

// fallbackRole says which configured agent runs a wake.
type fallbackRole string

const (
	fallbackRoleMain     fallbackRole = "main"
	fallbackRoleFallback fallbackRole = "fallback"
)

// fallbackAgent is a configured agent of the supervisor, normalized by the
// caller from the scope's config: the adapter, its model and its effort.
type fallbackAgent struct {
	Agent  string
	Model  string
	Effort string
}

// fallbackFact is a fact the caller has or has not established. Only
// fallbackYes counts as established; an unknown fact is never taken as yes.
type fallbackFact string

const (
	fallbackUnknown fallbackFact = ""
	fallbackYes     fallbackFact = "yes"
	fallbackNo      fallbackFact = "no"
)

// fallbackConfig is the selection's view of the scope's supervisor config.
// Fallback is nil when none is configured: selection then stays as before,
// on the main agent. Confined says whether the fallback's adapter supports a
// confined session; Available whether it can be started now.
type fallbackConfig struct {
	Main      fallbackAgent
	Fallback  *fallbackAgent
	Confined  fallbackFact
	Available fallbackFact
}

// mainWindowState is what the caller established about the main agent's
// usage window. Only mainWindowReopened is evidence that it reopened.
type mainWindowState string

const (
	mainWindowUnknown   mainWindowState = ""
	mainWindowExhausted mainWindowState = "exhausted"
	mainWindowReopened  mainWindowState = "reopened"
)

type fallbackObservationKind string

const (
	// A supervisor turn failed with the reason limit.
	fallbackObservedLimit fallbackObservationKind = "limit"
	// The main agent's usage window, as last reported.
	fallbackObservedMainWindow fallbackObservationKind = "main_window"
)

// fallbackObservation is one normalized fact. For a limit, Generation is the
// selection generation the failed turn was launched under and Role the agent
// it ran on; a limit failure is authoritative evidence that that agent's
// window is used up. For the main window, Window is the established state
// and At when it was reported.
type fallbackObservation struct {
	Kind       fallbackObservationKind
	Generation uint64
	Role       fallbackRole
	Window     mainWindowState
	At         time.Time
}

// fallbackSelectionState is what the caller retains for one supervisor
// thread and serializes reductions over. Thread and Directory are its
// identity, which no selection changes. Role is the agent for the next wake;
// MainLimitedAt, set while Role is the fallback, is the latest time the main
// agent was known used up: its limit failure, or a later exhausted report.
// Generation increases with every switch and every re-arm, so a decision or
// an observation made under an older one is stale. RefusedAt, set while Role
// is the main, is when a refused switch was noticed (or a later exhausted
// report), so that further limit failures do not notice it again until the
// main reopens after it. A reopened report is evidence only when it is newer
// than these.
type fallbackSelectionState struct {
	Thread        control.ThreadID
	Directory     string
	Generation    uint64
	Role          fallbackRole
	MainLimitedAt time.Time
	RefusedAt     time.Time
}

// fallbackNotice is the one transition notice a decision asks the thread to
// post; fallbackNoticeNone asks for nothing.
type fallbackNotice string

const (
	fallbackNoticeNone       fallbackNotice = ""
	fallbackNoticeToFallback fallbackNotice = "to_fallback"
	fallbackNoticeToMain     fallbackNotice = "to_main"
	fallbackNoticeRefused    fallbackNotice = "refused"
)

type fallbackReduction string

const (
	// The input was not valid; the state is unchanged.
	fallbackInvalid fallbackReduction = "invalid"
	// The observation belongs to an older generation; the state is unchanged.
	fallbackStale fallbackReduction = "stale"
	// The observation changes no selection.
	fallbackUnchanged fallbackReduction = "unchanged"
	// A switch was decided for the next wake.
	fallbackSwitched fallbackReduction = "switched"
	// A switch to the fallback was wanted but refused; the main stays.
	fallbackSwitchRefused fallbackReduction = "switch_refused"
	// The main reopened after a refused switch: the next refusal is noticed
	// again, and the failures before it are of an older generation.
	fallbackRearmed fallbackReduction = "rearmed"
)

// fallbackDecision is the selection after a reduction: the generation and
// role for the next wake, and at most one notice.
type fallbackDecision struct {
	Generation uint64
	Role       fallbackRole
	Notice     fallbackNotice
}

// reduceFallbackSelection applies one observation at now. A main limit
// failure of the current generation selects an eligible fallback for the next
// wake; an explicitly reopened main window, reported after that failure,
// selects the main again. Nothing else switches.
func reduceFallbackSelection(state fallbackSelectionState, cfg fallbackConfig, obs fallbackObservation, now time.Time) (fallbackSelectionState, fallbackDecision, fallbackReduction) {
	if !state.valid() || !cfg.valid() || !obs.valid(now) {
		return state, state.decision(fallbackNoticeNone), fallbackInvalid
	}
	switch obs.Kind {
	case fallbackObservedLimit:
		if obs.Generation != state.Generation {
			return state, state.decision(fallbackNoticeNone), fallbackStale
		}
		if obs.Role != state.Role {
			return state, state.decision(fallbackNoticeNone), fallbackInvalid
		}
		if obs.Role == fallbackRoleFallback {
			// The fallback is used up too. Only evidence that the main
			// reopened selects it again; a failure proves nothing about it.
			return state, state.decision(fallbackNoticeNone), fallbackUnchanged
		}
		if cfg.Fallback == nil {
			return state, state.decision(fallbackNoticeNone), fallbackUnchanged
		}
		if !cfg.eligible() {
			if !state.RefusedAt.IsZero() {
				return state, state.decision(fallbackNoticeNone), fallbackSwitchRefused
			}
			next := state
			next.RefusedAt = obs.At
			return next, next.decision(fallbackNoticeRefused), fallbackSwitchRefused
		}
		next := state
		next.Generation++
		next.Role = fallbackRoleFallback
		next.MainLimitedAt = obs.At
		next.RefusedAt = time.Time{}
		return next, next.decision(fallbackNoticeToFallback), fallbackSwitched
	case fallbackObservedMainWindow:
		if obs.Window == mainWindowExhausted {
			// Newer evidence that the main is used up supersedes any
			// earlier report that it reopened.
			next := state
			switch {
			case state.Role == fallbackRoleFallback && obs.At.After(state.MainLimitedAt):
				next.MainLimitedAt = obs.At
			case state.Role == fallbackRoleMain && !state.RefusedAt.IsZero() && obs.At.After(state.RefusedAt):
				next.RefusedAt = obs.At
			}
			return next, next.decision(fallbackNoticeNone), fallbackUnchanged
		}
		if obs.Window != mainWindowReopened {
			return state, state.decision(fallbackNoticeNone), fallbackUnchanged
		}
		if state.Role == fallbackRoleMain {
			// A main that reopened after a refused switch may notice the
			// next refusal again; it was never switched away from. The
			// generation moves, so a replay of the refused failure is stale.
			if state.RefusedAt.IsZero() || !obs.At.After(state.RefusedAt) {
				return state, state.decision(fallbackNoticeNone), fallbackUnchanged
			}
			next := state
			next.Generation++
			next.RefusedAt = time.Time{}
			return next, next.decision(fallbackNoticeNone), fallbackRearmed
		}
		if !obs.At.After(state.MainLimitedAt) {
			return state, state.decision(fallbackNoticeNone), fallbackUnchanged
		}
		next := state
		next.Generation++
		next.Role = fallbackRoleMain
		next.MainLimitedAt = time.Time{}
		return next, next.decision(fallbackNoticeToMain), fallbackSwitched
	}
	return state, state.decision(fallbackNoticeNone), fallbackInvalid
}

// fallbackWake is the intent for the next wake: which agent it runs on, in
// the same thread and directory. It is a value only; launching it, and
// beginning the agent's conversation, is the caller's.
type fallbackWake struct {
	Generation uint64
	Thread     control.ThreadID
	Directory  string
	Role       fallbackRole
	Agent      fallbackAgent
}

// planFallbackWake applies a decision to the next wake. A decision of another
// generation is stale and refused. While a turn runs nothing is planned: a
// running turn is never replaced, and the next wake takes the selection.
func planFallbackWake(state fallbackSelectionState, cfg fallbackConfig, d fallbackDecision, turnRunning bool) (fallbackWake, error) {
	switch {
	case !state.valid() || !cfg.valid():
		return fallbackWake{}, errors.New("fallback selection: invalid state or config")
	case d.Generation != state.Generation || d.Role != state.Role:
		return fallbackWake{}, errors.New("fallback selection: stale decision")
	case turnRunning:
		return fallbackWake{}, errors.New("fallback selection: a turn is running")
	}
	w := fallbackWake{Generation: state.Generation, Thread: state.Thread, Directory: state.Directory, Role: state.Role}
	if state.Role == fallbackRoleMain {
		w.Agent = cfg.Main
		return w, nil
	}
	if cfg.Fallback == nil || !cfg.eligible() {
		return fallbackWake{}, errors.New("fallback selection: the fallback is not eligible")
	}
	w.Agent = *cfg.Fallback
	return w, nil
}

func (s fallbackSelectionState) decision(n fallbackNotice) fallbackDecision {
	return fallbackDecision{Generation: s.Generation, Role: s.Role, Notice: n}
}

func (s fallbackSelectionState) valid() bool {
	if s.Thread <= 0 || s.Directory == "" {
		return false
	}
	switch s.Role {
	case fallbackRoleMain:
		return s.MainLimitedAt.IsZero()
	case fallbackRoleFallback:
		return !s.MainLimitedAt.IsZero() && s.RefusedAt.IsZero()
	}
	return false
}

func (c fallbackConfig) valid() bool {
	return c.Main.Agent != "" && (c.Fallback == nil || c.Fallback.Agent != "")
}

// eligible says whether the configured fallback may run the supervisor: it
// is another agent, whose usage window is its own, and its confinement and
// availability are established.
func (c fallbackConfig) eligible() bool {
	return c.Fallback != nil && c.Fallback.Agent != c.Main.Agent &&
		c.Confined == fallbackYes && c.Available == fallbackYes
}

func (o fallbackObservation) valid(now time.Time) bool {
	if o.At.IsZero() || o.At.After(now) {
		return false
	}
	switch o.Kind {
	case fallbackObservedLimit:
		return o.Role == fallbackRoleMain || o.Role == fallbackRoleFallback
	case fallbackObservedMainWindow:
		return o.Window == mainWindowUnknown || o.Window == mainWindowExhausted || o.Window == mainWindowReopened
	}
	return false
}
