package core

import (
	"context"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// A queued or proposed record whose stored data no longer decodes can never
// be dispatched. One dispatch pass refuses it with a recorded reason, closes
// its open proposal, and so stops blocking later deferred instructions to the
// same target.
func TestDeferredDispatchRefusesUndecodableOpenRecord(t *testing.T) {
	for _, propose := range []bool{false, true} {
		name := "queued"
		if propose {
			name = "proposed"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			x := newDeferredFixture(t)
			x.caller.Propose = propose
			x.reconstruct()
			r := x.queue(t)
			if r.State != name {
				t.Fatalf("queued record is %s, want %s", r.State, name)
			}
			if _, e := x.core.Store.DB.Exec(`UPDATE deferred_sends SET data='{' WHERE id=?`, r.Number); e != nil {
				t.Fatal(e)
			}
			x.idle(t)
			x.d.DispatchOnce(ctx)
			var state, reason string
			if e := x.core.Store.DB.QueryRow(`SELECT state,reason FROM deferred_sends WHERE id=?`, r.Number).Scan(&state, &reason); e != nil {
				t.Fatal(e)
			}
			if state != "refused" || reason != undecodableDeferredReason {
				t.Fatalf("undecodable %s record after one dispatch: state %q, reason %q", name, state, reason)
			}
			if propose {
				var proposal string
				if e := x.core.Store.DB.QueryRow(`SELECT state FROM proposals WHERE id=?`, r.Proposal).Scan(&proposal); e != nil {
					t.Fatal(e)
				}
				if proposal == "open" {
					t.Fatal("the refused record's proposal is still open")
				}
			}
			next, e := x.api().DeferredSend(ctx, control.DeferredSendRequest{Action: "queue", Target: x.target, Key: "next-key", Text: "next deferred instruction"})
			if e != nil {
				t.Fatalf("a new deferred instruction to the same target: %v", e)
			}
			if next.Number == r.Number || next.State != name {
				t.Fatalf("new deferred instruction: %+v", next)
			}
		})
	}
}
