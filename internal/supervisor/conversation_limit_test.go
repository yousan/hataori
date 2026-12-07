package supervisor

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

type limitClock struct{ at }

func (limitClock) After(time.Duration) <-chan time.Time { return make(chan time.Time, 1) }

func TestConversationStopBeforeScopeReaderStoresIt(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Idle, control.Idle)
	exec(t, c, `INSERT INTO supervisor_wakes (scope, pos) VALUES ('c1', 0)`,
		`INSERT INTO events (pos, scope, thread, thread_id, time, kind, data)
		 VALUES (20, 'c1', '', 8, 0, 'turn_ended', '{"outcome":"failure","reason":"limit"}')`)
	r := newWaking(&Waker{Core: c, Scope: "c1", target: older, Clock: limitClock{at(besideNow)}, Log: c.Log})
	pending := &wake{key: "unsent", text: "retained", to: 19}
	r.sending = pending
	for range 2 {
		if err := r.attempt(ctx); err != nil {
			t.Fatal(err)
		}
		if !r.stopped() || r.stopAt == nil || r.sending != pending {
			t.Fatal("unread scope failure lost its barrier, retry timer or unsent wake")
		}
		// Even if its short timer fires before the owner stores the row,
		// the home must retain another timer and refuse its unsent wake.
		r.stopAt = nil
	}
	exec(t, c, `INSERT INTO supervisor_stops (scope, thread, pos, until, known, active) VALUES ('c1', 8, 20, 0, 0, 0)`)
	r.sending = nil
	if err := r.attempt(ctx); err != nil || r.stopped() {
		t.Fatalf("completed scope stop still holds: %v", err)
	}
}

func TestConversationStopRefreshPreservesPendingWakeAndOwner(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Idle, control.Idle)
	until := besideNow.Add(time.Hour)
	exec(t, c, fmt.Sprintf(`INSERT INTO supervisor_stops (scope, thread, pos, until, known, active) VALUES ('c1', 5, 20, %d, 1, 1)`, until.UnixMilli()))
	notices := 0
	tell := func(context.Context, control.ThreadID, string, string) error { notices++; return nil }
	owner := newWaking(&Waker{Core: c, Scope: "c1", Clock: at(besideNow), Log: c.Log, Tell: tell})
	if err := owner.loadStop(ctx); err != nil {
		t.Fatal(err)
	}
	for _, home := range []control.ThreadID{older, newer} {
		r := newWaking(&Waker{Core: c, Scope: "c1", target: home, Clock: at(besideNow), Log: c.Log, Tell: tell})
		pending := &wake{key: "immutable-key", text: "immutable-body", to: 19}
		r.sending = pending
		r.pos, r.read = 10, 19
		r.ended[worker] = turnEnd(19, worker)
		// No cached stop: attempt must read the scope owner before any
		// receipt, preparation or send changes this pending delivery.
		if err := r.attempt(ctx); err != nil {
			t.Fatal(err)
		}
		if !r.stop.Equal(until) || r.sending != pending || r.pos != 10 || r.ended[worker].Pos != 19 {
			t.Fatalf("home %d did not retain its pending wake under the scope stop", home)
		}
		// An old home timer cannot end a newer window owned by the scope.
		later := until.Add(time.Hour)
		exec(t, c, fmt.Sprintf(`UPDATE supervisor_stops SET pos=21, until=%d WHERE scope='c1'`, later.UnixMilli()))
		if err := r.endStop(ctx); err != nil {
			t.Fatal(err)
		}
		var active int
		if err := c.Store.DB.QueryRow(`SELECT active FROM supervisor_stops WHERE scope='c1'`).Scan(&active); err != nil {
			t.Fatal(err)
		}
		if active != 1 || !r.stop.Equal(later) || r.sending != pending {
			t.Fatal("home cleared the owner's newer stop or pending wake")
		}
		exec(t, c, fmt.Sprintf(`UPDATE supervisor_stops SET until=%d WHERE scope='c1'`, until.UnixMilli()))
	}
	if notices != 1 {
		t.Fatalf("notice callbacks=%d; only the owner may post", notices)
	}
	other := newWaking(&Waker{Core: c, Scope: "other", target: older, Clock: at(besideNow), Log: c.Log, Tell: tell})
	if err := other.loadStop(ctx); err != nil || other.stopped() {
		t.Fatalf("another scope stopped: %v", err)
	}
	exec(t, c, `UPDATE supervisor_stops SET active=0 WHERE scope='c1'`)
	home := newWaking(&Waker{Core: c, Scope: "c1", target: older, Clock: at(besideNow), Log: c.Log, Tell: tell})
	home.stop = until
	if err := home.attempt(ctx); err != nil || home.stopped() {
		t.Fatalf("home did not observe owner's release: %v", err)
	}
}

func TestConversationStopReadFailureRefusesWake(t *testing.T) {
	c := remindStore(t)
	r := newWaking(&Waker{Core: c, Scope: "c1", target: older, Clock: at(besideNow), Log: c.Log})
	pending := &wake{key: "retained", text: "retained"}
	r.sending = pending
	if err := c.Store.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.attempt(context.Background()); err == nil || r.sending != pending {
		t.Fatalf("uncertain stop did not refuse with evidence retained: %v", err)
	}
}
