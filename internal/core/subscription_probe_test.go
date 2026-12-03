package core

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

func TestSubscriptionRemotePendingUsesOneArchivingBillingCheck(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		t.Run(map[bool]string{false: "billing-changes", true: "grant-revoked"}[revoke], func(t *testing.T) {
			f, id, sid, revoked := awayFixture(t)
			subscriptionPeople(f)
			awayReady(t, f, sid)
			f.core.Subscriptions = &Subscriptions{Probe: func(context.Context, LoginAccount) bool { return true }}
			a := f.core.As(control.Caller{From: "chat:human", Scopes: []string{"s"}, May: all})
			if err := a.Send(context.Background(), id, "single-billing-check", control.Input{Text: "durable remote work"}, control.Deliver); err != nil {
				t.Fatal(err)
			}
			var pending int64
			if err := f.core.Store.DB.QueryRow(`SELECT max(id) FROM pending_inputs WHERE session_id=?`, sid).Scan(&pending); err != nil {
				t.Fatal(err)
			}
			calls := 0
			f.core.Subscriptions.Probe = func(context.Context, LoginAccount) bool { calls++; return calls == 1 }
			*revoked = revoke
			err := f.core.RevalidatePending(context.Background(), sid, pending)
			if revoke {
				if !errors.Is(err, ErrForbidden) {
					t.Fatalf("fresh grant revocation: %v", err)
				}
			} else if err != nil {
				t.Errorf("second non-archiving billing check refused accepted input: %v", err)
			}
			if calls != 1 {
				t.Errorf("billing probes=%d, want one archiving check", calls)
			}
			// Changed/unknown evidence at the next delivery boundary must archive before
			// returning the refusal that permits the runner to withdraw the input.
			if err := f.core.RevalidatePending(context.Background(), sid, pending); !errors.Is(err, ErrForbidden) {
				t.Fatalf("unknown billing: %v", err)
			}
			var archived string
			if err := f.core.Store.DB.QueryRow(`SELECT data FROM machine_rejected_inputs WHERE session_id=?`, sid).Scan(&archived); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(archived, "durable remote work") {
				t.Fatalf("missing durable payload: %q", archived)
			}
		})
	}
}

func TestSubscriptionInitialEvidenceBoundToDurableInputAndAccount(t *testing.T) {
	for _, mode := range []string{"shared", "unknown", "missing", "input-changed", "agent-changed", "profile-changed", "policy-changed", "expired", "missing-preparation-target"} {
		t.Run(mode, func(t *testing.T) {
			f := newFixture(t, fakeOwner{key: "thread"})
			subscriptionPeople(f)
			f.core.Subscriptions = &Subscriptions{Probe: func(context.Context, LoginAccount) bool { return true }}
			a := f.core.As(control.Caller{From: "chat:human", Scopes: []string{"s"}, May: all})
			id, err := a.Start(context.Background(), control.StartRequest{Scope: "s", Key: "initial", Input: control.Input{Text: "preserve initial evidence"}})
			if err != nil {
				t.Fatal(err)
			}
			var sid int64
			if err := f.core.Store.DB.QueryRow(`SELECT max(id) FROM sessions WHERE thread_id=?`, id).Scan(&sid); err != nil {
				t.Fatal(err)
			}
			probes := 0
			f.core.Subscriptions.Probe = func(ctx context.Context, account LoginAccount) bool {
				probes++
				probeCtx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
				defer cancel()
				var n int
				if err := f.core.Store.DB.QueryRowContext(probeCtx, `SELECT count(*) FROM sessions`).Scan(&n); err != nil {
					t.Errorf("probe inside transaction: %v", err)
					return false
				}
				return mode != "unknown"
			}
			ctx := context.Background()
			if mode != "missing" {
				ctx = f.core.PrepareInitial(ctx, sid)
			}
			var mutation string
			switch mode {
			case "input-changed":
				mutation = `UPDATE sessions SET first_input=replace(first_input,'preserve initial evidence','replacement work') WHERE id=?`
			case "agent-changed":
				mutation = `UPDATE sessions SET agent='different-agent' WHERE id=?`
			case "profile-changed":
				mutation = `UPDATE sessions SET spec='{"Spec":{"ConfigDir":"different-profile"}}' WHERE id=?`
			case "missing-preparation-target":
				ctx = f.core.PrepareInitial(ctx, sid+100)
			case "expired":
				evidence := ctx.Value(initialLoginKey{}).(initialLoginEvidence)
				evidence.expires = time.Now().Add(-time.Second)
				ctx = context.WithValue(ctx, initialLoginKey{}, evidence)
			case "policy-changed":
				f.core.Subscriptions = &Subscriptions{Probe: func(context.Context, LoginAccount) bool { t.Error("fallback probe inside transaction"); return true }}
			}
			if mutation != "" {
				if _, err := f.core.Store.DB.Exec(mutation, sid); err != nil {
					t.Fatal(err)
				}
			}
			var refusal error
			err = f.core.Store.Update(ctx, func(tx *store.Tx) error {
				refusal = f.core.RevalidateInitial(ctx, tx, sid)
				if errors.Is(refusal, ErrForbidden) || errors.Is(refusal, ErrMachineUnchecked) {
					return nil
				}
				return refusal
			})
			if err != nil {
				t.Fatal(err)
			}
			wantProbes := 1
			if mode == "missing" {
				wantProbes = 0
			}
			if probes != wantProbes {
				t.Errorf("probes=%d, want %d", probes, wantProbes)
			}
			var raw string
			var archived int
			if err := f.core.Store.DB.QueryRow(`SELECT first_input FROM sessions WHERE id=?`, sid).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM machine_rejected_inputs WHERE session_id=?`, sid).Scan(&archived); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "shared":
				if refusal != nil || raw == "" || archived != 0 {
					t.Fatalf("shared input: refusal=%v raw=%q archived=%d", refusal, raw, archived)
				}
			case "unknown":
				if !errors.Is(refusal, ErrForbidden) || raw != "" || archived != 1 {
					t.Fatalf("unknown evidence: refusal=%v raw=%q archived=%d", refusal, raw, archived)
				}
			default:
				if !errors.Is(refusal, ErrMachineUnchecked) || raw == "" || archived != 0 {
					t.Fatalf("missing/mismatched evidence: refusal=%v raw=%q archived=%d", refusal, raw, archived)
				}
			}
		})
	}
}
