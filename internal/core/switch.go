package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/handoff"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// Switching a worker thread's agent (#2146): the thread keeps its
// workspace, branch and links, and its next session runs on another agent
// in a new native conversation. SwitchAgent is the core step, for a thread
// that is idle or asleep; the chat command and the handoff text build on it.

// ReasonAgentSwitched is the reason of the session_replaced event of a
// thread whose next session runs on another agent (SwitchAgent).
const ReasonAgentSwitched = "agent switched"

// SupersedeRunner is a Runner that can end a session for a newer one of its
// thread without closing the thread.
type SupersedeRunner interface {
	// Supersede ends session sessionID, which must be its thread's newest and
	// not closed: in one transaction it checks the session as Shut does,
	// with each refusal of an idle session that still works wrapping
	// ErrBusy, and runs end in place of session.Close, while nothing the
	// agent reports is read. An error from end refuses it and changes
	// nothing. Then it stops the session's agent, when one runs, and waits
	// for it to end.
	Supersede(ctx context.Context, sessionID int64, end func(*store.Tx) error) error
	// Retire returns once the agent of session sessionID, which is closed,
	// has ended. The new session's launch calls it first, through
	// FirstInput.PreviousSession, so that two agents never run in one
	// workspace, and waits instead of launching while it fails.
	Retire(ctx context.Context, sessionID int64) error
}

// SwitchRequest asks SwitchAgent to start a worker thread's next session
// on another agent.
type SwitchRequest struct {
	queue      bool   // daemon-only pending request; no public operation
	pendingKey string // apply only this accepted pending request

	Thread control.ThreadID
	// Agent is the registered name of the agent the next session runs on.
	Agent string
	// Model and Effort are asked for the new session; empty takes the
	// configured ones for Agent (Core.ModelOf).
	Model, Effort string
	// Key makes the call safe to repeat: a key accepted before switches
	// nothing again and returns the session it started.
	Key string
	// Input is the new session's first input.
	Input control.Input
}

// SwitchAgent starts the next session of a worker thread that is idle or
// asleep on another agent, as caller: its current session ends, a new one
// on r.Agent starts in the same workspace with r.Input as its first input,
// and one session_replaced event of reason ReasonAgentSwitched records it.
// Earlier turns stay with the session that ran them. It returns the new
// session.
//
// It refuses, and changes nothing, an unknown agent, an agent the thread's
// machine does not offer, a caller that Start would refuse for that agent
// on that machine, a thread that is not an ordinary one (a supervisor's,
// a conversation, any confined one, one taken in from a window), and the
// agent the thread runs on now. A thread with a running turn, an open
// request, input not yet reported by a turn, a deferred input on its way
// or a start that waits for a machine is refused with ErrBusy.
func (c *Core) SwitchAgent(ctx context.Context, caller control.Caller, r SwitchRequest) (int64, error) {
	return c.As(caller).(*api).switchAgent(ctx, r)
}

// SwitchAgent is control.API.SwitchAgent: switchAgent with the thread's
// handoff (handoff.Compose) as the new session's first input. The caller is
// checked before the handoff is read.
func (a *api) SwitchAgent(ctx context.Context, r control.SwitchAgentRequest) (int64, error) {
	if _, err := a.actThreadGrant(ctx, control.OpStart, "SwitchAgent", r.ID); err != nil {
		return 0, err
	}
	text, err := handoff.Compose(ctx, a.c.Store.DB, r.ID, a.c.handoffFacts(ctx, r.ID))
	if err != nil {
		return 0, fmt.Errorf("core: switch thread %d: handoff: %w", r.ID, err)
	}
	return a.switchAgent(ctx, SwitchRequest{Thread: r.ID, Agent: r.Agent, Model: r.Model, Effort: r.Effort,
		Key: r.Key, Input: control.Input{Text: text}})
}

// handoffFacts are what the core knows of thread id's work for its
// handoff, for a workspace on this machine: what Core.HandoffFacts tells
// of it, or, when that is nil, its branch. A fact it cannot read is left
// out; the switch does not depend on it.
func (c *Core) handoffFacts(ctx context.Context, id control.ThreadID) handoff.Facts {
	var f handoff.Facts
	if c.HandoffFacts != nil {
		t := FallbackThread{ID: id}
		if err := c.Store.DB.QueryRowContext(ctx, `SELECT scope, coalesce(machine, ''), coalesce(workspace, ''), repo
			FROM threads WHERE id = ?`, int64(id)).Scan(&t.Scope, &t.Machine, &t.Dir, &t.Repo); err != nil ||
			t.Machine != store.LocalMachine || t.Dir == "" {
			return f
		}
		return c.HandoffFacts(ctx, t)
	}
	if c.Workspaces == nil || c.requireLocalWorkspace(ctx, id) != nil {
		return f
	}
	dir, err := c.workspaceDir(ctx, id)
	if err != nil {
		return f
	}
	if st, err := c.Workspaces.State(ctx, dir); err == nil {
		f.Branch = st.Branch
	}
	return f
}

func (a *api) switchAgent(ctx context.Context, r SwitchRequest) (int64, error) {
	const name = "SwitchAgent"
	id := r.Thread
	scope, err := a.actThreadGrant(ctx, control.OpStart, name, id)
	if err != nil {
		return 0, err
	}
	if err := a.left(name, scope); err != nil {
		return 0, err
	}
	refuse := func(reason string) error {
		a.c.Log.Warn("agent switch refused", a.via("thread", int64(id), "scope", scope, "agent", r.Agent,
			"principal", string(a.caller.Principal), "reason", reason)...)
		return fmt.Errorf("core: switch thread %d to agent %q: %s: %w", id, r.Agent, reason, session.ErrRefused)
	}
	if r.Key == "" {
		return 0, refuse("no key")
	}
	in := r.Input
	if len(in.ScopeFiles) != 0 {
		return 0, ErrForbidden
	}
	if len(in.Attachments) != 0 || len(in.Files) != 0 || len(in.Outside) != 0 {
		return 0, refuse("the first input carries no files or outside text")
	}
	sc := a.c.Scopes[scope]
	if !sc.Enabled {
		return 0, fmt.Errorf("core: switch thread %d: scope %q: %w", id, scope, ErrDisabled)
	}
	propose, err := a.outsideProposal(ctx)
	if err != nil {
		return 0, err
	}
	if propose {
		// A switch is not one a proposal carries: a person makes it.
		return 0, a.refused(name, scope, "the caller's starts are proposals")
	}

	var (
		kind       control.ThreadKind
		confined   bool
		foreign    bool
		noSettings bool
		machine    sql.NullString
		workspace  sql.NullString
		repo       string
	)
	if err := a.c.Store.DB.QueryRowContext(ctx, `SELECT kind, confined, foreign_workspace, no_project_settings, machine, workspace, repo
		FROM threads WHERE id = ?`, int64(id)).Scan(&kind, &confined, &foreign, &noSettings, &machine, &workspace, &repo); err != nil {
		return 0, fmt.Errorf("core: switch thread %d: %w", id, readFailed(err))
	}
	if kind != control.KindOrdinary || confined {
		return 0, refuse(fmt.Sprintf("a %s thread's agent is not switched", cmpKind(kind, confined)))
	}
	if foreign {
		return 0, refuse("the thread was taken in from a window")
	}

	// The agent, as Start checks it.
	_, known := a.c.Agents[r.Agent]
	if a.c.Agents == nil {
		known = r.Agent == a.c.Agent
	}
	if r.Agent == "" || !known {
		a.c.Log.Warn("agent switch refused", "thread", int64(id), "scope", scope, "agent", r.Agent, "reason", "unknown agent")
		return 0, fmt.Errorf("core: switch thread %d: agent %q: %w", id, r.Agent, control.ErrUnknownAgent)
	}
	if r.Effort != "" && !slices.Contains(control.Efforts, r.Effort) {
		return 0, fmt.Errorf("core: switch thread %d: effort %q: %w", id, r.Effort, control.ErrUnknownEffort)
	}
	if noSettings && (a.c.CanOmitProjectSettings == nil || !a.c.CanOmitProjectSettings(r.Agent)) {
		return 0, refuse("the thread runs without its repository's settings, which the agent cannot omit")
	}
	// The thread's machine must offer the agent; a start that waits for
	// one is not idle.
	if !machine.Valid || machine.String == "" {
		return 0, fmt.Errorf("core: switch thread %d: it waits for a machine: %w", id, ErrBusy)
	}
	on := machine.String
	if a.c.Placement == nil {
		if on != store.LocalMachine {
			return 0, refuse("its machine is not configured")
		}
		if a.c.LocalAgents != nil && !slices.Contains(a.c.LocalAgents, r.Agent) {
			return 0, refuse("its machine does not offer the agent")
		}
	} else {
		m, ok := a.c.Placement.Machines[on]
		if !ok || m.Agents != nil && !slices.Contains(m.Agents, r.Agent) {
			return 0, refuse("its machine does not offer the agent")
		}
		if sc.Machines != nil && !slices.Contains(sc.Machines, on) {
			return 0, refuse("the scope does not permit its machine")
		}
	}
	// The caller, and the approver of a proposal it carries out, as Start
	// checks them for that agent on that machine.
	allowed, err := a.subscriptionDestinations(ctx, name, scope, r.Agent, on)
	if err != nil {
		return 0, err
	}
	if allowed, err = a.approvedDestinations(ctx, scope, r.Agent, on, allowed); err != nil {
		return 0, err
	}
	if allowed != nil && !allowed[on] {
		return 0, a.subscriptionRefused(ctx, name, scope, LoginAccount{Machine: on, Agent: r.Agent})
	}
	if !workspace.Valid || workspace.String == "" {
		return 0, refuse("the thread has no workspace yet")
	}
	supersede, ok := a.c.Runner.(SupersedeRunner)
	if !ok {
		return 0, refuse("the runner cannot end a session for another")
	}
	model, effort := a.c.ModelOf(scope, r.Agent, r.Model, r.Effort)

	inboxKey := "switch:" + scope + "\x00" + r.Key
	if r.pendingKey != "" {
		inboxKey = "pending-switch-apply:" + r.pendingKey
	}
	defer a.c.locks.lock(inboxKey)()
	if !r.queue {
		if sid, ok, err := a.c.switched(ctx, inboxKey); err != nil || ok {
			return sid, err
		}
	}

	if !r.queue {

		in = a.marked(in)
		if in, err = a.inputHooks(ctx, name, id, scope, in); err != nil {
			return 0, err
		}
		in.Link = nil
		in.Via = a.caller.Via

	}

	defer a.c.locks.lock(threadLock(id))()
	if r.queue {
		var accepted bool
		if err := a.c.Store.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM inbox WHERE key=?)`, "pending-agent-switch:"+scope+"\x00"+r.Key).Scan(&accepted); err != nil || accepted {
			return 0, err
		}
	}
	old, state, err := a.c.current(ctx, a.c.Store.DB, id)
	if err != nil {
		return 0, err
	}
	if !r.queue && state != control.Idle && state != control.Asleep {
		return 0, fmt.Errorf("core: switch thread %d: it is %s: %w", id, state, ErrBusy)
	}
	var was string
	if err := a.c.Store.DB.QueryRowContext(ctx, `SELECT agent FROM sessions WHERE id = ?`, old).Scan(&was); err != nil {
		return 0, err
	}
	if was == r.Agent {
		return 0, refuse("the thread runs on that agent already")
	}

	if r.queue {
		return old, a.queueAgentSwitch(ctx, scope, r)
	}

	first := FirstInput{Webhook: a.caller.Webhook, AcceptedOperation: control.OpStart, Principal: a.caller.Principal, From: a.caller.From, Key: r.Key,
		Text: in.Text, Before: in.Before, After: in.After, Via: in.Via, Dir: workspace.String,
		// The launch, here or in Recover, waits for the old agent to end
		// before the new one starts in the same workspace.
		PreviousSession: old}
	var sid int64
	errDup := errors.New("the key was accepted before")
	err = supersede.Supersede(ctx, old, func(tx *store.Tx) error {
		if err := a.outsideCheck(ctx, tx); err != nil {
			return err
		}
		if r.pendingKey != "" {
			var key string
			if err := tx.QueryRowContext(ctx, `SELECT key FROM pending_agent_switch_requests WHERE thread_id = ?`, int64(id)).Scan(&key); err != nil || key != r.pendingKey {
				return ErrBusy
			}
			if _, _, err := tx.TakePendingSwitch(ctx, int64(id)); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM pending_agent_switch_requests WHERE thread_id = ?`, int64(id)); err != nil {
				return err
			}
		} else {
			var pending bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pending_agent_switches WHERE thread_id = ?)`, int64(id)).Scan(&pending); err != nil {
				return err
			}
			if pending {
				return ErrBusy
			}
		}
		if err := switchIdle(ctx, tx, id, old); err != nil {
			return err
		}
		at := a.c.now()
		now := at.UnixMilli()
		// The old session ends here, with no state event: the thread goes
		// on in the new one, and is neither closed nor asleep meanwhile.
		// Unlike Close, this does not restore a set_aside session's
		// agent_session_id or drop its aside files: a superseded session is
		// never resumed, so there is nothing to restore it for.
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET state = ?, launch = 0, updated_at = ? WHERE id = ?`,
			string(control.Closed), now, old); err != nil {
			return err
		}
		fb, _ := json.Marshal(first)
		res, err := tx.ExecContext(ctx, `INSERT INTO sessions (thread_id, agent, state, model, effort, first_input, launch, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?)`,
			int64(id), r.Agent, string(control.Creating), model, effort, string(fb), now, now)
		if err != nil {
			return err
		}
		if sid, err = res.LastInsertId(); err != nil {
			return err
		}
		if sid, err = a.c.newAttachmentSession(ctx, tx, sid); err != nil {
			return err
		}
		if r.pendingKey != "" {
			if _, err := tx.ExecContext(ctx, `INSERT INTO agent_switch_applications(thread_id,session_id) VALUES(?,?) ON CONFLICT(thread_id) DO UPDATE SET session_id=excluded.session_id,retry=1`, int64(id), sid); err != nil {
				return err
			}
		}
		ref, _ := json.Marshal(sid)
		accepted, err := tx.Accept(ctx, inboxKey, ref)
		if err != nil {
			return err
		}
		if !accepted {
			return errDup
		}
		if _, err := tx.ExecContext(ctx, `UPDATE threads SET state = ?, updated_at = ? WHERE id = ?`,
			string(control.Creating), now, int64(id)); err != nil {
			return err
		}
		data, _ := json.Marshal(map[string]any{"session": old, "new_session": sid, "reason": ReasonAgentSwitched, "agent": r.Agent})
		_, err = tx.Append(ctx, control.Event{Thread: id, Scope: scope, Time: at, Kind: "session_replaced", Data: data})
		return err
	})
	if errors.Is(err, errOutsideChanged) {
		return 0, a.refused(name, scope, "the caller's starts are proposals")
	}
	if errors.Is(err, errDup) {
		sid, _, err := a.c.switched(ctx, inboxKey)
		return sid, err
	}
	if err != nil {
		// Supersede may refuse before it runs end (the thread has a newer
		// session already), so a newer session does not show the switch
		// was recorded. The inbox row the switch's transaction writes does.
		if recorded, ok, qerr := a.c.switched(context.WithoutCancel(ctx), inboxKey); qerr != nil || !ok || sid == 0 || recorded != sid {
			return 0, err
		}
		// The switch was recorded; only stopping the old agent failed.
		// The launch below retires the old session first and does not start
		// the new agent while the old one may still run; Recover tries again.
		a.c.Log.Error("agent switched, but stopping the old session's agent", "thread", int64(id), "session", old, "err", err)
	}
	a.c.Log.Info("agent switched", a.via("thread", int64(id), "scope", scope, "session", old, "new_session", sid,
		"from", was, "agent", r.Agent, "principal", string(a.caller.Principal))...)
	l := Launch{Webhook: a.caller.Webhook, AcceptedOperation: control.OpStart, Session: sid, Thread: id, Agent: r.Agent,
		Model: model, Effort: effort, Principal: a.caller.Principal, From: a.caller.From, Key: r.Key, Input: in, Dir: workspace.String}
	if err := a.c.launch(ctx, l, repo); err != nil {
		return sid, err
	}
	return sid, nil
}

// switchIdle refuses, with ErrBusy, a switch of thread id whose current
// session is not old, idle or asleep with nothing in flight: a running
// turn, an open request, input or an answer no turn has reported, a
// deferred input on its way, or a start waiting for a machine.
func switchIdle(ctx context.Context, tx *store.Tx, id control.ThreadID, old int64) error {
	var (
		newest  int64
		state   string
		first   string
		turns   int
		open    int
		pending int
		sends   int
		places  int
		held    int
	)
	if err := tx.QueryRowContext(ctx, `SELECT s.id, s.state, s.first_input,
		(SELECT count(*) FROM turns WHERE session_id = s.id AND ended_at IS NULL),
		(SELECT count(*) FROM requests WHERE session_id = s.id AND state = 'open'),
		(SELECT count(*) FROM pending_inputs WHERE session_id = s.id),
		(SELECT count(*) FROM deferred_sends WHERE session = s.id AND state IN ('accepted', 'handoff')),
		(SELECT count(*) FROM pending_placements WHERE thread_id = s.thread_id),
		(SELECT count(*) FROM machine_held_actions WHERE thread_id = s.thread_id AND state IN ('pending','dispatching'))
		FROM sessions s WHERE s.thread_id = ? ORDER BY s.id DESC LIMIT 1`, int64(id)).
		Scan(&newest, &state, &first, &turns, &open, &pending, &sends, &places, &held); err != nil {
		return err
	}
	switch {
	case newest != old:
		return fmt.Errorf("core: switch thread %d: its session changed: %w", id, ErrBusy)
	case control.State(state) != control.Idle && control.State(state) != control.Asleep:
		return fmt.Errorf("core: switch thread %d: it is %s: %w", id, state, ErrBusy)
	case first != "":
		return fmt.Errorf("core: switch thread %d: its first input is not reported: %w", id, ErrBusy)
	case turns > 0:
		return fmt.Errorf("core: switch thread %d: a turn runs: %w", id, ErrBusy)
	case open > 0:
		return fmt.Errorf("core: switch thread %d: a request is open: %w", id, ErrBusy)
	case pending > 0:
		return fmt.Errorf("core: switch thread %d: input no turn has reported: %w", id, ErrBusy)
	case sends > 0:
		return fmt.Errorf("core: switch thread %d: a deferred input is on its way: %w", id, ErrBusy)
	case held > 0:
		return fmt.Errorf("core: switch thread %d: an earlier input waits for its machine: %w", id, ErrBusy)
	case places > 0:
		return fmt.Errorf("core: switch thread %d: it waits for a machine: %w", id, ErrBusy)
	}
	return nil
}

// switched returns the session a switch with inboxKey started, if one did.
func (c *Core) switched(ctx context.Context, inboxKey string) (int64, bool, error) {
	return switchedIn(ctx, c.Store.DB, inboxKey)
}

// switchedIn is switched, read from q.
func switchedIn(ctx context.Context, q querier, inboxKey string) (int64, bool, error) {
	var data []byte
	err := q.QueryRowContext(ctx, `SELECT data FROM inbox WHERE key = ?`, inboxKey).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("core: inbox: %w", err)
	}
	var sid int64
	if err := json.Unmarshal(data, &sid); err != nil {
		return 0, false, fmt.Errorf("core: inbox: %w", err)
	}
	return sid, true, nil
}

// cmpKind names a thread's kind for a refusal.
func cmpKind(kind control.ThreadKind, confined bool) string {
	if kind == control.KindOrdinary && confined {
		return "confined"
	}
	return string(kind)
}
