package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/handoff"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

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

func (a *api) queueAgentSwitch(ctx context.Context, scope string, r SwitchRequest, state control.State) error {
	if state != control.Running && state != control.Waiting && state != control.Idle && state != control.Asleep {
		return ErrBusy
	}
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
	rows, err := c.Store.DB.QueryContext(ctx, `SELECT thread_id FROM pending_agent_switches UNION SELECT thread_id FROM agent_switch_inputs ORDER BY thread_id`)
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
		if err := c.applyAgentSwitch(ctx, id); err != nil {
			return err
		}
		if err := c.releaseSwitchInput(ctx, id); err != nil {
			return err
		}
	}
	return nil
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
		_, state, e := c.current(ctx, c.Store.DB, id)
		if e != nil {
			return e
		}
		if state != control.Idle && state != control.Asleep && state != control.Closed && state != control.Removed && state != control.Failed {
			return nil
		}
		a := c.As(caller).(*api)
		if a.caller.Principal != caller.Principal {
			err = ErrForbidden
		} else if _, err = a.actThreadGrant(ctx, control.OpStart, "SwitchAgent", id); err == nil {
			var text string
			text, err = handoff.Compose(ctx, c.Store.DB, id, c.handoffFacts(ctx, id))
			if err == nil {
				sid, err = a.switchAgent(ctx, SwitchRequest{Thread: id, Agent: p.Agent, Model: p.Model, Effort: p.Effort, Key: key, Input: control.Input{Text: text}, pendingKey: key})
			}
		}
	}
	if sid != 0 {
		return nil
	} // application committed; launch recovery owns its effects
	if err == nil || errors.Is(err, ErrBusy) {
		return nil
	}
	reason := "agent_unavailable"
	switch {
	case errors.Is(err, control.ErrUnknownAgent):
		reason = "agent_not_configured"
	case errors.Is(err, ErrForbidden), errors.Is(err, ErrNotFound), errors.Is(err, ErrDisabled):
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

// holdSwitchInputTx runs in Send's acceptance transaction. Answers to open
// questions use the ordinary answer path so the current turn can finish.
func (a *api) holdSwitchInputTx(ctx context.Context, tx *store.Tx, id control.ThreadID, in control.Input) (bool, error) {
	var hold bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pending_agent_switches WHERE thread_id=?) OR EXISTS(SELECT 1 FROM agent_switch_inputs WHERE thread_id=?)`, int64(id), int64(id)).Scan(&hold); err != nil || !hold {
		return false, err
	}
	caller, err := json.Marshal(a.caller)
	if err != nil {
		return false, err
	}
	input, err := json.Marshal(in)
	if err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO agent_switch_inputs(thread_id,caller,input) VALUES(?,?,?)`, int64(id), string(caller), string(input))
	return err == nil, err
}

func (c *Core) releaseSwitchInput(ctx context.Context, id control.ThreadID) error {
	var n int64
	var raw, input string
	err := c.Store.DB.QueryRowContext(ctx, `SELECT q.id,q.caller,q.input FROM agent_switch_inputs q JOIN threads t ON t.id=q.thread_id
  WHERE q.thread_id=? AND NOT EXISTS(SELECT 1 FROM pending_agent_switches WHERE thread_id=q.thread_id)
  AND t.state IN ('idle','asleep') ORDER BY q.id LIMIT 1`, int64(id)).Scan(&n, &raw, &input)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var caller control.Caller
	var in control.Input
	if json.Unmarshal([]byte(raw), &caller) != nil || json.Unmarshal([]byte(input), &in) != nil {
		return fmt.Errorf("core: invalid held switch input %d", n)
	}
	a := c.As(caller).(*api)
	a.switchReplay = true
	// The original key was accepted with the queue row. This private receipt
	// bridges a crash after Send committed but before the queue row is removed.
	key := fmt.Sprintf("agent-switch-input:%d", n)
	if err = a.send(ctx, id, key, in, control.Refuse, nil); err != nil {
		return err
	}
	_, err = c.Store.DB.ExecContext(ctx, `DELETE FROM agent_switch_inputs WHERE id=?`, n)
	return err
}
