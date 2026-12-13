package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// SwitchChoices returns the sorted, distinct registered alternatives to the
// current agent of an ordinary worker thread, as its owner. A successful empty
// slice means there are no eligible alternatives. Missing configuration and
// unreadable thread/session data are errors.
//
// This read-only snapshot also works during a running turn. It neither reserves
// a destination nor establishes that a switch can execute now: SwitchAgent must
// recheck authorization, destinations and idle/pending state when it executes.
func (c *Core) SwitchChoices(ctx context.Context, caller control.Caller, id control.ThreadID) ([]string, error) {
	return c.As(caller).(*api).switchChoices(ctx, id)
}

func (a *api) switchChoices(ctx context.Context, id control.ThreadID) ([]string, error) {
	const name = "SwitchChoices"
	scope, err := a.actThreadGrant(ctx, control.OpStart, name, id)
	if err != nil {
		return nil, err
	}
	if a.caller.Principal == "" || string(a.caller.Principal) != a.c.People.Owner() {
		return nil, a.refused(name, scope, "only the owner may query agent-switch choices")
	}
	if err := a.left(name, scope); err != nil {
		return nil, err
	}
	sc := a.c.Scopes[scope]
	if !sc.Enabled {
		return nil, fmt.Errorf("core: switch choices for thread %d: %w", id, ErrDisabled)
	}
	propose, err := a.outsideProposal(ctx)
	if err != nil {
		return nil, err
	}
	if propose {
		return nil, a.refused(name, scope, "the caller's starts are proposals")
	}
	refuse := func(reason string) ([]string, error) {
		return nil, fmt.Errorf("core: switch choices for thread %d: %s: %w", id, reason, session.ErrRefused)
	}
	var (
		kind                          control.ThreadKind
		confined, foreign, noSettings bool
		machine, workspace            sql.NullString
		current                       string
		state                         control.State
	)
	err = a.c.Store.DB.QueryRowContext(ctx, `SELECT t.kind, t.confined, t.foreign_workspace,
		t.no_project_settings, t.machine, t.workspace, s.agent, s.state
		FROM threads t JOIN sessions s ON s.id = (SELECT max(v.id) FROM sessions v WHERE v.thread_id = t.id)
		WHERE t.id = ?`, int64(id)).Scan(&kind, &confined, &foreign, &noSettings, &machine, &workspace, &current, &state)
	if err != nil {
		return nil, fmt.Errorf("core: switch choices for thread %d: %w", id, readFailed(err))
	}
	if kind != control.KindOrdinary || confined || foreign {
		return refuse("the thread is not an ordinary owned worker")
	}
	if state == control.Closed || state == control.Removed {
		return nil, fmt.Errorf("core: switch choices for thread %d: %w", id, ErrClosed)
	}
	if !workspace.Valid || workspace.String == "" {
		return refuse("the thread has no workspace yet")
	}
	if !machine.Valid || machine.String == "" {
		return refuse("the thread has no machine yet")
	}
	if current == "" || !a.c.knownAgent(current) {
		return nil, fmt.Errorf("core: switch choices for thread %d: current agent %q: %w", id, current, control.ErrUnknownAgent)
	}
	on := machine.String
	offerings := a.c.LocalAgents
	if a.c.Placement == nil {
		if on != store.LocalMachine {
			return refuse("its machine is not configured")
		}
	} else {
		m, ok := a.c.Placement.Machines[on]
		if !ok {
			return refuse("its machine is not configured")
		}
		offerings = m.Agents
	}
	if sc.Machines != nil && !slices.Contains(sc.Machines, on) {
		return refuse("the scope does not permit its machine")
	}

	// Reuse Start's caller/approver destination readers without publishing a
	// subscription refusal or changing its notification deduplication state.
	// Only the probe and authorization configuration are shared with this view.
	read := &api{caller: a.caller, approver: a.approver, c: &Core{
		People: a.c.People, Scopes: a.c.Scopes, Placement: a.c.Placement, Log: a.c.Log,
	}}
	if p := a.c.Subscriptions; p != nil {
		read.c.Subscriptions = &Subscriptions{Probe: p.Probe}
	}
	names := make([]string, 0)
	if a.c.Agents == nil {
		names = append(names, a.c.Agent)
	} else {
		for agent := range a.c.Agents {
			names = append(names, agent)
		}
	}
	slices.Sort(names)
	choices := make([]string, 0, len(names))
	for _, agent := range names {
		if agent == "" || agent == current || offerings != nil && !slices.Contains(offerings, agent) {
			continue
		}
		if noSettings && (a.c.CanOmitProjectSettings == nil || !a.c.CanOmitProjectSettings(agent)) {
			continue
		}
		allowed, err := read.subscriptionDestinations(ctx, name, scope, agent, on)
		if err == nil {
			allowed, err = read.approvedDestinations(ctx, scope, agent, on, allowed)
		}
		if errors.Is(err, ErrForbidden) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if allowed == nil || allowed[on] {
			choices = append(choices, agent)
		}
	}
	return choices, nil
}
