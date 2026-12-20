package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/handoff"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// switchInput retains daemon-only input metadata that Input omits on the wire.
type switchInput struct {
	Input       control.Input
	Attachments []control.IncomingFile
	Files       []control.InputFile
	Outside     []control.OutsideText
}

func (a *api) sendReceiptKey(scope, key string, guard *sendGuard) string {
	if a.switchReplay != 0 {
		return fmt.Sprintf("pending-switch-input:%s\x00%d", scope, a.switchReplay)
	}
	return sendInboxKey(scope, key, guard)
}

func (c *Core) switchCaller(ctx context.Context, old control.Caller, id control.ThreadID) (control.Caller, error) {
	var scope, repo string
	if err := c.Store.DB.QueryRowContext(ctx, `SELECT scope,repo FROM threads WHERE id=?`, int64(id)).Scan(&scope, &repo); err != nil {
		return control.Caller{}, err
	}
	var fresh control.Caller
	var err error
	if c.SwitchCaller != nil {
		fresh, err = c.SwitchCaller(ctx, old, scope, repo)
	} else if old.From == "" && old.Via == "" && old.Limit == nil && old.AsksIn == 0 && old.Principal == control.Principal(c.People.Owner()) {
		// A daemon-authenticated direct owner needs no revocable route.
		fresh = control.Caller{Principal: old.Principal, Scopes: []string{scope}, May: control.OpStart | control.OpSend}
	} else {
		err = ErrForbidden
	}
	if err != nil {
		return control.Caller{}, err
	}
	// Conversation identity is accepted provenance, not a saved grant. Keep
	// the issuing conversation when the current factory refreshes its policy.
	fresh.ConversationKey = old.ConversationKey
	fresh = c.As(fresh).(*api).caller
	if fresh.Principal == "" || fresh.Principal != old.Principal {
		return control.Caller{}, ErrForbidden
	}
	return fresh, nil
}

// RequestAgentSwitch records a person's request for the worker's next idle
// boundary. It never interrupts a turn. A new key replaces the previous
// request; repeating a key, including after cancellation, changes nothing.
// This in-process entry does not change the idle-only control operation.
func (c *Core) RequestAgentSwitch(ctx context.Context, caller control.Caller, r control.SwitchAgentRequest) error {
	a := c.As(caller).(*api)
	// Durable person requests cannot retain a revocable plugin/tool grant.
	if a.caller.Principal == "" || a.caller.Limit != nil || a.caller.AsksIn != 0 {
		return ErrForbidden
	}
	_, err := a.switchAgent(ctx, SwitchRequest{Thread: r.ID, Agent: r.Agent, Model: r.Model, Effort: r.Effort, Key: r.Key, queue: true})
	return err
}

func (a *api) queueAgentSwitch(ctx context.Context, scope string, r SwitchRequest) error {
	caller, err := json.Marshal(a.caller)
	if err != nil {
		return err
	}
	key := "pending-agent-switch:" + scope + "\x00" + r.Key
	return a.c.Store.Update(ctx, func(tx *store.Tx) error {
		if err := a.outsideCheck(ctx, tx); err != nil {
			return err
		}
		accepted, err := tx.Accept(ctx, key, []byte(`true`))
		if err != nil || !accepted {
			return err
		}
		_, state, err := a.c.current(ctx, tx, r.Thread)
		if err != nil {
			return err
		}
		if state != control.Running && state != control.Waiting && state != control.Idle && state != control.Asleep {
			return ErrBusy
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO pending_agent_switches(thread_id,agent,model,effort,asked_by) VALUES(?,?,?,?,?)
   ON CONFLICT(thread_id) DO UPDATE SET agent=excluded.agent,model=excluded.model,effort=excluded.effort,asked_by=excluded.asked_by`, int64(r.Thread), r.Agent, r.Model, r.Effort, string(a.caller.Principal)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO pending_agent_switch_requests(thread_id,key,caller) VALUES(?,?,?)
   ON CONFLICT(thread_id) DO UPDATE SET key=excluded.key,caller=excluded.caller`, int64(r.Thread), key, string(caller)); err != nil {
			return err
		}
		return switchNotice(ctx, tx, r.Thread, scope, r.Agent, "pending", "")
	})
}

// CancelAgentSwitch cancels a pending request. Previously held inputs remain
// durable and are delivered in order on the current agent.
func (c *Core) CancelAgentSwitch(ctx context.Context, caller control.Caller, id control.ThreadID) error {
	a := c.As(caller).(*api)
	if _, err := a.actThreadGrant(ctx, control.OpStart, "SwitchAgent", id); err != nil {
		return err
	}
	defer c.locks.lock(threadLock(id))()
	return c.Store.Update(ctx, func(tx *store.Tx) error {
		if _, _, err := tx.TakePendingSwitch(ctx, int64(id)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM pending_agent_switch_requests WHERE thread_id=?`, int64(id))
		return err
	})
}

func switchNotice(ctx context.Context, tx *store.Tx, id control.ThreadID, scope, agent, state, reason string) error {
	data, _ := json.Marshal(map[string]string{"agent": agent, "state": state, "reason": reason})
	_, err := tx.Append(ctx, control.Event{Thread: id, Scope: scope, Kind: "agent_switch", Data: data, Time: time.Now()})
	return err
}

// RunAgentSwitches applies pending requests and releases their ordered inputs.
// Supersede rechecks the idle boundary under the runner's lock, so a poll
// cannot stop a turn, an open question or an input already given to the agent.
func (c *Core) RunAgentSwitches(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		if err := c.ApplyAgentSwitches(ctx); err != nil && ctx.Err() == nil {
			c.Log.Error("pending agent switch", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// ApplyAgentSwitches makes one recovery pass. It is also called after reconnect
// alongside recovery. New input is held until application. A record with no caller
// provenance is refused, rather than treated as authorization.
func (c *Core) ApplyAgentSwitches(ctx context.Context) error {
	rows, err := c.Store.DB.QueryContext(ctx, `SELECT thread_id FROM pending_agent_switches UNION SELECT thread_id FROM agent_switch_inputs WHERE state='queued' UNION SELECT app.thread_id FROM agent_switch_applications app JOIN sessions s ON s.id=app.session_id WHERE app.retry=1 AND s.state='creating' AND s.launch IN (1,2) ORDER BY thread_id`)
	if err != nil {
		return err
	}
	var ids []control.ThreadID
	for rows.Next() {
		var id control.ThreadID
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	err = errors.Join(err, rows.Err())
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		err = errors.Join(err, c.applySwitchThread(ctx, id))
	}
	return err
}

func (c *Core) applySwitchThread(ctx context.Context, id control.ThreadID) error {
	defer c.locks.lock(fmt.Sprintf("pending-switch-dispatch:%d", id))()
	var sid int64
	err := c.Store.DB.QueryRowContext(ctx, `SELECT app.session_id FROM agent_switch_applications app JOIN sessions s ON s.id=app.session_id
		WHERE app.thread_id=? AND app.retry=1 AND s.state='creating' AND s.launch IN (1,2) AND s.id=(SELECT max(n.id) FROM sessions n WHERE n.thread_id=s.thread_id)`, int64(id)).Scan(&sid)
	if err == nil {
		if err := c.recoverSession(ctx, sid, id); err != nil {
			return err
		}
		if _, err := c.Store.DB.ExecContext(ctx, `UPDATE agent_switch_applications SET retry=0 WHERE session_id=? AND EXISTS(SELECT 1 FROM sessions WHERE id=? AND (state<>'creating' OR launch=0))`, sid, sid); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err := c.applyAgentSwitch(ctx, id); err != nil {
		return err
	}
	return c.releaseSwitchInput(ctx, id)
}

func (c *Core) applyAgentSwitch(ctx context.Context, id control.ThreadID) error {
	var p store.PendingSwitch
	var key, raw, scope string
	err := c.Store.DB.QueryRowContext(ctx, `SELECT p.agent,p.model,p.effort,p.asked_by,t.scope,coalesce(r.key,''),coalesce(r.caller,'')
		FROM pending_agent_switches p JOIN threads t ON t.id=p.thread_id
		LEFT JOIN pending_agent_switch_requests r ON r.thread_id=p.thread_id WHERE p.thread_id=?`, int64(id)).Scan(&p.Agent, &p.Model, &p.Effort, &p.AskedBy, &scope, &key, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var caller control.Caller
	var sid int64
	if key == "" || json.Unmarshal([]byte(raw), &caller) != nil || string(caller.Principal) != p.AskedBy {
		err = ErrForbidden
	} else {
		// Do not build a handoff or execute hooks until the turn has ended.
		old, state, e := c.current(ctx, c.Store.DB, id)
		if e != nil {
			return e
		}
		if state != control.Idle && state != control.Asleep && state != control.Closed && state != control.Removed && state != control.Failed {
			return nil
		}
		if state == control.Closed || state == control.Removed || state == control.Failed {
			err = ErrForbidden
		} else {
			// Avoid composing handoffs or running hooks while already-known
			// input/questions keep the session outside its idle boundary.
			if err := c.Store.Update(ctx, func(tx *store.Tx) error { return switchIdle(ctx, tx, id, old) }); err != nil {
				if errors.Is(err, ErrBusy) {
					return nil
				}
				return err
			}
			var fresh control.Caller
			fresh, err = c.switchCaller(ctx, caller, id)
			if err == nil {
				a := c.As(fresh).(*api)
				if _, err = a.actThreadGrant(ctx, control.OpStart, "SwitchAgent", id); err == nil {
					var text string
					text, err = handoff.Compose(ctx, c.Store.DB, id, c.handoffFacts(ctx, id))
					if err == nil {
						sid, err = a.switchAgent(ctx, SwitchRequest{Thread: id, Agent: p.Agent, Model: p.Model, Effort: p.Effort, Key: key, Input: control.Input{Text: text}, pendingKey: key})
					}
				}
			}
		}
	}
	if sid != 0 {
		if err == nil {
			_, err = c.Store.DB.ExecContext(ctx, `UPDATE agent_switch_applications SET retry=0 WHERE session_id=?`, sid)
		}
		return err // application committed; only its recorded launch may retry
	}
	if err == nil || errors.Is(err, ErrBusy) {
		return nil
	}
	reason := "agent_unavailable"
	switch {
	case errors.Is(err, control.ErrUnknownAgent):
		reason = "agent_not_configured"
	case errors.Is(err, ErrForbidden), errors.Is(err, ErrNotFound), errors.Is(err, ErrDisabled), errors.Is(err, control.ErrUnknownEffort), errors.Is(err, control.ErrStopped):
		reason = "not_allowed"
	default:
		// An undecided transport/store failure must not consume the request.
		if !errors.Is(err, session.ErrRefused) && !errors.Is(err, control.ErrUnknownEffort) {
			return err
		}
	}
	defer c.locks.lock(threadLock(id))()
	return c.Store.Update(ctx, func(tx *store.Tx) error {
		var current string
		e := tx.QueryRowContext(ctx, `SELECT key FROM pending_agent_switch_requests WHERE thread_id=?`, int64(id)).Scan(&current)
		if errors.Is(e, sql.ErrNoRows) {
			if key != "" {
				return nil
			}
		} else if e != nil {
			return e
		}
		if current != key {
			return nil
		}
		if _, ok, e := tx.TakePendingSwitch(ctx, int64(id)); e != nil || !ok {
			return e
		}
		if _, e := tx.ExecContext(ctx, `DELETE FROM pending_agent_switch_requests WHERE thread_id=?`, int64(id)); e != nil {
			return e
		}
		return switchNotice(ctx, tx, id, scope, p.Agent, "not_applied", reason)
	})
}

// holdSwitchSendTx decides whether raw Send input belongs behind a switch,
// before another durable queue binds it to the old session/run.
func (a *api) holdSwitchSendTx(ctx context.Context, tx *store.Tx, id control.ThreadID, key string, in control.Input) (bool, error) {
	var hold bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pending_agent_switches WHERE thread_id=?) OR EXISTS(SELECT 1 FROM agent_switch_inputs WHERE thread_id=? AND state='queued') OR EXISTS(SELECT 1 FROM agent_switch_applications app JOIN sessions s ON s.id=app.session_id WHERE app.thread_id=? AND s.id=(SELECT max(n.id) FROM sessions n WHERE n.thread_id=s.thread_id) AND s.first_input<>'')`, int64(id), int64(id), int64(id)).Scan(&hold); err != nil || !hold {
		return false, err
	}
	// A duplicate of an older machine-held action retains that action's
	// existing outcome; it cannot become a second switch-held message.
	if key != "" {
		var earlier bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM machine_held_actions WHERE thread_id=? AND kind='send' AND key=?)`, int64(id), key).Scan(&earlier); err != nil || earlier {
			return false, err
		}
	}
	sid, state, err := a.c.current(ctx, tx, id)
	if err != nil {
		return false, err
	}
	if state == control.Closed || state == control.Removed || state == control.Failed {
		return false, ErrClosed
	}
	if questionOpen(state) && !a.caller.AnswersNoQuestion() {
		var open bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM requests WHERE session_id=? AND state='open')`, sid).Scan(&open); err != nil {
			return false, err
		}
		if open {
			return false, nil
		}
	}
	if err := a.outsideCheck(ctx, tx); err != nil {
		return false, err
	}
	if in.Link, err = a.c.ownLink(ctx, tx, id, in.Link, a.caller.From); err != nil {
		return false, err
	}
	if key != "" {
		data, _ := json.Marshal(map[string]any{"thread": id, "session": sid, "text": in.Text})
		// The ordinary Send receipt keeps redelivery tied to this admission.
		var scope string
		if err := tx.QueryRowContext(ctx, `SELECT scope FROM threads WHERE id=?`, int64(id)).Scan(&scope); err != nil {
			return false, err
		}
		ok, err := tx.Accept(ctx, sendInboxKey(scope, key, nil), data)
		if err != nil || !ok {
			return !ok, err
		}
	}
	return a.holdSwitchInputTx(ctx, tx, id, key, in)
}

// holdSwitchInputTx runs in Send's acceptance transaction, including the
// race where a request arrived after raw Send's first queue check.
func (a *api) holdSwitchInputTx(ctx context.Context, tx *store.Tx, id control.ThreadID, key string, in control.Input) (bool, error) {
	var hold bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pending_agent_switches WHERE thread_id=?) OR EXISTS(SELECT 1 FROM agent_switch_inputs WHERE thread_id=? AND state='queued') OR EXISTS(SELECT 1 FROM agent_switch_applications app JOIN sessions s ON s.id=app.session_id WHERE app.thread_id=? AND s.id=(SELECT max(n.id) FROM sessions n WHERE n.thread_id=s.thread_id) AND s.first_input<>'')`, int64(id), int64(id), int64(id)).Scan(&hold); err != nil || !hold {
		return false, err
	}
	provenance := a.caller
	if provenance.AsksIn != 0 && provenance.ConversationKey == nil {
		var key string
		if err := tx.QueryRowContext(ctx, `SELECT outside_key FROM sessions WHERE thread_id=? ORDER BY id DESC LIMIT 1`, int64(provenance.AsksIn)).Scan(&key); err != nil {
			return false, err
		}
		provenance.ConversationKey = &key
	}
	caller, err := json.Marshal(provenance)
	if err != nil {
		return false, err
	}
	input, err := json.Marshal(switchInput{Input: in, Attachments: in.Attachments, Files: in.Files, Outside: in.Outside})
	if err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO agent_switch_inputs(thread_id,caller,input,key,accepted_at) VALUES(?,?,?,?,?)`, int64(id), string(caller), string(input), key, a.c.now().UnixMilli())
	return err == nil, err
}

func (c *Core) releaseSwitchInput(ctx context.Context, id control.ThreadID) error {
	var n int64
	var raw, input, key, scope, state, first string
	var pending bool
	var launch int
	err := c.Store.DB.QueryRowContext(ctx, `SELECT q.id,q.caller,q.input,q.key,t.scope,t.state,(SELECT first_input FROM sessions WHERE thread_id=t.id ORDER BY id DESC LIMIT 1),(SELECT launch FROM sessions WHERE thread_id=t.id ORDER BY id DESC LIMIT 1),
		EXISTS(SELECT 1 FROM pending_agent_switches WHERE thread_id=q.thread_id)
		FROM agent_switch_inputs q JOIN threads t ON t.id=q.thread_id
		WHERE q.thread_id=? AND q.state='queued' ORDER BY q.id LIMIT 1`, int64(id)).Scan(&n, &raw, &input, &key, &scope, &state, &first, &launch, &pending)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	completed := func() (bool, error) {
		var accepted bool
		err := c.Store.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM inbox WHERE key=?)`, fmt.Sprintf("pending-switch-input:%s\x00%d", scope, n)).Scan(&accepted)
		return accepted, err
	}
	remove := func() error {
		_, err := c.Store.DB.ExecContext(ctx, `DELETE FROM agent_switch_inputs WHERE id=? AND state='queued'`, n)
		return err
	}
	if accepted, err := completed(); err != nil {
		return err
	} else if accepted {
		return remove()
	}
	if pending || launch != PlacementLaunchCanceled && (first != "" && (state == "idle" || state == "asleep") || state != "idle" && state != "asleep" && state != "closed" && state != "removed" && state != "failed") {
		return nil
	}
	var caller control.Caller
	var body switchInput
	if json.Unmarshal([]byte(raw), &caller) != nil || json.Unmarshal([]byte(input), &body) != nil {
		return fmt.Errorf("core: invalid held switch input %d", n)
	}
	body.Input.Attachments, body.Input.Files, body.Input.Outside = body.Attachments, body.Files, body.Outside
	if launch == PlacementLaunchCanceled || state == "closed" || state == "removed" || state == "failed" {
		return c.refuseSwitchInput(ctx, id, n, key, caller, body.Input)
	}
	if err := c.Store.Update(ctx, func(tx *store.Tx) error { return c.switchInputLink(ctx, tx, id, scope, body.Input.Link, n) }); err != nil {
		if errors.Is(err, ErrForbidden) {
			return c.refuseSwitchInput(ctx, id, n, key, caller, body.Input)
		}
		return err
	}
	fresh, err := c.switchCaller(ctx, caller, id)
	if err == nil {
		a := c.As(fresh).(*api)
		a.switchReplay = n
		// This message was not an answer when it was held. New questions
		// must never reinterpret it as an answer.
		a.caller.NoAnswer = true
		propose, e := a.outsideProposal(ctx)
		if e != nil {
			err = e
		} else if propose {
			err = ErrForbidden
		} else {
			err = a.send(ctx, id, key, body.Input, control.Refuse, nil)
		}
	}
	if accepted, e := completed(); e != nil {
		return e
	} else if accepted {
		return remove()
	}
	if errors.Is(err, ErrBusy) || errors.Is(err, ErrMachineUnchecked) || errors.Is(err, ErrPlacementWait) {
		return nil
	}
	if err != nil {
		if !errors.Is(err, ErrForbidden) && !errors.Is(err, ErrDisabled) && !errors.Is(err, ErrClosed) && !errors.Is(err, ErrNotFound) && !errors.Is(err, session.ErrRefused) && !errors.Is(err, control.ErrStopped) {
			return err
		}
		return c.refuseSwitchInput(ctx, id, n, key, caller, body.Input)
	}
	return remove()
}

func (c *Core) refuseSwitchInput(ctx context.Context, id control.ThreadID, n int64, key string, caller control.Caller, in control.Input) error {
	return c.Store.Update(ctx, func(tx *store.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE agent_switch_inputs SET state='refused' WHERE id=? AND state='queued'`, n)
		if err != nil {
			return err
		}
		changed, err := res.RowsAffected()
		if err != nil || changed == 0 {
			return err
		}
		sid, _, err := c.current(ctx, tx, id)
		if err != nil {
			return err
		}
		data, _ := json.Marshal(map[string]any{"session": sid, "input": fmt.Sprintf("agent-switch:%d", n), "reason": "not delivered", "text": in.Text, "key": key, "principal": caller.Principal, "from": caller.From, "link": in.Link, "via": caller.Via})
		_, err = tx.Append(ctx, control.Event{Thread: id, Kind: "input_failed", Data: data, Time: c.now()})
		return err
	})
}

// switchInputLink revalidates the route and the input boundary of a saved
// chat message. Relinking cannot authorize an input from the earlier boundary.
func (c *Core) switchInputLink(ctx context.Context, tx *store.Tx, id control.ThreadID, scope string, l *control.LinkRef, n int64) error {
	if l == nil {
		return nil
	}
	sc := c.Scopes[scope]
	if !(sc.Owner == l.Client && scope == l.Channel) && !slices.Contains(sc.ShowIn, l.Client+":"+l.Channel) {
		return ErrForbidden
	}
	var since, accepted int64
	err := tx.QueryRowContext(ctx, `SELECT l.since,q.accepted_at FROM links l JOIN agent_switch_inputs q ON q.thread_id=l.thread_id
		WHERE q.id=? AND l.thread_id=? AND l.client=? AND l.channel=? AND l.thread=?`, n, int64(id), l.Client, l.Channel, l.Thread).Scan(&since, &accepted)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	if since > accepted {
		return ErrForbidden
	}
	return nil
}
