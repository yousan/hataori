package supervisor

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/store"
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

type releaseTimer struct {
	ch  chan time.Time
	due time.Time
}

type releaseClock struct {
	at
	timers map[<-chan time.Time]releaseTimer
}

func (c *releaseClock) After(d time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	c.timers[ch] = releaseTimer{ch, c.Now().Add(d)}
	return ch
}

func (c *releaseClock) fire(t *testing.T, ch <-chan time.Time) {
	t.Helper()
	timer, ok := c.timers[ch]
	if !ok {
		t.Fatal("pending wake has no scheduled retry")
	}
	if timer.due.After(c.Now()) {
		c.at = at(timer.due)
	}
	timer.ch <- c.Now()
	<-ch
	delete(c.timers, ch)
}

type releaseGate struct {
	hold  bool
	calls int
	clock *releaseClock
}

func (g *releaseGate) Admit(_ context.Context, _ string, ends []Ended) ([]Ended, time.Time, error) {
	g.calls++
	if g.hold {
		return nil, g.clock.Now().Add(time.Minute), nil
	}
	return ends, time.Time{}, nil
}

// The owner handles the release before the home sees that same event. No
// subsequent event or restart is available to rescue a lost retry timer.
func TestConversationOwnerFirstReleaseSchedulesPendingWake(t *testing.T) {
	for _, mode := range []string{"folded", "own completion", "quiet", "gate", "existing gate", "retry", "newer stop", "accepted"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			c := remindStore(t)
			c.People = people.New(nil, "owner", nil)
			c.Scopes = map[string]core.Scope{"c1": {Enabled: true}}
			beside(t, c, control.Idle, control.Idle, control.Idle)
			if err := Begin(ctx, c, "c1"); err != nil {
				t.Fatal(err)
			}
			exec(t, c, `INSERT INTO thread_homes(thread,after,home) VALUES(2,0,1)`,
				fmt.Sprintf(`INSERT INTO supervisor_stops(scope,thread,pos,until,known,active) VALUES('c1',8,10,%d,1,1)`, besideNow.Add(time.Hour).UnixMilli()))
			clock := &releaseClock{at: at(besideNow), timers: map[<-chan time.Time]releaseTimer{}}
			gate := &releaseGate{clock: clock}
			r := newWaking(&Waker{Core: c, Scope: "c1", target: older, Clock: clock, Log: c.Log, Quiet: time.Minute, Gates: []Gate{gate}})
			if err := r.load(ctx); err != nil {
				t.Fatal(err)
			}
			r.caught = true
			sends := 0
			accept := func(key string) error {
				return c.Store.Update(ctx, func(tx *store.Tx) error {
					if _, err := tx.Accept(ctx, "send:c1\x00"+key, []byte(`{"thread":1}`)); err != nil {
						return err
					}
					_, err := tx.ExecContext(ctx, `INSERT INTO events(scope,thread,thread_id,time,kind,data) VALUES('c1','',1,0,'turn_started',?)`, fmt.Sprintf(`{"key":%q,"session":1,"turn":1,"by":"caller"}`, key))
					return err
				})
			}
			r.api = wakeSendAPI{API: c.As(control.Caller{Principal: "owner", Scopes: []string{"c1"}, May: control.OpRead}), send: func(_ context.Context, id control.ThreadID, key string) error {
				if id != older {
					t.Fatalf("wake sent to %d", id)
				}
				sends++
				return accept(key)
			}}
			if err := r.event(ctx, turnEnd(20, worker)); err != nil {
				t.Fatal(err)
			}
			// Drive exactly the quiet branch of run: it expires during the stop.
			clock.fire(t, r.quiet)
			r.quiet = nil
			if err := r.attempt(ctx); err != nil {
				t.Fatal(err)
			}
			if !r.stopped() || r.stopAt == nil || r.held || len(r.ended) != 1 {
				t.Fatal("did not reproduce the stopped pending home")
			}
			var prior <-chan time.Time
			switch mode {
			case "quiet":
				r.quiet = clock.After(time.Minute)
				prior = r.quiet
			case "gate":
				gate.hold = true
			case "existing gate":
				r.until = clock.Now().Add(time.Minute)
				r.hold()
				prior = r.later
			case "retry":
				r.retry = clock.After(time.Minute)
				prior = r.retry
			case "accepted":
				r.sending = &wake{key: "accepted-before-stop", text: "retained", to: 20}
				if err := r.store(ctx); err != nil {
					t.Fatal(err)
				}
				if err := accept(r.sending.key); err != nil {
					t.Fatal(err)
				}
			}
			owner := newWaking(&Waker{Core: c, Scope: "c1", Clock: clock, Log: c.Log})
			release := turnEnd(30, newer)
			if mode == "own completion" {
				release.Thread = older
			}
			if err := owner.limited(ctx, release); err != nil {
				t.Fatal(err)
			}
			if err := r.event(ctx, release); err != nil {
				t.Fatal(err)
			}
			if r.stopped() || r.stopAt != nil || sends != 0 {
				t.Fatal("release bypassed scheduling")
			}
			if mode == "existing gate" {
				if r.later != prior || r.quiet != nil || r.until.IsZero() {
					t.Fatal("release bypassed the existing gate hold")
				}
				clock.fire(t, r.later)
				r.later = nil
				if r.hold() {
					t.Fatal("gate timer fired before the hold ended")
				}
				r.until = time.Time{}
			} else if mode == "retry" {
				if r.retry != prior || r.quiet != nil {
					t.Fatal("release bypassed the existing retry")
				}
				clock.fire(t, r.retry)
				r.retry = nil
			} else {
				if mode == "quiet" && r.quiet != prior {
					t.Fatal("release replaced the pending quiet period")
				}
				clock.fire(t, r.quiet)
				r.quiet = nil
			}
			if mode == "newer stop" {
				exec(t, c, fmt.Sprintf(`UPDATE supervisor_stops SET active=1,pos=40,until=%d WHERE scope='c1'`, clock.Now().Add(time.Hour).UnixMilli()))
			}
			if err := r.attempt(ctx); err != nil {
				t.Fatal(err)
			}
			if mode == "newer stop" {
				var active int
				if err := c.Store.DB.QueryRow(`SELECT active FROM supervisor_stops WHERE scope='c1'`).Scan(&active); err != nil {
					t.Fatal(err)
				}
				if active != 1 || !r.stopped() || r.stopAt == nil || sends != 0 || len(r.ended) != 1 {
					t.Fatal("scheduled wake bypassed newer owner stop")
				}
				return
			}
			if mode == "gate" {
				if sends != 0 || r.later == nil || len(r.ended) != 1 || gate.calls != 1 {
					t.Fatal("release bypassed normal gate admission")
				}
				gate.hold = false
				clock.fire(t, r.later)
				r.later = nil
				r.until = time.Time{}
				if err := r.attempt(ctx); err != nil {
					t.Fatal(err)
				}
			}
			want := 1
			if mode == "accepted" {
				want = 0
			}
			if sends != want || r.sending != nil || !r.empty() {
				t.Fatalf("sends=%d want=%d, pending=%+v ended=%v", sends, want, r.sending, r.ended)
			}
			if err := r.attempt(ctx); err != nil {
				t.Fatal(err)
			}
			if sends != want {
				t.Fatal("released wake was delivered twice")
			}
		})
	}
}
