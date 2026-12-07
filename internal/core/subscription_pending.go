package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// ErrPendingCheckFailed means the authority of a queued input could not be
// read, not that it was refused. It classifies as ErrMachineUnchecked, so the
// runner keeps the row queued and checks it again instead of withdrawing it.
var ErrPendingCheckFailed = fmt.Errorf("queued input authority could not be checked: %w", ErrMachineUnchecked)

// pendingCheckFailed keeps a failed read of a queued input's authority from
// reaching the runner as a refusal. A missing row has nothing left to keep.
func pendingCheckFailed(err error) error {
	if err == nil || errors.Is(err, ErrForbidden) || errors.Is(err, ErrMachineUnchecked) || errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return errors.Join(ErrPendingCheckFailed, err)
}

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
	err := c.subscriptionInitialDecision(ctx, tx, sid, control.Caller{Principal: f.Principal, From: f.From, Webhook: f.Webhook}, scope)
	if err == nil {
		return nil
	}
	if !errors.Is(err, ErrForbidden) {
		return err
	}
	if f.Sent && f.TurnID != 0 {
		var current int64
		if e := tx.QueryRowContext(ctx, `SELECT coalesce(max(id),0) FROM turns WHERE session_id=? AND ended_at IS NULL`, sid).Scan(&current); e != nil {
			return e
		}
		if current == f.TurnID {
			var seq uint64
			if e := tx.QueryRowContext(ctx, `SELECT last_seq+1 FROM sessions WHERE id=?`, sid).Scan(&seq); e != nil {
				return e
			}
			if e := c.Machine.ApplyTx(ctx, tx, sid, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Kind: agent.TurnEnded, Seq: seq, Input: "first", Status: agent.Failed, Reason: agent.NotDelivered}}); e != nil {
				return e
			}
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
	var written int
	var id control.ThreadID
	if err := c.Store.DB.QueryRowContext(ctx, `SELECT p.authority,p.data,t.scope,t.id,p.written FROM pending_inputs p JOIN sessions s ON s.id=p.session_id JOIN threads t ON t.id=s.thread_id WHERE p.id=? AND s.id=?`, pending, sid).Scan(&raw, &data, &scope, &id, &written); err != nil {
		return pendingCheckFailed(err)
	}
	// Once transport has begun, later codec actions complete the same write;
	// do not relabel it as undelivered or leave a partial paste for the next input.
	if written != 0 {
		return nil
	}
	var a struct{ Caller control.Caller }
	if raw == "" {
		// Older single-machine daemons stored the accepted caller in Origin only.
		// Never invent an owner or webhook for an input whose provenance is absent.
		var p session.PendingInput
		if json.Unmarshal([]byte(data), &p) != nil {
			return ErrMachineUnchecked
		}
		if p.Origin != nil {
			a.Caller = control.Caller{Principal: p.Origin.Principal, From: p.Origin.From}
		} else {
			// Answers predate Origin. pend binds each answer to the exact caller
			// turn created by the accepted Answer transition, not the latest turn.
			err := c.Store.DB.QueryRowContext(ctx, `SELECT tr.principal,tr.from_id FROM pending_inputs p JOIN turns tr ON tr.id=p.caller_turn AND tr.session_id=p.session_id WHERE p.id=? AND p.session_id=? AND p.request!=''`, pending, sid).Scan(&a.Caller.Principal, &a.Caller.From)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrMachineUnchecked
			}
			if err != nil {
				return pendingCheckFailed(err)
			}
		}
	} else if json.Unmarshal([]byte(raw), &a) != nil {
		return ErrMachineUnchecked
	}
	err := c.subscriptionStoredCaller(ctx, c.Store.DB, a.Caller, scope, id)
	if err != nil && !errors.Is(err, ErrForbidden) {
		// The pending row was just read, so its thread and session exist:
		// any other failure is a failed read, never a decided refusal.
		return errors.Join(ErrPendingCheckFailed, err)
	}
	if errors.Is(err, ErrForbidden) {
		// Unknown status intentionally has the same policy as subscription.
		// Keep the entire accepted payload before the runner withdraws it;
		// a transient failed probe must not erase the only copy of the work.
		archived, e := json.Marshal(struct {
			Pending   int64
			Data      json.RawMessage
			Authority string
		}{pending, json.RawMessage(data), raw})
		if e != nil {
			return errors.Join(ErrMachineUnchecked, e)
		}
		if _, e = c.Store.DB.ExecContext(ctx, `INSERT INTO machine_rejected_inputs(session_id,data,reason,created_at) VALUES(?,?,?,?)`, sid, string(archived), SubscriptionReason, c.now().UnixMilli()); e != nil {
			return errors.Join(ErrMachineUnchecked, e)
		}
	}
	return err
}
