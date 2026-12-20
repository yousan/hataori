package core

import (
	"context"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

func (r *fakeRunner) ShutAsleep(ctx context.Context, sid int64, also ...func(*store.Tx) error) error {
	return r.Shut(ctx, sid, ByCommand, also...)
}

func TestCloseAsleepEligibility(t *testing.T) {
	for _, tc := range []struct {
		name, sql string
		age       time.Duration
		closed    bool
	}{
		{"disabled", "", 0, false},
		{"old worker", "", time.Hour, true},
		{"too young", "", 3 * time.Hour, false},
		{"exact age", "", 2 * time.Hour, false},
		{"running", `UPDATE sessions SET state='running'; UPDATE threads SET state='running'`, time.Hour, false},
		{"open request", `INSERT INTO requests(session_id,request,handle,state,opened_at) VALUES(1,'r','r','open',0)`, time.Hour, false},
		{"supervisor", `UPDATE threads SET kind='supervisor'`, time.Hour, false},
		{"confined", `UPDATE threads SET confined=1`, time.Hour, false},
		{"taken in", `UPDATE threads SET foreign_workspace=1`, time.Hour, false},
		{"held remote send", `INSERT INTO machine_held_actions(thread_id,session_id,run,turn,request,kind,key,data,state,created_at) VALUES(1,1,'run',0,'','send','held','{}','pending',0)`, time.Hour, false},
		{"dispatching remote send", `INSERT INTO machine_held_actions(thread_id,session_id,run,turn,request,kind,key,data,state,created_at) VALUES(1,1,'run',0,'','send','held','{}','dispatching',0)`, time.Hour, false},
		{"pending input", `INSERT INTO pending_inputs(session_id,data) VALUES(1,'{}')`, time.Hour, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, fakeOwner{})
			now := time.Now().Truncate(time.Millisecond)
			f.core.Machine.Now = func() time.Time { return now }
			id, _ := f.asleep(t, "old")
			// The fake runner records delivery but does not consume its row.
			if _, err := f.core.Store.DB.Exec(`DELETE FROM pending_inputs`); err != nil {
				t.Fatal(err)
			}
			now = now.Add(2 * time.Hour)
			probes := 0
			f.core.Runner = raceAgeRunner{Runner: f.runner, before: func() { probes++ }}
			if tc.sql != "" {
				if _, err := f.core.Store.DB.Exec(tc.sql); err != nil {
					t.Fatal(err)
				}
			}
			n, err := f.core.CloseAsleep(context.Background(), tc.age)
			if err != nil {
				t.Fatal(err)
			}
			if (n == 1) != tc.closed {
				var pending, turns, requests int
				f.core.Store.DB.QueryRow(`SELECT count(*) FROM pending_inputs`).Scan(&pending)
				f.core.Store.DB.QueryRow(`SELECT count(*) FROM turns WHERE ended_at IS NULL`).Scan(&turns)
				f.core.Store.DB.QueryRow(`SELECT count(*) FROM requests WHERE state='open'`).Scan(&requests)
				t.Fatalf("closed %d, want closed=%v; state=%s pending=%d turns=%d requests=%d", n, tc.closed, f.threadState(t, id), pending, turns, requests)
			}
			wantProbes := 0
			if tc.closed {
				wantProbes = 1
			}
			if probes != wantProbes {
				t.Fatalf("host probes=%d, want %d", probes, wantProbes)
			}
			if tc.closed {
				if f.threadState(t, id) != control.Closed {
					t.Fatal("not closed")
				}
				ev := f.eventsOf(t, id, session.KindState)
				if last := ev[len(ev)-1]; last["to"] != "closed" || last["reason"] != ByCommand {
					t.Fatalf("close event: %v", last)
				}
				var marker bool
				if err := f.core.Store.DB.QueryRow(`SELECT closed_by_age FROM threads WHERE id=?`, id).Scan(&marker); err != nil || !marker {
					t.Fatalf("marker=%v: %v", marker, err)
				}
			}
		})
	}
}

type raceAgeRunner struct {
	Runner
	before func()
}

func (r raceAgeRunner) ShutAsleep(ctx context.Context, sid int64, also ...func(*store.Tx) error) error {
	r.before()
	return r.Shut(ctx, sid, ByCommand, also...)
}

func TestCloseAsleepRechecksBeforeCommitting(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	now := time.Now().Truncate(time.Millisecond)
	f.core.Machine.Now = func() time.Time { return now }
	id, _ := f.asleep(t, "old")
	// The fake runner records delivery but does not consume its row.
	if _, err := f.core.Store.DB.Exec(`DELETE FROM pending_inputs`); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Hour)
	f.core.Runner = raceAgeRunner{Runner: f.runner, before: func() {
		if _, err := f.core.Store.DB.Exec(`UPDATE sessions SET updated_at=?`, now.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}}
	if n, err := f.core.CloseAsleep(context.Background(), time.Hour); err != nil || n != 0 {
		t.Fatalf("closed=%d, err=%v", n, err)
	}
	if f.threadState(t, id) != control.Asleep {
		t.Fatal("closed after fresh activity")
	}
}

func TestExplicitCloseTakesOverAnAgeClosure(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	id, _ := f.asleep(t, "age")
	owner := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: closer})
	if err := owner.CloseThread(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if _, err := f.core.Store.DB.Exec(`UPDATE threads SET closed_by_age=1 WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	if err := owner.CloseThread(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	var automatic bool
	if err := f.core.Store.DB.QueryRow(`SELECT closed_by_age FROM threads WHERE id=?`, id).Scan(&automatic); err != nil || automatic {
		t.Fatalf("age=%v, err=%v", automatic, err)
	}
}

type onRemove struct{ apply func() }

func (r onRemove) Remove(context.Context, string) (string, error) {
	r.apply()
	return "trash/fixture", nil
}

func TestRemovalPassRechecksAnAgeClosedThreadAfterReopen(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	now := time.Now().Truncate(time.Millisecond)
	f.core.Machine.Now = func() time.Time { return now }
	owner := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: closer})
	first, _ := f.idle(t, "first")
	second, sid := f.idle(t, "second")
	for _, id := range []control.ThreadID{first, second} {
		if err := owner.CloseThread(context.Background(), id); err != nil {
			t.Fatal(err)
		}
	}
	now = now.Add(2 * time.Hour)
	calls := 0
	f.core.Remover = onRemove{apply: func() {
		calls++
		if calls != 1 {
			return
		}
		// The second candidate is reopened and closes again while the first
		// workspace's proof runs. Its new closed-age budget must start afresh.
		for _, kind := range []session.InputKind{session.Reopen, session.Close} {
			if err := f.core.Machine.Apply(context.Background(), sid, session.Input{Kind: kind, Reason: ByCommand}); err != nil {
				t.Fatal(err)
			}
		}
	}}
	if n, err := f.core.RemoveClosed(context.Background(), time.Hour); err != nil || n != 1 || calls != 1 {
		t.Fatalf("removed=%d calls=%d err=%v", n, calls, err)
	}
	if f.threadState(t, second) != control.Closed {
		t.Fatal("freshly closed candidate was removed")
	}
}
