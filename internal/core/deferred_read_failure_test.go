package core

import (
	"context"
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/store"
)

// A failed read in the recheck before the receiver's first attempt decides
// nothing: no failure is recorded, the frozen record stays handoff, and the
// next poll's recheck passes once the read works again.
func TestDeferredBeforeAbsentReadFailureKeepsHandoff(t *testing.T) {
	for name, c := range map[string]struct{ table, column string }{
		"marks":    {"conversation_marks", "source"}, // authorityTx's issuer marks (ProposeOutside)
		"issuer":   {"threads", "confined"},          // authorityTx reads the issuer first
		"target":   {"workspaces", "thread_id"},      // only targetTx reads the workspace
		"question": {"requests", "state"},            // targetTx's open-question count
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			x, n, _ := acceptedDeferred(t)
			input := x.freeze(t)
			check := func() error {
				var denied error
				err := x.core.Store.Update(ctx, func(tx *store.Tx) error {
					denied = x.d.BeforeAbsentTx(ctx, tx, x.sid, input)
					return denied
				})
				if denied != nil {
					return denied
				}
				return err
			}
			renameColumn(t, x, c.table, c.column, c.column+"_unreadable")
			if e := check(); !IsReadFailure(e) || errors.Is(e, ErrForbidden) {
				t.Fatalf("failed read was not kept undecided: %v", e)
			}
			if s := deferredState(t, x, n); s != "handoff" {
				t.Fatalf("failed read changed the frozen record to %s", s)
			}
			renameColumn(t, x, c.table, c.column+"_unreadable", c.column)
			if e := check(); e != nil {
				t.Fatalf("recovered read did not pass the unchanged authority: %v", e)
			}
			if s := deferredState(t, x, n); s != "handoff" {
				t.Fatalf("recovery changed the frozen record to %s", s)
			}
		})
	}
}
