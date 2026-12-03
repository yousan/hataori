package core

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

func (c *Core) subscriptionStoredCaller(ctx context.Context, q querier, caller control.Caller, scope string, id control.ThreadID) error {
	a := c.As(caller).(*api)
	if !c.People.May(string(a.caller.Principal), scope) {
		return a.refused("Deliver", scope, "the person may not act in the scope")
	}
	return a.subscriptionThreadQuery(ctx, q, "Deliver", scope, id)
}
func (c *Core) revalidateSubscriptionInitial(ctx context.Context, tx *store.Tx, sid int64) error {
	if c.Subscriptions == nil {
		return nil
	}
	var raw, scope string
	var id control.ThreadID
	if err := tx.QueryRowContext(ctx, `SELECT s.first_input,t.scope,t.id FROM sessions s JOIN threads t ON t.id=s.thread_id WHERE s.id=?`, sid).Scan(&raw, &scope, &id); err != nil {
		return err
	}
	if raw == "" {
		return nil
	}
	var f FirstInput
	if err := json.Unmarshal([]byte(raw), &f); err != nil {
		return err
	}
	if f.Written || f.NoInput {
		return nil
	}
	err := c.subscriptionStoredCaller(ctx, tx, control.Caller{Principal: f.Principal, From: f.From, Webhook: f.Webhook}, scope, id)
	if err == nil {
		return nil
	}
	if !errors.Is(err, ErrForbidden) {
		return err
	}
	if f.Sent {
		var seq uint64
		if e := tx.QueryRowContext(ctx, `SELECT last_seq+1 FROM sessions WHERE id=?`, sid).Scan(&seq); e != nil {
			return e
		}
		if e := c.Machine.ApplyTx(ctx, tx, sid, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Kind: agent.TurnEnded, Seq: seq, Input: "first", Status: agent.Failed, Reason: agent.NotDelivered}}); e != nil {
			return e
		}
	}
	if _, e := tx.ExecContext(ctx, `INSERT INTO machine_rejected_inputs(session_id,data,reason,created_at) VALUES(?,?,?,?)`, sid, raw, SubscriptionReason, c.now().UnixMilli()); e != nil {
		return e
	}
	if _, e := tx.ExecContext(ctx, `UPDATE sessions SET first_input='' WHERE id=?`, sid); e != nil {
		return e
	}
	return err
}
func (c *Core) revalidateSubscriptionPending(ctx context.Context, sid, pending int64) error {
	if c.Subscriptions == nil {
		return nil
	}
	var raw, data, scope string
	var id control.ThreadID
	if err := c.Store.DB.QueryRowContext(ctx, `SELECT p.authority,p.data,t.scope,t.id FROM pending_inputs p JOIN sessions s ON s.id=p.session_id JOIN threads t ON t.id=s.thread_id WHERE p.id=? AND s.id=?`, pending, sid).Scan(&raw, &data, &scope, &id); err != nil {
		return err
	}
	var a struct{ Caller control.Caller }
	if raw == "" {
		// Older single-machine daemons stored the accepted caller in Origin only.
		// Never invent an owner or webhook for an input whose provenance is absent.
		var p session.PendingInput
		if json.Unmarshal([]byte(data), &p) != nil || p.Origin == nil {
			return ErrMachineUnchecked // retain unknown legacy work for operator recovery
		}
		a.Caller = control.Caller{Principal: p.Origin.Principal, From: p.Origin.From}
	} else if json.Unmarshal([]byte(raw), &a) != nil {
		return ErrMachineUnchecked
	}
	return c.subscriptionStoredCaller(ctx, c.Store.DB, a.Caller, scope, id)
}
