package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// ErrInitialEvidenceUnavailable is the exact no-effect initial-input hold
// outcome. It classifies as ErrMachineUnchecked, but consumers must compare it
// directly: wrapping or joining it with another failure must not mask that error.
var ErrInitialEvidenceUnavailable = fmt.Errorf("initial login evidence unavailable: %w", ErrMachineUnchecked)

const initialLoginEvidenceLifetime = 5 * time.Second

// Initial evidence is scoped to one boundary, not a billing cache. The complete
// durable input and target must still match when the transaction consumes it.
type initialLoginSnapshot struct {
	Input, Scope, Agent, Spec string
	Thread                    control.ThreadID
	Latest                    int64
	Machine                   sql.NullString
}

type initialLoginEvidence struct {
	core     *Core
	policy   *Subscriptions
	sid      int64
	snapshot initialLoginSnapshot
	account  LoginAccount
	shared   bool
	expires  time.Time
}
type initialLoginKey struct{}

func readInitialLogin(ctx context.Context, q querier, sid int64) (initialLoginSnapshot, error) {
	var s initialLoginSnapshot
	err := q.QueryRowContext(ctx, `SELECT s.first_input,t.scope,t.id,t.machine,a.id,a.agent,a.spec FROM sessions s JOIN threads t ON t.id=s.thread_id JOIN sessions a ON a.id=(SELECT max(v.id) FROM sessions v WHERE v.thread_id=t.id) WHERE s.id=?`, sid).Scan(&s.Input, &s.Scope, &s.Thread, &s.Machine, &s.Latest, &s.Agent, &s.Spec)
	return s, err
}

// PrepareInitial obtains login evidence before opening a store transaction.
// Failure to obtain a snapshot leaves no evidence: the transaction must retain
// the input without delivering it, while still committing unrelated events.
func (c *Core) PrepareInitial(ctx context.Context, sid int64) context.Context {
	if c.Subscriptions == nil {
		return ctx
	}
	// A failed new preparation must not expose evidence inherited from ctx.
	ctx = context.WithValue(ctx, initialLoginKey{}, initialLoginEvidence{})
	snapshot, err := readInitialLogin(ctx, c.Store.DB, sid)
	if err != nil || snapshot.Input == "" {
		return ctx
	}
	var f FirstInput
	if json.Unmarshal([]byte(snapshot.Input), &f) != nil || f.Written || f.NoInput {
		return ctx
	}
	a := c.As(control.Caller{Principal: f.Principal, From: f.From, Webhook: f.Webhook}).(*api)
	if a.subscriptionExempt(snapshot.Scope) {
		return ctx
	}
	evidence := initialLoginEvidence{core: c, policy: c.Subscriptions, sid: sid, snapshot: snapshot, account: LoginAccount{Machine: snapshot.Machine.String, Agent: snapshot.Agent}}
	var state struct{ Spec struct{ ConfigDir string } }
	valid := snapshot.Spec == "" || json.Unmarshal([]byte(snapshot.Spec), &state) == nil
	evidence.account.ConfigDir = state.Spec.ConfigDir
	if valid && snapshot.Machine.Valid && c.Subscriptions.Probe != nil {
		evidence.shared = c.Subscriptions.Probe(ctx, evidence.account)
	}
	evidence.expires = time.Now().Add(initialLoginEvidenceLifetime)
	return context.WithValue(ctx, initialLoginKey{}, evidence)
}

// This path is transaction-only: never fall back to probing on absent evidence.
func (c *Core) subscriptionInitialDecision(ctx context.Context, q querier, sid int64, caller control.Caller, scope string) error {
	a := c.As(caller).(*api)
	if !c.People.May(string(a.caller.Principal), scope) {
		return a.refused("Deliver", scope, "the person may not act in the scope")
	}
	if a.subscriptionExempt(scope) {
		return nil
	}
	evidence, ok := ctx.Value(initialLoginKey{}).(initialLoginEvidence)
	if !ok || evidence.core != c || evidence.policy != c.Subscriptions || evidence.sid != sid || !time.Now().Before(evidence.expires) {
		return ErrInitialEvidenceUnavailable
	}
	snapshot, err := readInitialLogin(ctx, q, sid)
	if err != nil {
		return err
	}
	if snapshot != evidence.snapshot {
		return ErrInitialEvidenceUnavailable
	}
	if evidence.shared {
		return nil
	}
	return a.subscriptionRefused(ctx, "Deliver", scope, evidence.account)
}
