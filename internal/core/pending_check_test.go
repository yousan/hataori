package core

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// acceptedDeferred queues a deferred instruction, lets the target go idle and
// dispatches it, so its accepted input waits in pending_inputs.
func acceptedDeferred(t *testing.T) (*deferredFixture, int64, int64) {
	t.Helper()
	x := newDeferredFixture(t)
	r := x.queue(t)
	x.idle(t)
	x.d.DispatchOnce(context.Background())
	var input string
	if e := x.core.Store.DB.QueryRow(`SELECT input_ref FROM deferred_sends WHERE id=? AND state='accepted'`, r.Number).Scan(&input); e != nil {
		t.Fatalf("deferred instruction was not accepted: %v", e)
	}
	return x, r.Number, mustDeferredInt(t, input)
}

func deferredState(t *testing.T, x *deferredFixture, n int64) string {
	t.Helper()
	var state string
	if e := x.core.Store.DB.QueryRow(`SELECT state FROM deferred_sends WHERE id=?`, n).Scan(&state); e != nil {
		t.Fatal(e)
	}
	return state
}

func renameColumn(t *testing.T, x *deferredFixture, table, from, to string) {
	t.Helper()
	if _, e := x.core.Store.DB.Exec(`ALTER TABLE ` + table + ` RENAME COLUMN ` + from + ` TO ` + to); e != nil {
		t.Fatal(e)
	}
}

// A failed read in the deferred recheck of an accepted input decides nothing:
// it records no refusal, keeps the accepted record and its pending input, and
// the input passes once the read works again.
func TestDeferredPendingRecheckReadFailureKeepsAccepted(t *testing.T) {
	for name, c := range map[string]struct{ table, column string }{
		"marks":    {"conversation_marks", "source"}, // authorityTx's issuer marks (ProposeOutside)
		"issuer":   {"threads", "confined"},          // authorityTx reads the issuer first
		"target":   {"workspaces", "thread_id"},      // only targetTx reads the workspace
		"question": {"requests", "state"},            // targetTx's open-question count
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			x, n, pending := acceptedDeferred(t)
			renameColumn(t, x, c.table, c.column, c.column+"_unreadable")
			e := x.core.RevalidatePending(ctx, x.sid, pending)
			if !errors.Is(e, ErrPendingCheckFailed) || !errors.Is(e, ErrMachineUnchecked) || errors.Is(e, ErrForbidden) {
				t.Fatalf("failed read was not kept unchecked: %v", e)
			}
			if s := deferredState(t, x, n); s != "accepted" {
				t.Fatalf("failed read changed the deferred record to %s", s)
			}
			if count(t, x.core.Store, "pending_inputs") != 1 {
				t.Fatal("failed read removed the accepted input")
			}
			renameColumn(t, x, c.table, c.column+"_unreadable", c.column)
			if e := x.core.RevalidatePending(ctx, x.sid, pending); e != nil {
				t.Fatalf("recovered read did not pass the unchanged authority: %v", e)
			}
			if s := deferredState(t, x, n); s != "accepted" {
				t.Fatalf("recovery changed the deferred record to %s", s)
			}
		})
	}
}

// Decided changes still refuse the accepted input and record it.
func TestDeferredPendingRecheckDecidedRefusalStillRefuses(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *deferredFixture){
		"issuer revoked": func(_ *testing.T, x *deferredFixture) { x.caller.DeferInput = false; x.reconstruct() },
		"open question": func(t *testing.T, x *deferredFixture) {
			if _, e := x.core.Store.DB.Exec(`INSERT INTO requests(session_id,request,handle,state,opened_at) VALUES(?,'q-fixture','q-fixture','open',0)`, x.sid); e != nil {
				t.Fatal(e)
			}
		},
		"target identity changed": func(t *testing.T, x *deferredFixture) {
			if _, e := x.core.Store.DB.Exec(`UPDATE sessions SET agent_session_id='another-conversation' WHERE id=?`, x.sid); e != nil {
				t.Fatal(e)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			x, n, pending := acceptedDeferred(t)
			change(t, x)
			if e := x.core.RevalidatePending(context.Background(), x.sid, pending); !errors.Is(e, ErrForbidden) || errors.Is(e, ErrMachineUnchecked) {
				t.Fatalf("decided change was not refused: %v", e)
			}
			if s := deferredState(t, x, n); s != "refused" {
				t.Fatalf("decided refusal left the record %s", s)
			}
		})
	}
}

// A failed read when a queued instruction is dispatched keeps it queued with
// no refusal; the next dispatch after the read works accepts it.
func TestDeferredDispatchReadFailureKeepsQueued(t *testing.T) {
	ctx := context.Background()
	x := newDeferredFixture(t)
	r := x.queue(t)
	x.idle(t)
	renameColumn(t, x, "requests", "state", "state_unreadable")
	x.d.DispatchOnce(ctx)
	if s := deferredState(t, x, r.Number); s != "queued" {
		t.Fatalf("failed read changed the queued record to %s", s)
	}
	if strings.Contains(x.runner.Calls(), "bounded deferred") {
		t.Fatal("unchecked instruction reached the runner")
	}
	renameColumn(t, x, "requests", "state_unreadable", "state")
	x.d.DispatchOnce(ctx)
	if s := deferredState(t, x, r.Number); s != "accepted" {
		t.Fatalf("recovered dispatch left the record %s", s)
	}
	if got := strings.Count(x.runner.Calls(), "bounded deferred"); got != 1 {
		t.Fatalf("recovered dispatch delivered %d times", got)
	}
}

// A failed read of the issuer's conversation marks when a queued instruction
// is dispatched keeps it queued with no refusal and no delivery.
func TestDeferredDispatchMarksReadFailureKeepsQueued(t *testing.T) {
	ctx := context.Background()
	x := newDeferredFixture(t)
	r := x.queue(t)
	x.idle(t)
	renameColumn(t, x, "conversation_marks", "source", "source_unreadable")
	for range 2 {
		x.reconstruct()
		x.d.DispatchOnce(ctx)
		if s := deferredState(t, x, r.Number); s != "queued" {
			t.Fatalf("failed marks read changed the queued record to %s", s)
		}
		if strings.Contains(x.runner.Calls(), "bounded deferred") {
			t.Fatal("unchecked instruction reached the runner")
		}
	}
	renameColumn(t, x, "conversation_marks", "source_unreadable", "source")
	x.d.DispatchOnce(ctx)
	if s := deferredState(t, x, r.Number); s != "accepted" {
		t.Fatalf("recovered dispatch left the record %s", s)
	}
	if got := strings.Count(x.runner.Calls(), "bounded deferred"); got != 1 {
		t.Fatalf("recovered dispatch delivered %d times", got)
	}
}

// The guarded send rechecks the target's pending work in its own transaction,
// after dispatch's first checks passed. A failure of that late read decides
// nothing: the record stays queued and nothing is delivered, however often
// dispatch runs, and once the read works it is accepted and delivered once.
func TestDeferredGuardReadFailureKeepsQueued(t *testing.T) {
	ctx := context.Background()
	x := newDeferredFixture(t)
	r := x.queue(t)
	x.idle(t)
	// Only the guard's pending-work count reads pending_placements.
	renameColumn(t, x, "pending_placements", "thread_id", "thread_id_unreadable")
	for range 2 {
		x.reconstruct()
		x.d.DispatchOnce(ctx)
		if s := deferredState(t, x, r.Number); s != "queued" {
			t.Fatalf("failed guard read changed the queued record to %s", s)
		}
		if strings.Contains(x.runner.Calls(), "bounded deferred") {
			t.Fatal("unchecked instruction reached the runner")
		}
	}
	renameColumn(t, x, "pending_placements", "thread_id_unreadable", "thread_id")
	for range 2 {
		x.reconstruct()
		x.d.DispatchOnce(ctx)
	}
	if s := deferredState(t, x, r.Number); s != "accepted" {
		t.Fatalf("recovered guard left the record %s", s)
	}
	if got := strings.Count(x.runner.Calls(), "bounded deferred"); got != 1 {
		t.Fatalf("recovered guard delivered %d times", got)
	}
	if n := count(t, x.core.Store, "pending_inputs"); n != 1 {
		t.Fatalf("recovered guard queued %d inputs", n)
	}
}

// Pending work the guard reads is still busy: the record waits queued,
// undelivered, without a refusal.
func TestDeferredGuardPendingWorkStillBusy(t *testing.T) {
	ctx := context.Background()
	x := newDeferredFixture(t)
	r := x.queue(t)
	x.idle(t)
	if _, e := x.core.Store.DB.Exec(`INSERT INTO pending_placements(thread_id,machine,agent,data,created_at) VALUES(?,NULL,'fake','{}',0)`, x.target); e != nil {
		t.Fatal(e)
	}
	x.d.DispatchOnce(ctx)
	if s := deferredState(t, x, r.Number); s != "queued" {
		t.Fatalf("busy target changed the record to %s", s)
	}
	if strings.Contains(x.runner.Calls(), "bounded deferred") {
		t.Fatal("busy target was delivered")
	}
}

// With input hooks, the guarded send first reads whether its key was taken.
// A failure of that read decides nothing: the record stays queued with no
// delivery, and once the read works it is accepted and delivered once.
func TestDeferredSendHooksKeyReadFailureKeepsQueued(t *testing.T) {
	ctx := context.Background()
	x := newDeferredFixture(t)
	hooks := &countHooks{}
	x.core.Hooks = hooks
	r := x.queue(t)
	x.idle(t)
	renameColumn(t, x, "inbox", "key", "key_unreadable")
	for range 2 {
		x.reconstruct()
		x.d.DispatchOnce(ctx)
		if s := deferredState(t, x, r.Number); s != "queued" {
			t.Fatalf("failed key read changed the queued record to %s", s)
		}
		if strings.Contains(x.runner.Calls(), "bounded deferred") {
			t.Fatal("unchecked instruction reached the runner")
		}
	}
	renameColumn(t, x, "inbox", "key_unreadable", "key")
	for range 2 {
		x.reconstruct()
		x.d.DispatchOnce(ctx)
	}
	if s := deferredState(t, x, r.Number); s != "accepted" {
		t.Fatalf("recovered send left the record %s", s)
	}
	if got := strings.Count(x.runner.Calls(), "bounded deferred"); got != 1 {
		t.Fatalf("recovered send delivered %d times", got)
	}
	if hooks.n.Load() == 0 {
		t.Fatal("the input hooks did not run for the delivered input")
	}
}

// stopHooks stops every input at its gate.
type stopHooks struct{}

func (stopHooks) Run(_ context.Context, c control.HookCall) control.HookResult {
	return control.HookResult{Text: c.Text, Stopped: true, By: "fixture", Reason: "stopped by the fixture gate"}
}

// A hook gate that stops the input still refuses it.
func TestDeferredSendHookGateStillRefuses(t *testing.T) {
	ctx := context.Background()
	x := newDeferredFixture(t)
	x.core.Hooks = stopHooks{}
	r := x.queue(t)
	x.idle(t)
	x.d.DispatchOnce(ctx)
	if s := deferredState(t, x, r.Number); s != "refused" {
		t.Fatalf("stopped input left the record %s", s)
	}
	if strings.Contains(x.runner.Calls(), "bounded deferred") {
		t.Fatal("stopped input reached the runner")
	}
}

// A failed read while a person approves a proposed deferred instruction
// decides nothing: the record stays proposed, the proposal stays open, the
// approval returns an error, and approving again once the read works queues it.
// The open-question count is not broken here: Answer reads requests itself first.
func TestDeferredProposalApprovalReadFailureKeepsProposed(t *testing.T) {
	for name, c := range map[string]struct{ table, column string }{
		"issuer": {"threads", "confined"},     // authorityTx reads the issuer first
		"target": {"workspaces", "thread_id"}, // only targetTx reads the workspace
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			x := newDeferredFixture(t)
			x.caller.Propose = true
			r := x.queue(t)
			if r.State != "proposed" || r.Proposal == 0 {
				t.Fatal(r)
			}
			var handle control.RequestID
			if e := x.core.Store.DB.QueryRow(`SELECT handle FROM proposals WHERE id=?`, r.Proposal).Scan(&handle); e != nil {
				t.Fatal(e)
			}
			proposal := func() string {
				t.Helper()
				var state string
				if e := x.core.Store.DB.QueryRow(`SELECT state FROM proposals WHERE id=?`, r.Proposal).Scan(&state); e != nil {
					t.Fatal(e)
				}
				return state
			}
			renameColumn(t, x, c.table, c.column, c.column+"_unreadable")
			for range 2 {
				e := x.owner.Answer(ctx, handle, control.Answer{Allow: true})
				if !isReadFailure(e) || errors.Is(e, ErrForbidden) || errors.Is(e, ErrNotOpen) {
					t.Fatalf("failed read during approval was not returned as undecided: %v", e)
				}
				if s := deferredState(t, x, r.Number); s != "proposed" {
					t.Fatalf("failed read during approval changed the record to %s", s)
				}
				if s := proposal(); s != "open" {
					t.Fatalf("failed read during approval closed the proposal as %s", s)
				}
				if ev := eventsOf(t, x.fixture, 10, "proposal_answered"); len(ev) != 0 {
					t.Fatalf("failed read during approval recorded an answer: %v", ev)
				}
			}
			renameColumn(t, x, c.table, c.column+"_unreadable", c.column)
			if e := x.owner.Answer(ctx, handle, control.Answer{Allow: true}); e != nil {
				t.Fatalf("approval after the read recovered: %v", e)
			}
			if s := deferredState(t, x, r.Number); s != "queued" {
				t.Fatalf("recovered approval left the record %s", s)
			}
			if s := proposal(); s != proposalRun {
				t.Fatalf("recovered approval closed the proposal as %s", s)
			}
		})
	}
}

// An accepted record whose stored data or batch no longer decodes can never
// be checked by a retry: the recheck refuses it as decided, records the
// refusal, and does not keep the input waiting as unchecked.
func TestDeferredPendingRecheckUndecodableRefuses(t *testing.T) {
	for _, column := range []string{"data", "batch"} {
		t.Run(column, func(t *testing.T) {
			ctx := context.Background()
			x, n, pending := acceptedDeferred(t)
			set := `data='{'`
			if column == "batch" {
				set = `handoff='{'`
			}
			if _, e := x.core.Store.DB.Exec(`UPDATE deferred_sends SET `+set+` WHERE id=?`, n); e != nil {
				t.Fatal(e)
			}
			for range 2 {
				e := x.core.RevalidatePending(ctx, x.sid, pending)
				if !errors.Is(e, ErrForbidden) || errors.Is(e, ErrPendingCheckFailed) || errors.Is(e, ErrMachineUnchecked) {
					t.Fatalf("undecodable record was not refused as decided: %v", e)
				}
			}
			if s := deferredState(t, x, n); s != "refused" {
				t.Fatalf("undecodable record left %s", s)
			}
			var reason string
			if e := x.core.Store.DB.QueryRow(`SELECT reason FROM deferred_sends WHERE id=?`, n).Scan(&reason); e != nil {
				t.Fatal(e)
			}
			if !strings.Contains(reason, "could not be decoded") {
				t.Fatalf("refusal reason: %q", reason)
			}
		})
	}
}
