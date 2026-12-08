package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"sync"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/store"
)

func effortOwner(c *Core, owner string) control.WorkerEffortPreferences {
	return c.As(control.Caller{Principal: control.Principal(owner), Scopes: []string{"s", "off"}, May: control.OpRead | control.OpTrust, Via: "dashboard"}).(control.WorkerEffortPreferences)
}
func effortUnstarted(f *fixture, scopes map[string]Scope, owner string) *Core {
	return &Core{Store: f.core.Store, Machine: f.core.Machine, Scopes: maps.Clone(scopes), Owners: f.core.Owners, People: people.New(nil, owner, nil), Workspaces: f.core.Workspaces, Runner: f.runner, Agent: f.core.Agent, Log: f.core.Log}
}
func effortRestart(f *fixture, scopes map[string]Scope, owner string) *Core {
	c := effortUnstarted(f, scopes, owner)
	c.ObserveWorkerEffort(context.Background())
	return c
}
func saveEffort(t *testing.T, c *Core) control.WorkerEffort {
	t.Helper()
	a := effortOwner(c, "owner")
	p, err := a.WorkerEffort(t.Context(), "s")
	if err != nil {
		t.Fatal(err)
	}
	p, err = a.SetWorkerEffort(t.Context(), "s", p.Version, "high")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// The same A-B-A history differs only in whether B's source write commits.
func TestWorkerEffortRecordedAndUnrecordedStartupReturn(t *testing.T) {
	for _, change := range []string{"model", "effort", "agent", "client", "owner", "removed"} {
		for _, recorded := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/recorded=%t", change, recorded), func(t *testing.T) {
				f := newFixture(t, fakeOwner{})
				saved := saveEffort(t, f.core)
				if _, err := f.owner.Start(t.Context(), control.StartRequest{Key: "effort-recovery", Scope: "s", Thread: "effort-recovery", Input: control.Input{Text: "synthetic effort recovery"}}); err != nil {
					t.Fatal(err)
				}
				before := f.runner.Calls()
				if !recorded {
					if _, err := f.core.Store.DB.Exec(`CREATE TRIGGER fail_effort_witness BEFORE UPDATE ON dashboard_worker_effort_sources BEGIN SELECT RAISE(ABORT, 'synthetic witness failure'); END`); err != nil {
						t.Fatal(err)
					}
				}
				changed := maps.Clone(f.core.Scopes)
				sc := changed["s"]
				owner := "owner"
				switch change {
				case "model":
					sc.Model = "different-model"
				case "effort":
					sc.Effort = "low"
				case "agent":
					sc.Agent = "different-agent"
				case "client":
					sc.Owner = "different-client"
				case "owner":
					owner = "different-owner"
				}
				changed["s"] = sc
				if change == "removed" {
					delete(changed, "s")
				}
				b := effortRestart(f, changed, owner)
				if b.workerEffortSources.failed == recorded {
					t.Fatal("unexpected source observation result")
				}
				if err := b.Recover(t.Context()); err != nil {
					t.Fatal("optional witness stopped ordinary recovery", err)
				}
				expected := before + "; start synthetic effort recovery"
				if change == "removed" {
					expected = before
				} // Existing recovery cannot launch a removed scope.
				if after := f.runner.Calls(); after != expected {
					t.Fatal("pending work was not recovered", before, after)
				}
				if !recorded {
					if change != "removed" {
						if p, err := effortOwner(b, owner).WorkerEffort(t.Context(), "s"); err == nil || p.Version != "" {
							t.Fatal("failed startup exposed editor", p, err)
						}
					}
					if _, err := f.core.Store.DB.Exec(`DROP TRIGGER fail_effort_witness`); err != nil {
						t.Fatal(err)
					}
				}
				a := effortOwner(effortRestart(f, f.core.Scopes, "owner"), "owner")
				actual, err := a.WorkerEffort(t.Context(), "s")
				if err != nil {
					t.Fatal(err)
				}
				if recorded {
					if actual.Effort != "" || actual.Version == saved.Version {
						t.Fatal("recorded source return revived effort/version", actual)
					}
					if _, err := a.SetWorkerEffort(t.Context(), "s", saved.Version, "max"); !errors.Is(err, control.ErrPreferenceConflict) {
						t.Fatal("stale writer accepted", err)
					}
				} else if actual != saved {
					t.Fatal("unrecorded startup lost healthy persisted effort/version", saved, actual)
				}
			})
		}
	}
}

func TestWorkerEffortHealthyDatabaseReopen(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	saved := saveEffort(t, f.core)
	if err := f.core.Store.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(t.Context(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f.core.Store = st
	actual, err := effortOwner(effortRestart(f, f.core.Scopes, "owner"), "owner").WorkerEffort(t.Context(), "s")
	if err != nil || actual != saved {
		t.Fatal("healthy reopen lost effort/version", actual, err)
	}
}

func TestWorkerEffortSupersededAndUninitializedCoresRefuse(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	saved := saveEffort(t, f.core)
	old := effortUnstarted(f, f.core.Scopes, "owner")
	changed := maps.Clone(f.core.Scopes)
	sc := changed["s"]
	sc.Model = "changed"
	changed["s"] = sc
	b := effortRestart(f, changed, "owner")
	for _, c := range []*Core{old, f.core} {
		if _, err := effortOwner(c, "owner").SetWorkerEffort(t.Context(), "s", saved.Version, "max"); err == nil {
			t.Fatal("old Core reclaimed generation")
		}
	}
	current := effortRestart(f, f.core.Scopes, "owner")
	if _, err := effortOwner(current, "owner").WorkerEffort(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	if _, err := effortOwner(b, "owner").WorkerEffort(t.Context(), "s"); !errors.Is(err, control.ErrPreferenceConflict) {
		t.Fatal("intermediate Core reclaimed source", err)
	}
}

func TestWorkerEffortFailedSaveCannotUndoObservation(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(fmt.Sprint(cancelled), func(t *testing.T) {
			f := newFixture(t, fakeOwner{})
			saved := saveEffort(t, f.core)
			sc := f.core.Scopes["s"]
			sc.Model = "changed"
			f.core.Scopes["s"] = sc
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if cancelled {
				cancel()
			}
			if _, err := effortOwner(f.core, "owner").SetWorkerEffort(ctx, "s", saved.Version, "invalid"); err == nil {
				t.Fatal("invalid save accepted")
			}
			sc.Model = "m-default"
			f.core.Scopes["s"] = sc
			actual, err := effortOwner(f.core, "owner").WorkerEffort(t.Context(), "s")
			if err != nil || actual.Effort != "" || actual.Version == saved.Version {
				t.Fatal("failed save rolled back source history", actual, err)
			}
		})
	}
}

func TestWorkerEffortConcurrentInitialization(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	c := effortUnstarted(f, f.core.Scopes, "owner")
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			c.ObserveWorkerEffort(t.Context())
			if _, err := effortOwner(c, "owner").WorkerEffort(t.Context(), "s"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

func TestWorkerEffortValueFailureDoesNotEraseObservation(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	saved := saveEffort(t, f.core)
	if _, err := f.core.Store.DB.Exec(`ALTER TABLE dashboard_worker_effort RENAME TO unavailable_effort_value`); err != nil {
		t.Fatal(err)
	}
	changed := maps.Clone(f.core.Scopes)
	sc := changed["s"]
	sc.Model = "changed"
	changed["s"] = sc
	b := effortRestart(f, changed, "owner")
	if _, err := effortOwner(b, "owner").WorkerEffort(t.Context(), "s"); err == nil {
		t.Fatal("unavailable value store reported success")
	}
	if err := b.Recover(t.Context()); err != nil {
		t.Fatal("optional value failure stopped recovery", err)
	}
	if _, err := f.core.Store.DB.Exec(`ALTER TABLE unavailable_effort_value RENAME TO dashboard_worker_effort`); err != nil {
		t.Fatal(err)
	}
	actual, err := effortOwner(effortRestart(f, f.core.Scopes, "owner"), "owner").WorkerEffort(t.Context(), "s")
	if err != nil || actual.Effort != "" || actual.Version == saved.Version {
		t.Fatal("value failure erased committed source history", actual, err)
	}
}

func TestWorkerEffortFailedCoreNeverRetriesObservation(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	saveEffort(t, f.core)
	if _, err := f.core.Store.DB.Exec(`CREATE TRIGGER fail_effort_source BEFORE UPDATE ON dashboard_worker_effort_sources BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END`); err != nil {
		t.Fatal(err)
	}
	changed := maps.Clone(f.core.Scopes)
	sc := changed["s"]
	sc.Model = "changed"
	changed["s"] = sc
	b := effortRestart(f, changed, "owner")
	if !b.workerEffortSources.failed {
		t.Fatal("observation unexpectedly succeeded")
	}
	_, startErr := b.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all}).Start(t.Context(), control.StartRequest{Key: "failed-observer-start", Scope: "s", Thread: "failed-observer-start"})
	if !errors.Is(startErr, errWorkerEffortUnavailable) {
		t.Fatal("failed observer silently bypassed preference refusal", startErr)
	}
	if _, err := f.core.Store.DB.Exec(`DROP TRIGGER fail_effort_source`); err != nil {
		t.Fatal(err)
	}
	current := effortRestart(f, f.core.Scopes, "owner")
	b.ObserveWorkerEffort(t.Context())
	if _, err := effortOwner(b, "owner").WorkerEffort(t.Context(), "s"); err == nil {
		t.Fatal("failed older Core re-acquired source authority")
	}
	if _, err := effortOwner(current, "owner").WorkerEffort(t.Context(), "s"); err != nil {
		t.Fatal("failed older Core disturbed current source", err)
	}
}

func TestWorkerEffortUninitializedEmbeddingKeepsOrdinaryStart(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	saveEffort(t, f.core)
	c := effortUnstarted(f, f.core.Scopes, "owner")
	if _, err := effortOwner(c, "owner").WorkerEffort(t.Context(), "s"); err == nil {
		t.Fatal("uninitialized embedding exposed preference editor")
	}
	a := c.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all})
	id, err := a.Start(t.Context(), control.StartRequest{Key: "uninitialized-default", Scope: "s", Thread: "uninitialized-default"})
	if err != nil {
		t.Fatal("optional feature disabled legacy ordinary Start", err)
	}
	sid, _, err := c.current(t.Context(), c.Store.DB, id)
	if err != nil {
		t.Fatal(err)
	}
	var effort string
	if err := c.Store.DB.QueryRow(`SELECT effort FROM sessions WHERE id=?`, sid).Scan(&effort); err != nil || effort != "e-default" {
		t.Fatal("uninitialized embedding used unverified stored preference", effort, err)
	}
}

type cancelEffortSourceQuery struct {
	tx     *store.Tx
	cancel context.CancelFunc
}

func (q cancelEffortSourceQuery) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	q.cancel()
	return q.tx.QueryRowContext(ctx, query, args...)
}
func TestWorkerEffortCanceledValueReadDoesNotDisableCore(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	saved := saveEffort(t, f.core)
	source, err := f.core.workerEffortSource(t.Context(), "s")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err = f.core.Store.Update(ctx, func(tx *store.Tx) error {
		_, _, err := f.core.readWorkerEffort(ctx, cancelEffortSourceQuery{tx, cancel}, "s", source)
		return err
	})
	f.core.workerEffortReadError(err)
	if !errors.Is(err, context.Canceled) {
		t.Fatal("canceled value read lost cancellation", err)
	}
	actual, err := effortOwner(f.core, "owner").WorkerEffort(t.Context(), "s")
	if err != nil || actual != saved {
		t.Fatal("canceled request disabled healthy preference source", actual, err)
	}
}
