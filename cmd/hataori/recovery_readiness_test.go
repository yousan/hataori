package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/placement"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/wire"
)

type recoveryBarrierWorkspace struct {
	core.Workspaces
	entered chan struct{}
	exited  chan struct{}
}

func (w *recoveryBarrierWorkspace) Make(ctx context.Context, _ control.ThreadID, _ string, _ func(core.Placement) error) (string, error) {
	close(w.entered)
	defer close(w.exited)
	<-ctx.Done()
	return "", ctx.Err()
}

func TestRecoveryWorkspaceDoesNotBlockDaemonReadiness(t *testing.T) {
	for _, placementMode := range []bool{false, true} {
		name := "implicit-local"
		if placementMode {
			name = "placement"
		}
		t.Run(name, func(t *testing.T) {
			r := newChatRoot(t, func(cfg map[string]any) {
				if placementMode {
					cfg["machines"] = []map[string]any{{"key": "local", "max_resident": 2}}
				}
			})
			w := &recoveryBarrierWorkspace{entered: make(chan struct{}), exited: make(chan struct{})}
			seeded := make(chan error, 1)
			coreHook = func(c *core.Core) {
				w.Workspaces = c.Workspaces
				c.Workspaces = w
				if c.Placement != nil {
					c.Placement.Observe = func(context.Context, string, string) (placement.Observation, error) {
						now := time.Now()
						return placement.Observation{Ready: true, Reconciled: true, Known: true, Installed: true, LoggedIn: true, At: now, HealthAt: now, ValidFor: time.Minute, Memory: 1024, Disk: 2048}, nil
					}
				}
				principal := c.People.Owner()
				raw, _ := json.Marshal(core.FirstInput{AcceptedOperation: control.OpStart, Principal: control.Principal(principal), Key: "recover", Text: "recover"})
				err := c.Store.Update(context.Background(), func(tx *store.Tx) error {
					if _, err := tx.Exec(`INSERT INTO threads(id,scope,key,repo,started_by,state,created_at,updated_at,machine) VALUES(1,'c1','recover','slow',?,'creating',1,1,'local')`, principal); err != nil {
						return err
					}
					if _, err := tx.Exec(`INSERT INTO sessions(id,thread_id,agent,state,first_input,launch,created_at,updated_at) VALUES(1,1,'fake','creating',?,1,1,1)`, string(raw)); err != nil {
						return err
					}
					_, err := tx.Exec(`INSERT INTO machine_reservations(thread_id,machine,agent,operation,created_at) VALUES(1,'local','fake','recover-placement',1)`)
					return err
				})
				seeded <- err
			}
			t.Cleanup(func() { coreHook = nil })
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			var log syncBuffer
			go func() { done <- daemon(ctx, r.root, &log) }()
			t.Cleanup(func() {
				cancel()
				select {
				case err := <-done:
					if err != nil {
						t.Errorf("daemon shutdown: %v\n%s", err, log.String())
					}
				case <-time.After(10 * time.Second):
					t.Error("daemon did not join recovery on shutdown")
				}
			})
			select {
			case err := <-seeded:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("daemon did not initialize its core", log.String())
			}
			select {
			case <-w.entered:
			case <-time.After(5 * time.Second):
				t.Fatal("recovery did not enter workspace preparation", log.String())
			}
			ready := make(chan error, 1)
			go func() {
				client, err := wire.Dial(r.root)
				if err == nil {
					defer client.Close()
					readCtx, readCancel := context.WithTimeout(ctx, 3*time.Second)
					defer readCancel()
					_, err = client.Scopes(readCtx)
				}
				ready <- err
			}()
			select {
			case err := <-ready:
				if err != nil {
					t.Fatal("control request failed during recovery workspace preparation", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("control socket blocked behind recovery workspace preparation")
			}
			eventually(t, "chat frontend during blocked recovery", 3*time.Second, r.driver.Connected)
			select {
			case <-w.exited:
				t.Fatal("workspace barrier ended before readiness")
			default:
			}
			cancel()
			select {
			case <-w.exited:
			case <-time.After(3 * time.Second):
				t.Fatal("recovery workspace did not observe shutdown cancellation")
			}
		})
	}
}
