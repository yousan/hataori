package chat

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// Preserve the real machine/transaction close semantics while faking I/O.
type blockedCloseRunner struct {
	*starts
	machine *session.Machine
	stopped []int64
}

func (r *blockedCloseRunner) Shut(ctx context.Context, sid int64, reason string, also ...func(*store.Tx) error) error {
	err := r.machine.Store.Update(ctx, func(tx *store.Tx) error {
		for _, f := range also {
			if err := f(tx); err != nil {
				return err
			}
		}
		return r.machine.ApplyTx(ctx, tx, sid, session.Input{Kind: session.Close, Reason: reason})
	})
	if err == nil {
		r.stopped = append(r.stopped, sid)
	}
	return err
}

func TestBlockedCloseButtonCannotCloseReplacement(t *testing.T) {
	for _, capability := range []bool{true, false} {
		for _, state := range []control.State{control.Failed, control.Idle} {
			t.Run(fmt.Sprintf("%s/capability=%v", state, capability), func(t *testing.T) {
				ctx := context.Background()
				f := newFront(t, workspaces{})
				r := &blockedCloseRunner{starts: f.runner, machine: f.core.Machine}
				f.core.Runner = r
				id, _ := f.started(t)
				old := r.all()[0].Session
				if err := f.core.Machine.Apply(ctx, old, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 1, Kind: agent.SessionEnded, Reason: agent.BlockedAtStart, Trust: []string{".agent/settings.json"}}}); err != nil {
					t.Fatal(err)
				}
				a := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpRead | control.OpStart})
				d, err := a.Thread(ctx, id, 0, 0)
				if err != nil {
					t.Fatal(err)
				}
				var replacement int64
				var events int
				// The presser's API is obtained after failureAt has read A's event
				// stream through CaughtUp. A competing caller replaces A at that exact
				// boundary, before the button reaches either old or guarded close.
				f.fe.API = func(caller control.Caller) control.API {
					if caller.May.Has(control.OpClose) {
						if err := a.StartWithoutSettings(ctx, id, old); err != nil {
							t.Fatal(err)
						}
						replacement = r.all()[1].Session
						input := session.Input{Kind: session.StartTimeout}
						if state == control.Idle {
							input = session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 1, Kind: agent.SessionReady}}
						}
						if err := f.core.Machine.Apply(ctx, replacement, input); err != nil {
							t.Fatal(err)
						}
						if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM events`).Scan(&events); err != nil {
							t.Fatal(err)
						}
					}
					if !capability {
						return struct{ control.API }{f.core.As(caller)}
					}
					return f.core.As(caller)
				}
				f.fe.Choice(surface.Selection{Ref: surface.MessageRef{Conv: f.conv(id), ID: "blocked"}, Author: fake.Webhook(hook), Token: fmt.Sprintf("trust:%d#%d:close", id, d.FailedStart.Event)})
				afterDetail, err := a.Thread(ctx, id, 0, 0)
				if err != nil {
					t.Fatal(err)
				}
				var after int
				if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM events`).Scan(&after); err != nil {
					t.Fatal(err)
				}
				if replacement == 0 || afterDetail.State != state || len(r.stopped) != 0 || after != events || !strings.Contains(strings.Join(f.log.lines(), "\n"), "the session is not blocked by these files any more") {
					t.Fatalf("A=%d B=%d: state=%s stops=%v events=%d -> %d log=%v", old, replacement, afterDetail.State, r.stopped, events, after, f.log.lines())
				}
			})
		}
	}
}
