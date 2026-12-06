package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/store"
)

func TestChannelNameObservationLockWaitIsBounded(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	other, err := sql.Open("sqlite", filepath.Join(f.root, store.File))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	conn, err := other.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	start := time.Now()
	f.core.ObserveChannelNames(t.Context())
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("optional observation delayed startup for %v", elapsed)
	}
	if _, err := channelNameOwner(f.core, "owner").ChannelName(t.Context(), "s"); err == nil {
		t.Fatal("failed observation returned an editor")
	}
	if _, err := conn.ExecContext(t.Context(), "ROLLBACK"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.core.Store.DB.ExecContext(t.Context(), "CREATE TABLE synthetic_after_lock (value TEXT)"); err != nil {
		t.Fatal("optional observation left ordinary storage unavailable", err)
	}
}

func channelNameReopen(t *testing.T, f *fixture) {
	t.Helper()
	if err := f.core.Store.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(t.Context(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f.core.Store = st
	f.runner.machine.Store = st
}

func TestChannelNameDatabaseRestartPersistenceAndRetirement(t *testing.T) {
	for _, change := range []string{"unchanged", "name", "owner", "removed"} {
		t.Run(change, func(t *testing.T) {
			f := newFixture(t, fakeOwner{})
			scopes := maps.Clone(f.core.Scopes)
			saved := saveChannelName(t, f.core)
			channelNameReopen(t, f)
			changed := maps.Clone(scopes)
			owner := "owner"
			switch change {
			case "name":
				sc := changed["s"]
				sc.Name = "Intermediate name"
				changed["s"] = sc
			case "owner":
				owner = "intermediate-owner"
			case "removed":
				delete(changed, "s")
			}
			channelNameRestart(f, changed, owner).ObserveChannelNames(t.Context())
			channelNameReopen(t, f)
			a := channelNameRestart(f, scopes, "owner")
			a.ObserveChannelNames(t.Context())
			api := channelNameOwner(a, "owner")
			actual, err := api.ChannelName(t.Context(), "s")
			if err != nil {
				t.Fatal(err)
			}
			if change == "unchanged" {
				if actual.Name != saved.Name || actual.Version != saved.Version {
					t.Fatal("healthy unchanged restart lost saved label", actual)
				}
			} else {
				if actual.Name != "" || actual.Version == saved.Version {
					t.Fatal("database restart revived override", actual)
				}
				if _, err := api.SetChannelName(t.Context(), "s", saved.Version, "stale"); !errors.Is(err, control.ErrSettingConflict) {
					t.Fatal("database restart accepted stale writer", err)
				}
			}
		})
	}
}

func TestChannelNameFailedSaveStillObservesSource(t *testing.T) {
	for _, failure := range []string{"invalid", "canceled"} {
		t.Run(failure, func(t *testing.T) {
			f := newFixture(t, fakeOwner{})
			saved := saveChannelName(t, f.core)
			scopes := maps.Clone(f.core.Scopes)
			changed := maps.Clone(scopes)
			sc := changed["s"]
			sc.Name = "Intermediate name"
			changed["s"] = sc
			b := channelNameRestart(f, scopes, "owner")
			b.Scopes = changed // exercise post-startup observation before a failed save
			ctx := t.Context()
			name := "invalid\nname"
			want := control.ErrSettingInvalid
			if failure == "canceled" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
				name, want = "canceled write", context.Canceled
			}
			if _, err := channelNameOwner(b, "owner").SetChannelName(ctx, "s", saved.Version, name); !errors.Is(err, want) {
				t.Fatal("failed save returned unexpected result", err)
			}
			if _, err := channelNameOwner(b, "owner").ChannelName(t.Context(), "s"); err != nil {
				t.Fatal("request failure disabled healthy optional store", err)
			}
			actual, err := channelNameOwner(channelNameRestart(f, scopes, "owner"), "owner").ChannelName(t.Context(), "s")
			if err != nil || actual.Name != "" || actual.Version == saved.Version {
				t.Fatal("failed save erased source observation", actual, err)
			}
			if _, err := channelNameOwner(b, "owner").ChannelName(t.Context(), "s"); !errors.Is(err, control.ErrSettingConflict) {
				t.Fatal("intermediate Core reclaimed a newer generation", err)
			}
		})
	}
}

// A restart uses a fresh Core, not a copy of its locks or optional state. The
// fixture shares only its synthetic database and fake worker infrastructure.
func channelNameUnstarted(f *fixture, scopes map[string]Scope, owner string) *Core {
	return &Core{Store: f.core.Store, Machine: f.core.Machine, Scopes: maps.Clone(scopes),
		Owners: f.core.Owners, People: people.New(nil, owner, nil), Workspaces: f.core.Workspaces,
		Runner: f.runner, Agent: f.core.Agent, Log: f.core.Log}
}

func channelNameRestart(f *fixture, scopes map[string]Scope, owner string) *Core {
	c := channelNameUnstarted(f, scopes, owner)
	c.ObserveChannelNames(context.Background())
	return c
}

func TestChannelNameUnstartedOldCoreCannotObserveOverNewCore(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	saveChannelName(t, f.core)
	changed := maps.Clone(f.core.Scopes)
	sc := changed["s"]
	sc.Name = "Unstarted older source"
	changed["s"] = sc
	b := channelNameUnstarted(f, changed, "owner")
	a := channelNameRestart(f, f.core.Scopes, "owner")
	a.ObserveChannelNames(t.Context())
	before, err := channelNameOwner(a, "owner").ChannelName(t.Context(), "s")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := channelNameOwner(b, "owner").SetChannelName(t.Context(), "s", before.Version, "unstarted stale write"); err == nil {
		t.Fatal("unstarted older Core wrote through a request")
	}
	if _, err := channelNameOwner(b, "owner").ChannelName(t.Context(), "s"); err == nil {
		t.Fatal("unstarted older Core acquired observation authority through a request")
	}
	after, err := channelNameOwner(a, "owner").ChannelName(t.Context(), "s")
	if err != nil || after != before {
		t.Fatal("unstarted older Core overwrote the newer observation", after, err)
	}
}

func TestChannelNameFailedRotationDoesNotReviveSameCore(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	saved := saveChannelName(t, f.core)
	scopes := maps.Clone(f.core.Scopes)
	sc := f.core.Scopes["s"]
	sc.Name = "Unrecorded intermediate source"
	f.core.Scopes["s"] = sc
	if _, err := f.core.Store.DB.Exec(`ALTER TABLE dashboard_channel_name_sources RENAME TO unavailable_label_fixture`); err != nil {
		t.Fatal(err)
	}
	api := channelNameOwner(f.core, "owner")
	if _, err := api.ChannelName(t.Context(), "s"); err == nil {
		t.Fatal("failed source rotation returned a label")
	}
	if _, err := f.core.Store.DB.Exec(`ALTER TABLE unavailable_label_fixture RENAME TO dashboard_channel_name_sources`); err != nil {
		t.Fatal(err)
	}
	f.core.Scopes = scopes
	if _, err := api.ChannelName(t.Context(), "s"); err == nil {
		t.Fatal("failed source rotation revived the cached A label")
	}
	if _, err := api.SetChannelName(t.Context(), "s", saved.Version, "stale write"); err == nil {
		t.Fatal("failed source rotation accepted a cached A version")
	}
}

func channelNameOwner(c *Core, owner string) control.ChannelNameSettings {
	return c.As(control.Caller{Principal: control.Principal(owner), Scopes: []string{"s", "off"},
		May: control.OpRead | control.OpTrust, Via: "dashboard"}).(control.ChannelNameSettings)
}

func saveChannelName(t *testing.T, c *Core) control.ChannelName {
	t.Helper()
	c.ObserveChannelNames(t.Context())
	a := channelNameOwner(c, "owner")
	current, err := a.ChannelName(t.Context(), "s")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := a.SetChannelName(t.Context(), "s", current.Version, "Synthetic garden")
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

func TestChannelNameObservedSourceReturn(t *testing.T) {
	for _, change := range []string{"name", "client", "owner"} {
		t.Run(change, func(t *testing.T) {
			f := newFixture(t, fakeOwner{})
			scopes := maps.Clone(f.core.Scopes)
			saved := saveChannelName(t, f.core)
			sc := f.core.Scopes["s"]
			owner := "owner"
			switch change {
			case "name":
				sc.Name = "Changed configured name"
			case "client":
				sc.Owner = "different-client"
			case "owner":
				owner = "different-owner"
				f.core.People = people.New(nil, owner, nil)
			}
			f.core.Scopes["s"] = sc
			if current, err := channelNameOwner(f.core, owner).ChannelName(t.Context(), "s"); err != nil || current.Name != "" {
				t.Fatal("changed source was not observed", current, err)
			}
			f.core.Scopes = scopes
			f.core.People = people.New(nil, "owner", nil)
			a := channelNameOwner(f.core, "owner")
			actual, err := a.ChannelName(t.Context(), "s")
			if err != nil || actual.Name != "" || actual.Version == saved.Version {
				t.Fatal("observed source return revived override/version", actual, err)
			}
			if _, err := a.SetChannelName(t.Context(), "s", saved.Version, "stale overwrite"); !errors.Is(err, control.ErrSettingConflict) {
				t.Fatal("source-return stale writer accepted", err)
			}
		})
	}
}

func TestChannelNameRestartDoesNotReviveObservedSource(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	scopes := maps.Clone(f.core.Scopes)
	saved := saveChannelName(t, f.core)
	changed := maps.Clone(scopes)
	sc := changed["s"]
	sc.Name = "Intermediate configured name"
	changed["s"] = sc
	b := channelNameRestart(f, changed, "owner")
	if _, err := channelNameOwner(b, "owner").ChannelName(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	a := channelNameOwner(channelNameRestart(f, scopes, "owner"), "owner")
	actual, err := a.ChannelName(t.Context(), "s")
	if err != nil || actual.Name != "" || actual.Version == saved.Version {
		t.Fatal("restart revived override", actual, err)
	}
}

func TestChannelNameOldCoreCannotReobserveAfterNewSource(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	saved := saveChannelName(t, f.core)
	changed := maps.Clone(f.core.Scopes)
	sc := changed["s"]
	sc.Name = "New source"
	changed["s"] = sc
	b := channelNameOwner(channelNameRestart(f, changed, "owner"), "owner")
	if _, err := b.ChannelName(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	a := channelNameOwner(f.core, "owner")
	if _, err := a.ChannelName(t.Context(), "s"); !errors.Is(err, control.ErrSettingConflict) {
		t.Fatal("old Core read/re-observed old source", err)
	}
	if _, err := a.SetChannelName(t.Context(), "s", saved.Version, "stale overwrite"); !errors.Is(err, control.ErrSettingConflict) {
		t.Fatal("old Core wrote", err)
	}
	returned := channelNameOwner(channelNameRestart(f, f.core.Scopes, "owner"), "owner")
	if _, err := returned.ChannelName(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.ChannelName(t.Context(), "s"); !errors.Is(err, control.ErrSettingConflict) {
		t.Fatal("old Core reclaimed the returned source", err)
	}
	if _, err := b.ChannelName(t.Context(), "s"); !errors.Is(err, control.ErrSettingConflict) {
		t.Fatal("intermediate Core reclaimed the returned source", err)
	}
}

func TestChannelNameConcurrentInitialization(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	api := channelNameOwner(f.core, "owner")
	var wg sync.WaitGroup
	versions := make(chan string, 8)
	for range 8 {
		wg.Go(func() {
			f.core.ObserveChannelNames(t.Context())
			value, err := api.ChannelName(t.Context(), "s")
			if err != nil {
				t.Error(err)
			}
			versions <- value.Version
		})
	}
	wg.Wait()
	close(versions)
	version := ""
	for actual := range versions {
		if actual == "" || (version != "" && actual != version) {
			t.Fatal("concurrent initialization changed the generation", version, actual)
		}
		version = actual
	}
}

func TestChannelNameStaleSaveCommitsSourceObservation(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	saved := saveChannelName(t, f.core)
	scopes := maps.Clone(f.core.Scopes)
	changed := maps.Clone(scopes)
	sc := changed["s"]
	sc.Name = "New source"
	changed["s"] = sc
	bCore := channelNameRestart(f, scopes, "owner")
	bCore.Scopes = changed
	b := channelNameOwner(bCore, "owner")
	if _, err := b.SetChannelName(context.Background(), "s", saved.Version, "stale overwrite"); !errors.Is(err, control.ErrSettingConflict) {
		t.Fatal("stale accepted", err)
	}
	actual, err := channelNameOwner(channelNameRestart(f, scopes, "owner"), "owner").ChannelName(t.Context(), "s")
	if err != nil || actual.Name != "" || actual.Version == saved.Version {
		t.Fatal("stale-save rollback erased observation", actual, err)
	}
}

func TestChannelNameStartupObservesWithoutReadingLabels(t *testing.T) {
	for _, change := range []string{"name", "owner", "removed"} {
		t.Run(change, func(t *testing.T) {
			f := newFixture(t, fakeOwner{})
			scopes := maps.Clone(f.core.Scopes)
			saved := saveChannelName(t, f.core)
			changed := maps.Clone(scopes)
			owner := "owner"
			switch change {
			case "name":
				sc := changed["s"]
				sc.Name = "Intermediate name"
				changed["s"] = sc
			case "owner":
				owner = "intermediate-owner"
			case "removed":
				delete(changed, "s")
			}
			b := channelNameRestart(f, changed, owner)
			b.ObserveChannelNames(t.Context()) // no owner API request in this lifetime
			a := channelNameRestart(f, scopes, "owner")
			a.ObserveChannelNames(t.Context())
			actual, err := channelNameOwner(a, "owner").ChannelName(t.Context(), "s")
			if err != nil || actual.Name != "" || actual.Version == saved.Version {
				t.Fatal("unread intermediate source revived override", actual, err)
			}
		})
	}
}

func TestChannelNameStoreFailureKeepsOrdinaryRecovery(t *testing.T) {
	for _, table := range []string{"dashboard_channel_names", "dashboard_channel_name_sources"} {
		t.Run(table, func(t *testing.T) {
			f := newFixture(t, fakeOwner{})
			scopes := maps.Clone(f.core.Scopes)
			saved := saveChannelName(t, f.core)
			if _, err := f.owner.Start(t.Context(), control.StartRequest{Key: "synthetic-pending", Scope: "s", Thread: "synthetic-pending", Input: control.Input{Text: "synthetic pending"}}); err != nil {
				t.Fatal(err)
			}
			before := f.runner.Calls()
			if _, err := f.core.Store.DB.Exec(`ALTER TABLE ` + table + ` RENAME TO unavailable_label_fixture`); err != nil {
				t.Fatal(err)
			}
			changed := maps.Clone(scopes)
			sc := changed["s"]
			sc.Name = "Changed configured fallback"
			changed["s"] = sc
			b := channelNameRestart(f, changed, "owner")
			b.ObserveChannelNames(t.Context())
			if err := b.Recover(t.Context()); err != nil {
				t.Fatal("optional store failure stopped recovery", err)
			}
			if after := f.runner.Calls(); after != before+"; start synthetic pending" {
				t.Fatal("pending ordinary work was not recovered", before, after)
			}
			api := channelNameOwner(b, "owner")
			if value, err := api.ChannelName(t.Context(), "s"); err == nil || value.Version != "" {
				t.Fatal("unavailable store returned usable editor", value, err)
			}
			if _, err := api.SetChannelName(t.Context(), "s", saved.Version, "stale"); err == nil {
				t.Fatal("unavailable store accepted stale write")
			}
			if _, err := f.core.Store.DB.Exec(`ALTER TABLE unavailable_label_fixture RENAME TO ` + table); err != nil {
				t.Fatal(err)
			}
			if table == "dashboard_channel_names" {
				// A failed value-table read cannot roll back B's independent journal.
				a := channelNameRestart(f, scopes, "owner")
				a.ObserveChannelNames(t.Context())
				actual, err := channelNameOwner(a, "owner").ChannelName(t.Context(), "s")
				if err != nil || actual.Name != "" || actual.Version == saved.Version {
					t.Fatal("value-store failure erased observation", actual, err)
				}
			}
		})
	}
}

// Option (a): only successfully recorded intermediate starts retire a label.
// The same A-B-A history differs only in whether B's observation can commit.
func TestChannelNameRecordedAndUnrecordedStartupReturn(t *testing.T) {
	for _, change := range []string{"name", "owner"} {
		for _, recorded := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/recorded=%t", change, recorded), func(t *testing.T) {
				f := newFixture(t, fakeOwner{})
				saved := saveChannelName(t, f.core)
				if _, err := f.owner.Start(t.Context(), control.StartRequest{Key: "optional-witness", Scope: "s", Thread: "optional-witness", Input: control.Input{Text: "synthetic witness recovery"}}); err != nil {
					t.Fatal(err)
				}
				before := f.runner.Calls()
				if !recorded {
					// Fail the source write while leaving reads and worker tables usable.
					if _, err := f.core.Store.DB.Exec(`CREATE TRIGGER fail_source_witness BEFORE UPDATE ON dashboard_channel_name_sources BEGIN SELECT RAISE(ABORT, 'synthetic witness failure'); END`); err != nil {
						t.Fatal(err)
					}
				}
				changed := maps.Clone(f.core.Scopes)
				owner := "owner"
				if change == "name" {
					sc := changed["s"]
					sc.Name = "Intermediate configured name"
					changed["s"] = sc
				} else {
					owner = "intermediate-owner"
				}
				b := channelNameRestart(f, changed, owner)
				if b.channelNames.failed == recorded {
					t.Fatal("unexpected intermediate observation result")
				}
				if err := b.Recover(t.Context()); err != nil {
					t.Fatal("optional witness failure stopped ordinary recovery", err)
				}
				if after := f.runner.Calls(); after != before+"; start synthetic witness recovery" {
					t.Fatal("ordinary pending work was not recovered", before, after)
				}
				if !recorded {
					if value, err := channelNameOwner(b, owner).ChannelName(t.Context(), "s"); err == nil || value.Version != "" {
						t.Fatal("failed observation exposed an editor", value, err)
					}
					if _, err := f.core.Store.DB.Exec(`DROP TRIGGER fail_source_witness`); err != nil {
						t.Fatal(err)
					}
				}
				a := channelNameOwner(channelNameRestart(f, f.core.Scopes, "owner"), "owner")
				actual, err := a.ChannelName(t.Context(), "s")
				if err != nil {
					t.Fatal(err)
				}
				if recorded {
					if actual.Name != "" || actual.Version == saved.Version {
						t.Fatal("recorded intermediate startup revived label/version", actual)
					}
					if _, err := a.SetChannelName(t.Context(), "s", saved.Version, "stale"); !errors.Is(err, control.ErrSettingConflict) {
						t.Fatal("recorded intermediate startup accepted stale writer", err)
					}
				} else if actual != saved {
					t.Fatal("unrecorded intermediate startup must permit the unchanged saved label/version", saved, actual)
				}
			})
		}
	}
}

func TestChannelNameLostJournalRowDoesNotReuseGeneration(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	saved := saveChannelName(t, f.core)
	if _, err := f.core.Store.DB.Exec(`DELETE FROM dashboard_channel_name_sources WHERE scope='s'`); err != nil {
		t.Fatal(err)
	}
	if _, err := channelNameOwner(f.core, "owner").SetChannelName(t.Context(), "s", saved.Version, "old writer"); !errors.Is(err, control.ErrSettingConflict) {
		t.Fatal("old writer recreated journal", err)
	}
	a := channelNameRestart(f, f.core.Scopes, "owner")
	a.ObserveChannelNames(t.Context())
	actual, err := channelNameOwner(a, "owner").ChannelName(t.Context(), "s")
	if err != nil || actual.Name != "" || actual.Version == saved.Version {
		t.Fatal("recreated journal reused version", actual, err)
	}
}

func TestChannelNameFailedOldCoreCannotRetryOverNewCore(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	saveChannelName(t, f.core)
	changed := maps.Clone(f.core.Scopes)
	sc := changed["s"]
	sc.Name = "Older failed intermediate source"
	changed["s"] = sc
	if _, err := f.core.Store.DB.Exec(`ALTER TABLE dashboard_channel_name_sources RENAME TO unavailable_label_fixture`); err != nil {
		t.Fatal(err)
	}
	b := channelNameRestart(f, changed, "owner")
	b.ObserveChannelNames(t.Context())
	if _, err := f.core.Store.DB.Exec(`ALTER TABLE unavailable_label_fixture RENAME TO dashboard_channel_name_sources`); err != nil {
		t.Fatal(err)
	}
	newer := channelNameOwner(channelNameRestart(f, f.core.Scopes, "owner"), "owner")
	before, err := newer.ChannelName(t.Context(), "s")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := channelNameOwner(b, "owner").ChannelName(t.Context(), "s"); err == nil {
		t.Fatal("older failed Core reacquired authority through retry")
	}
	after, err := newer.ChannelName(t.Context(), "s")
	if err != nil || after != before {
		t.Fatal("older failed retry overwrote the newer observation", after, err)
	}
}
