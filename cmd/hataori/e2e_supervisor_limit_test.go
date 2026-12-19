package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/supervisor"
	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
	"github.com/yousan/hataori/internal/wire"
)

// limitPosts returns the posts in the supervisor's thread that say its
// agent's usage limit was reached: the waker's notice, and the chat's line
// of a failed turn.
func (wt *wakeTest) limitPosts(sv control.ThreadInfo) []string {
	var out []string
	conv := surface.Conversation{Channel: sv.Links[0].Channel, Thread: sv.Links[0].Thread}
	for _, c := range wt.r.driver.Calls(conv) {
		if c.Op == fakesurface.OpPost && strings.Contains(c.Message.Text, "usage limit") {
			out = append(out, c.Message.Text)
		}
	}
	return out
}

// noTurn fails unless thread sv still has n turns after a few seconds, which
// a wake that should not happen would take to start a turn.
func (wt *wakeTest) noTurn(t *testing.T, sv control.ThreadID, n int, when string) {
	t.Helper()
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if got := wt.turns(t, sv); got != n {
			t.Fatalf("%d supervisor turns %s, want %d", got, when, n)
		}
	}
}

// After a supervisor's turn failed for its agent's usage limit, the events
// of five worker turns before the window's reported reset start no
// supervisor turn and post nothing more than one notice, which names the
// reset; nor does a person's message in its thread start a turn. The first
// wake after the reset gives all of it: the five turn ends, folded as
// usual, and the person's message (#1422).
func TestSupervisorLimitWaitsForTheReset(t *testing.T) {
	wt := newWakeTest(t)
	stop, owner, sv := wt.start(t)
	defer stop()
	conv := surface.Conversation{Channel: sv.Links[0].Channel, Thread: sv.Links[0].Thread}

	reset := wakeBase.Add(5 * time.Hour)
	sendAndRead(t, owner, sv.ID, "limit", fmt.Sprintf("limits 0 300 five_hour:300:40:%d seven_day:10080:100:%d\nfail limit",
		wakeBase.Add(2*time.Hour).Unix(), reset.Unix()))
	wt.read(t, wt.ended(t, sv.ID, 2))
	turns, wakes := wt.turns(t, sv.ID), len(wt.wakes(t, sv.ID))

	var workers []control.ThreadID
	for i := range 5 {
		id, pos := wt.worker(t, owner, "c1", fmt.Sprintf("w%d", i), fmt.Sprintf("reply event %d", i))
		workers = append(workers, id)
		wt.read(t, pos)
		wt.clock().advance(30 * time.Second) // past the quiet period
	}
	wt.clock().advance(2 * time.Minute)
	wt.noTurn(t, sv.ID, turns, "after five events before the reset")
	posts := wt.limitPosts(sv)
	want := "The supervisor's agent reached its usage limit. It is not woken until " + reset.Format("2006-01-02 15:04 MST") +
		", when its usage window resets."
	if len(posts) != 1 || !strings.HasPrefix(posts[0], want) {
		t.Fatalf("the posts of the usage limit in the supervisor's thread: %q, want one that begins %q", posts, want)
	}

	wt.r.driver.Inject(conv, fakesurface.Person(e2eOwner), "reply held hello")
	held := func() (n int) {
		wt.db.QueryRow(`SELECT count(*) FROM supervisor_held WHERE scope = 'c1'`).Scan(&n)
		return n
	}
	eventually(t, "the person's message to be kept or to start a turn", 10*time.Second, func() bool {
		return held() == 1 || wt.turns(t, sv.ID) != turns
	})
	wt.noTurn(t, sv.ID, turns, "after a person's message before the reset")
	if posts := wt.limitPosts(sv); len(posts) != 1 {
		t.Fatalf("the posts of the usage limit after a person's message: %q, want 1", posts)
	}

	wt.until(t, reset.Add(-time.Minute))
	wt.noTurn(t, sv.ID, turns, "a minute before the reset")
	wt.until(t, reset)
	got := wt.woken(t, owner, sv.ID, wakes+1)[wakes]
	head := "hataori: turns ended in 5 threads of this channel, and 1 message written to you waited for your usage limit to reset.\n"
	if !strings.HasPrefix(got, head) {
		t.Fatalf("the first wake after the reset:\n%s\nwant it to begin %q", got, head)
	}
	for i, id := range workers {
		if !strings.Contains(got, fmt.Sprintf("\nThread %d: reply event %d\nEnded: completed. Background tasks: 0.\nLast output:\n> event %d\n", id, i, i)) {
			t.Errorf("the wake does not give thread %d's turn end:\n%s", id, got)
		}
	}
	if !strings.Contains(got, "\nWritten in your threads while your agent's usage limit stopped you:\n") ||
		!strings.Contains(got, fmt.Sprintf("\nThread %d, by ", sv.ID)) || !strings.Contains(got, "\n> reply held hello\n") {
		t.Errorf("the wake does not give the person's message:\n%s", got)
	}
	if n := wt.turns(t, sv.ID); n != turns+1 {
		t.Errorf("%d supervisor turns after the reset, want %d: one wake", n, turns+1)
	}
	if posts := wt.limitPosts(sv); len(posts) != 1 {
		t.Errorf("the posts of the usage limit in the supervisor's thread: %q, want 1", posts)
	}
	if n := held(); n != 0 {
		t.Errorf("%d messages still kept after the wake that gave them", n)
	}
}

// Without a reported reset the supervisor is not woken for
// supervisor.LimitWait, also across a restart, which posts no second
// notice; then it is.
func TestSupervisorLimitWithoutAResetWaitsTheFixedInterval(t *testing.T) {
	wt := newWakeTest(t)
	stop, owner, sv := wt.start(t)
	at := wt.clock().Now()
	sendAndRead(t, owner, sv.ID, "limit", "fail limit")
	wt.read(t, wt.ended(t, sv.ID, 2))
	turns, wakes := wt.turns(t, sv.ID), len(wt.wakes(t, sv.ID))
	id, pos := wt.worker(t, owner, "c1", "w", "reply event")
	wt.read(t, pos)
	wt.clock().advance(30 * time.Second) // past the quiet period
	time.Sleep(500 * time.Millisecond)
	wt.clock().advance(2 * time.Minute) // and any hold's step
	wt.noTurn(t, sv.ID, turns, "after an event")
	until := at.Add(supervisor.LimitWait)
	var ms int64
	if err := wt.db.QueryRow(`SELECT until FROM supervisor_stops WHERE scope = 'c1'`).Scan(&ms); err != nil {
		t.Fatal(err)
	}
	end := time.UnixMilli(ms)
	if end.Before(until) || end.After(until.Add(time.Minute)) {
		t.Fatalf("stopped until %v, want %v", end, until)
	}
	want := fmt.Sprintf("The supervisor's agent reached its usage limit. It is not woken for 1 hour, until %s: it did not say when its usage window resets.",
		end.In(time.Local).Format("2006-01-02 15:04 MST"))
	if posts := wt.limitPosts(sv); len(posts) != 1 || !strings.HasPrefix(posts[0], want) {
		t.Fatalf("the posts of the usage limit: %q, want one that begins %q", posts, want)
	}
	stop()
	stop, owner, _ = wt.start(t)
	defer stop()
	wt.read(t, pos)
	wt.until(t, end.Add(-time.Minute))
	wt.noTurn(t, sv.ID, turns, "before the end of the wait")
	if posts := wt.limitPosts(sv); len(posts) != 1 {
		t.Fatalf("the posts of the usage limit after a restart: %q, want 1", posts)
	}
	wt.until(t, end.Add(time.Minute))
	got := wt.woken(t, owner, sv.ID, wakes+1)[wakes]
	if !strings.Contains(got, fmt.Sprintf("\nThread %d: reply event\n", id)) {
		t.Fatalf("the wake after the wait does not give the turn end:\n%s", got)
	}
}

// limitHeld makes the supervisor's turn fail for its agent's usage limit,
// keeps a person's message written to it during the stop, and stops the
// daemon as it would stop between ending the stop and storing the wake that
// gives the message: the stop is ended, and no wake carries the message.
// It returns the supervisor's turns and wakes so far.
func (wt *wakeTest) limitHeld(t *testing.T) (turns, wakes int) {
	t.Helper()
	stop, owner, sv := wt.start(t)
	sendAndRead(t, owner, sv.ID, "limit", "fail limit")
	wt.read(t, wt.ended(t, sv.ID, 2))
	turns, wakes = wt.turns(t, sv.ID), len(wt.wakes(t, sv.ID))
	wt.r.driver.Inject(surface.Conversation{Channel: sv.Links[0].Channel, Thread: sv.Links[0].Thread},
		fakesurface.Person(e2eOwner), "reply held hello")
	eventually(t, "the person's message to be kept", 10*time.Second, func() bool { return wt.heldCount() == 1 })
	stop()
	if _, err := wt.r.writableDB(t).Exec(`UPDATE supervisor_stops SET active = 0 WHERE scope = 'c1'`); err != nil {
		t.Fatal(err)
	}
	if n := wt.turns(t, sv.ID); n != turns {
		t.Fatalf("%d supervisor turns during the stop, want %d", n, turns)
	}
	return turns, wakes
}

func (wt *wakeTest) heldCount() (n int) {
	wt.db.QueryRow(`SELECT count(*) FROM supervisor_held WHERE scope = 'c1'`).Scan(&n)
	return n
}

// A person's message kept during a stop that ended before a wake carried
// it is given once by the first wake after a restart, with no event or
// reminder after the restart to make that wake, and no more wakes after it
// (#1422).
func TestSupervisorLimitHeldMessageAfterARestart(t *testing.T) {
	wt := newWakeTest(t)
	turns, wakes := wt.limitHeld(t)

	stop, owner, sv := wt.start(t)
	defer stop()
	got := wt.woken(t, owner, sv.ID, wakes+1)[wakes]
	if !strings.Contains(got, "\nWritten in your threads while your agent's usage limit stopped you:\n") || !strings.Contains(got, "\n> reply held hello\n") {
		t.Fatalf("the wake after the restart does not give the person's message:\n%s", got)
	}
	if n := wt.heldCount(); n != 0 {
		t.Errorf("%d messages still kept after the wake that gave them", n)
	}
	wt.clock().advance(2 * time.Hour)
	wt.noTurn(t, sv.ID, turns+1, "after the wake that gave the person's message")
	if got := wt.wakes(t, sv.ID); len(got) != wakes+1 {
		t.Errorf("%d wakes, want %d: the person's message given once", len(got), wakes+1)
	}
}

// Such a message waits for a gate's hold that holds after the restart, as
// the budget's, which the gate keeps by itself, and is given once when the
// hold ends (#1422).
func TestSupervisorLimitHeldMessageWaitsForAGateAfterARestart(t *testing.T) {
	wt := newWakeTest(t, budget(2, 0, 0))
	turns, wakes := wt.limitHeld(t)

	stop, owner, sv := wt.start(t)
	defer stop()
	wt.noticed(t, sv, 1)
	wt.noTurn(t, sv.ID, turns, "while the budget's hold holds")
	if n := wt.heldCount(); n != 1 {
		t.Fatalf("%d messages kept while the budget's hold holds, want 1", n)
	}
	wt.until(t, wakeBase.Add(time.Hour))
	got := wt.woken(t, owner, sv.ID, wakes+1)[wakes]
	if !strings.Contains(got, "\n> reply held hello\n") {
		t.Fatalf("the wake after the budget's hold does not give the person's message:\n%s", got)
	}
	if n := wt.heldCount(); n != 0 {
		t.Errorf("%d messages still kept after the wake that gave them", n)
	}
	wt.clock().advance(2 * time.Hour)
	wt.noTurn(t, sv.ID, turns+1, "after the wake that gave the person's message")
	if got := wt.wakes(t, sv.ID); len(got) != wakes+1 {
		t.Errorf("%d wakes, want %d: the person's message given once", len(got), wakes+1)
	}
}

// stopEnd returns the end of the supervisor's stop that the waker stored.
func (wt *wakeTest) stopEnd(t *testing.T) time.Time {
	t.Helper()
	var ms int64
	eventually(t, "the waker to store the stop", 10*time.Second, func() bool {
		return wt.db.QueryRow(`SELECT until FROM supervisor_stops WHERE scope = 'c1' AND active = 1`).Scan(&ms) == nil
	})
	return time.UnixMilli(ms)
}

// The daemon stops after storing a wake and before sending it; the
// supervisor's turn fails for its agent's usage limit, and a person writes
// to it, before the waker read that turn end. Neither the person's message
// nor the stored wake, sent again after the restart, starts a turn before
// the stop ends; then one wake gives both, once (#1422).
//
// When the stop's end passed while the daemon was down, which counts from
// the failure, not from when the waker read it, the wake comes at once
// after the restart, and the one notice says that the stop ended (#1422).
func TestSupervisorLimitBeforeTheWakerReadIt(t *testing.T) {
	t.Run("stop", func(t *testing.T) { limitUnread(t, false) })
	t.Run("ended while down", func(t *testing.T) { limitUnread(t, true) })
}

func limitUnread(t *testing.T, down bool) {
	wt := newWakeTest(t)
	stopped := errors.New("stopped here")
	h := func(at string) error {
		if at == "stored" {
			return stopped
		}
		return nil
	}
	wt.hook.Store(&h)
	stop, owner, sv := wt.start(t)
	a, pos := wt.worker(t, owner, "c1", "a", "reply alpha")
	wt.read(t, pos)
	wt.quiet(t)
	eventually(t, "the wake to be stored", 10*time.Second, func() bool {
		var to sql.NullInt64
		return wt.db.QueryRow(`SELECT send_to FROM supervisor_wakes WHERE scope = 'c1'`).Scan(&to) == nil && to.Valid
	})
	wakes := len(wt.wakes(t, sv.ID))
	sendAndRead(t, owner, sv.ID, "limit", "fail limit")
	turns := wt.turns(t, sv.ID)
	wt.r.driver.Inject(surface.Conversation{Channel: sv.Links[0].Channel, Thread: sv.Links[0].Thread},
		fakesurface.Person(e2eOwner), "reply held hello")
	eventually(t, "the person's message to be kept or to start a turn", 10*time.Second, func() bool {
		return wt.heldCount() == 1 || wt.turns(t, sv.ID) != turns
	})
	wt.noTurn(t, sv.ID, turns, "after a person's message before the waker read the failure")
	if down {
		wt.clock().advance(supervisor.LimitWait + time.Minute)
	}
	stop()

	stop, owner, _ = wt.start(t)
	defer stop()
	if !down {
		end := wt.stopEnd(t)
		wt.noTurn(t, sv.ID, turns, "after the restart, before the stop's end")
		if n := wt.heldCount(); n != 1 {
			t.Fatalf("%d messages kept during the stop, want 1", n)
		}
		wt.until(t, end)
	} else {
		wt.quiet(t) // the turn end the dropped wake carried, read again
	}
	got := wt.woken(t, owner, sv.ID, wakes+1)[wakes]
	if !strings.Contains(got, fmt.Sprintf("\nThread %d: reply alpha\n", a)) || !strings.Contains(got, "\n> reply held hello\n") {
		t.Fatalf("the wake after the stop does not give the turn end and the person's message:\n%s", got)
	}
	if n := wt.heldCount(); n != 0 {
		t.Errorf("%d messages still kept after the wake that gave them", n)
	}
	wt.clock().advance(2 * time.Hour)
	wt.noTurn(t, sv.ID, turns+1, "after the wake")
	if got := wt.wakes(t, sv.ID); len(got) != wakes+1 {
		t.Errorf("%d wakes, want %d", len(got), wakes+1)
	}
	want := "The supervisor's agent reached its usage limit. It is not woken "
	if down {
		want = "The supervisor's agent reached its usage limit, and the wait of 1 hour after it, as it did not say when its usage window resets, ended at "
	}
	if posts := wt.limitPosts(sv); len(posts) != 1 || !strings.HasPrefix(posts[0], want) {
		t.Errorf("the posts of the usage limit: %q, want one that begins %q", posts, want)
	}
}

// A turn end that failed for the usage limit before the waker's position,
// which it never reads, as one a version that did not stop for it read,
// stops nothing: a person's message starts a turn (#1422).
func TestSupervisorLimitBeforeTheWakersPositionStopsNothing(t *testing.T) {
	wt := newWakeTest(t)
	stop, owner, sv := wt.start(t)
	sendAndRead(t, owner, sv.ID, "limit", "fail limit")
	pos := wt.ended(t, sv.ID, 2)
	wt.read(t, pos)
	stop()
	// As that version left it: past the failure, with no stop.
	db := wt.r.writableDB(t)
	if _, err := db.Exec(`DELETE FROM supervisor_stops WHERE scope = 'c1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE supervisor_wakes SET pos = ? WHERE scope = 'c1'`, int64(pos)); err != nil {
		t.Fatal(err)
	}

	stop, _, _ = wt.start(t)
	defer stop()
	turns := wt.turns(t, sv.ID)
	wt.r.driver.Inject(surface.Conversation{Channel: sv.Links[0].Channel, Thread: sv.Links[0].Thread},
		fakesurface.Person(e2eOwner), "reply after the upgrade")
	eventually(t, "the person's message to start a turn", 15*time.Second, func() bool { return wt.turns(t, sv.ID) > turns })
	if n := wt.heldCount(); n != 0 {
		t.Errorf("%d messages kept, want none", n)
	}
}

// A person's message with files, written during a stop, keeps the lines of
// its files, as the agent would have been given them (#1422).
func TestSupervisorLimitHeldMessageKeepsItsFiles(t *testing.T) {
	wt := newWakeTest(t)
	stop, owner, sv := wt.start(t)
	defer stop()
	sendAndRead(t, owner, sv.ID, "limit", "fail limit")
	wt.read(t, wt.ended(t, sv.ID, 2))
	end := wt.stopEnd(t)
	turns, wakes := wt.turns(t, sv.ID), len(wt.wakes(t, sv.ID))
	wt.r.driver.InjectWith(surface.Conversation{Channel: sv.Links[0].Channel, Thread: sv.Links[0].Thread},
		fakesurface.Person(e2eOwner), "reply held hello", func(in *surface.Inbound) {
			in.Files = []surface.File{{Name: "input.txt", URL: "https://cdn.example.invalid/input"}}
		})
	eventually(t, "the person's message to be kept", 10*time.Second, func() bool { return wt.heldCount() == 1 })
	wt.noTurn(t, sv.ID, turns, "after a person's message during the stop")
	wt.until(t, end)
	got := wt.woken(t, owner, sv.ID, wakes+1)[wakes]
	if !strings.Contains(got, "\n> reply held hello\n> Attachment \"input.txt\" skipped: ") {
		t.Fatalf("the wake after the stop does not give the person's message with its file's line:\n%s", got)
	}
}

// A plugin veto of an unrelated digest item retains acknowledged human work,
// reports its disposition once, and never silently delivers it on a later wake.
func TestSupervisorLimitPluginStoppedHeldMessage(t *testing.T) {
	for _, crash := range []bool{false, true} {
		name := "committed"
		if crash {
			name = "restart after notice before disposition"
		}
		t.Run(name, func(t *testing.T) {
			wt := newWakeTest(t)
			prev := hooksAt(t, wt.r.root).core
			var current atomic.Pointer[core.Core]
			hooksAt(t, wt.r.root).core = func(c *core.Core) {
				prev(c)
				c.Hooks = stops{"Last output:\n> veto-digest-marker", func() {}}
				current.Store(c)
			}
			posted := make(chan struct{}, 1)
			var interrupted atomic.Bool
			if crash {
				before := hooksAt(t, wt.r.root).waker
				hooksAt(t, wt.r.root).waker = func(w *supervisor.Waker) {
					before(w)
					tell := w.Tell
					w.Tell = func(ctx context.Context, id control.ThreadID, key, text string) error {
						if err := tell(ctx, id, key, text); err != nil {
							return err
						}
						if strings.HasPrefix(key, "hataori-held-stopped-") && interrupted.CompareAndSwap(false, true) {
							posted <- struct{}{}
							return errors.New("test stops after the notice and before the disposition")
						}
						return nil
					}
				}
			}
			stop, owner, sv := wt.start(t)
			sendAndRead(t, owner, sv.ID, "limit", "fail limit")
			wt.read(t, wt.ended(t, sv.ID, 2))
			end := wt.stopEnd(t)
			turns, wakes := wt.turns(t, sv.ID), len(wt.wakes(t, sv.ID))
			in := control.Input{Text: "reply private-held-payload", Files: []control.InputFile{{Name: "private-input.txt", Reason: "fixture attachment unavailable"}}}
			send := func() error {
				return current.Load().As(control.Caller{Principal: "boss", Scopes: []string{"c1"}, May: control.OpSend}).Send(context.Background(), sv.ID, "held-human-key", in, control.Refuse)
			}
			if err := send(); err != nil {
				t.Fatal("held Send was not acknowledged", err)
			}
			if n := wt.heldCount(); n != 1 {
				t.Fatalf("held rows = %d, want 1", n)
			}
			_, pos := wt.worker(t, owner, "c1", "veto-worker", "reply veto-digest-marker")
			wt.read(t, pos)
			wt.until(t, end)
			if crash {
				// Ending the stop may create a quiet timer after the jump.
				// Advance it too while keeping the same real-time deadline.
				tick := time.NewTicker(50 * time.Millisecond)
				deadline := time.NewTimer(15 * time.Second)
				t.Cleanup(tick.Stop)
				t.Cleanup(func() { deadline.Stop() })
			waitNotice:
				for {
					select {
					case <-posted:
						break waitNotice
					case <-tick.C:
						wt.clock().advance(30 * time.Second)
					case <-deadline.C:
						t.Fatal("no disposition notice before the simulated stop")
					}
				}
				tick.Stop()
				deadline.Stop()
				stop()
				var wake sql.NullString
				if err := wt.db.QueryRow(`SELECT wake FROM supervisor_held WHERE scope = 'c1'`).Scan(&wake); err != nil || !wake.Valid {
					t.Fatal("notice committed without retaining the pending wake", wake, err)
				}
				stop, owner, _ = wt.start(t)
			}
			eventually(t, "the held message disposition to commit", 15*time.Second, func() bool {
				if wt.heldCount() == 0 {
					return true // the retention assertion below must fail
				}
				var disposed sql.NullString
				if wt.db.QueryRow(`SELECT stopped FROM supervisor_held WHERE scope = 'c1'`).Scan(&disposed) == nil && disposed.Valid {
					return true
				}
				wt.clock().advance(30 * time.Second) // a quiet timer created after the stop ended
				return false
			})
			// Check retention before reading the new column: on the old head this
			// fails because the acknowledged row was deleted, not for a schema error.
			if n := wt.heldCount(); n != 1 {
				t.Fatalf("plugin veto deleted acknowledged payload: rows = %d, want 1", n)
			}
			type retained struct {
				id, thread, at  int64
				principal, text string
				wake, stopped   sql.NullString
			}
			read := func() retained {
				t.Helper()
				var row retained
				if err := wt.db.QueryRow(`SELECT id, thread, principal, text, at, wake, stopped FROM supervisor_held WHERE scope = 'c1'`).Scan(&row.id, &row.thread, &row.principal, &row.text, &row.at, &row.wake, &row.stopped); err != nil {
					t.Fatal(err)
				}
				return row
			}
			row := read()
			if row.text != in.Text+control.FileLines(in.Files) || row.principal != "boss" || row.thread != int64(sv.ID) || row.at == 0 || row.wake.Valid || !row.stopped.Valid || row.stopped.String == "" {
				t.Fatalf("wrong retained disposition: %+v", row)
			}
			var undisposed int
			if err := wt.db.QueryRow(`SELECT count(*) FROM supervisor_held WHERE scope = 'c1' AND wake IS NULL AND stopped IS NULL`).Scan(&undisposed); err != nil || undisposed != 0 {
				t.Fatal("undisposed count", undisposed, err)
			}
			conv := surface.Conversation{Channel: sv.Links[0].Channel, Thread: sv.Links[0].Thread}
			notices := func() []string {
				var out []string
				for _, c := range wt.r.driver.Calls(conv) {
					if c.Op == fakesurface.OpPost && strings.Contains(c.Message.Text, "a plugin stopped the wake") {
						out = append(out, c.Message.Text)
					}
				}
				return out
			}
			eventually(t, "the disposition notice", 10*time.Second, func() bool { return len(notices()) > 0 })
			checkNotice := func() {
				t.Helper()
				n := notices()
				if len(n) != 1 {
					t.Fatalf("disposition notices = %q, want exactly one", n)
				}
				for _, want := range []string{"1 held message", "By boss at " + time.UnixMilli(row.at).In(wt.clock().Now().Location()).Format("2006-01-02 15:04 MST"), "kept", "will not be given automatically", "write them again"} {
					if !strings.Contains(n[0], want) {
						t.Errorf("notice missing %q: %s", want, n[0])
					}
				}
				for _, secret := range []string{in.Text, "private-input.txt", "veto-digest-marker"} {
					if strings.Contains(n[0], secret) {
						t.Errorf("notice quotes refused content %q", secret)
					}
				}
			}
			checkNotice()
			wt.noTurn(t, sv.ID, turns, "after the plugin veto")
			stop()
			stop, owner, _ = wt.start(t)
			defer stop()
			if err := send(); err != nil {
				t.Fatal("original key replay", err)
			}
			wt.clock().advance(time.Minute)
			wt.noTurn(t, sv.ID, turns, "after restart and original key replay")
			if n := wt.heldCount(); n != 1 || read() != row {
				t.Fatal("restart/key replay changed retained payload", n, read())
			}
			checkNotice()
			_, pos = wt.worker(t, owner, "c1", "later-worker", "reply unrelated-later-output")
			wt.read(t, pos)
			wt.quiet(t)
			got := wt.woken(t, owner, sv.ID, wakes+1)[wakes]
			if !strings.Contains(got, "unrelated-later-output") || strings.Contains(got, "private-held-payload") || strings.Contains(got, "private-input.txt") || strings.Contains(got, "veto-digest-marker") {
				t.Fatalf("later wake reoffered refused content: %s", got)
			}
			if read() != row {
				t.Fatal("later successful wake removed or changed the disposed row")
			}
			wt.noTurn(t, sv.ID, turns+1, "after the later unrelated wake")
			checkNotice()
		})
	}
}

// Retargeting a stored wake preserves its held rows and the identity of a
// disposition already posted in the original, now closed, supervisor thread.
func TestSupervisorLimitPluginStoppedRetargetedHeldMessage(t *testing.T) {
	for _, afterNotice := range []bool{false, true} {
		name, step := "retargeted", "stored"
		if afterNotice {
			name, step = "notice then retarget", "held told"
		}
		t.Run(name, func(t *testing.T) {
			wt := newWakeTest(t)
			prev := hooksAt(t, wt.r.root).core
			var current atomic.Pointer[core.Core]
			hooksAt(t, wt.r.root).core = func(c *core.Core) {
				prev(c)
				c.Hooks = stops{"Last output:\n> retarget-veto-marker", func() {}}
				current.Store(c)
			}
			tellErrors := make(chan error, 2)
			previousWaker := hooksAt(t, wt.r.root).waker
			hooksAt(t, wt.r.root).waker = func(w *supervisor.Waker) {
				previousWaker(w)
				tell := w.Tell
				w.Tell = func(ctx context.Context, id control.ThreadID, key, text string) error {
					err := tell(ctx, id, key, text)
					if err != nil && strings.HasPrefix(key, "hataori-held-stopped-") {
						select {
						case tellErrors <- err:
						default:
						}
					}
					return err
				}
			}
			checkTell := func() {
				t.Helper()
				select {
				case err := <-tellErrors:
					t.Fatalf("STOP: original-thread Tell failed; owner decision required: %v", err)
				default:
				}
			}
			hooked := make(chan struct{}, 1)
			h := func(at string) error {
				if at == step {
					hooked <- struct{}{}
					return errors.New("test stops before held disposition commits")
				}
				return nil
			}
			wt.hook.Store(&h)
			stop, owner, first := wt.start(t)
			sendAndRead(t, owner, first.ID, "limit", "fail limit")
			wt.read(t, wt.ended(t, first.ID, 2))
			end := wt.stopEnd(t)
			firstTurns := wt.turns(t, first.ID)
			in := control.Input{Text: "reply retarget-private-payload", Files: []control.InputFile{{Name: "retarget-private-file.txt", Reason: "fixture attachment unavailable"}}}
			send := func(id control.ThreadID) error {
				return current.Load().As(control.Caller{Principal: "boss", Scopes: []string{"c1"}, May: control.OpSend}).Send(context.Background(), id, "retarget-human-key", in, control.Refuse)
			}
			if err := send(first.ID); err != nil {
				t.Fatal("human Send was not acknowledged", err)
			}
			_, pos := wt.worker(t, owner, "c1", "retarget-worker", "reply retarget-veto-marker")
			wt.read(t, pos)
			wt.until(t, end)
			// The end of the stop may schedule a new quiet timer after the
			// clock jump. Drive that timer too, without extending the wait.
			tick := time.NewTicker(50 * time.Millisecond)
			deadline := time.NewTimer(15 * time.Second)
			t.Cleanup(tick.Stop)
			t.Cleanup(func() { deadline.Stop() })
		waitHook:
			for {
				select {
				case <-hooked:
					break waitHook
				case err := <-tellErrors:
					t.Fatalf("STOP: original-thread Tell failed: %v", err)
				case <-tick.C:
					wt.clock().advance(30 * time.Second)
				case <-deadline.C:
					t.Fatalf("wake never reached %q", step)
				}
			}
			tick.Stop()
			deadline.Stop()
			type retained struct {
				id, thread, at  int64
				principal, text string
				wake, stopped   sql.NullString
			}
			read := func() retained {
				t.Helper()
				var row retained
				if err := wt.db.QueryRow(`SELECT id, thread, principal, text, at, wake, stopped FROM supervisor_held WHERE scope = 'c1'`).Scan(&row.id, &row.thread, &row.principal, &row.text, &row.at, &row.wake, &row.stopped); err != nil {
					t.Fatal("held payload disappeared", err)
				}
				return row
			}
			original := read()
			var oldKey string
			if err := wt.db.QueryRow(`SELECT send_key FROM supervisor_wakes WHERE scope = 'c1'`).Scan(&oldKey); err != nil || original.wake.String != oldKey || original.stopped.Valid {
				t.Fatal("held rows did not bind to the original stored wake", original, oldKey, err)
			}
			if wt.turns(t, first.ID) != firstTurns {
				t.Fatal("vetoed/stored wake started a turn in S1")
			}
			if err := owner.CloseThread(context.Background(), first.ID); err != nil {
				t.Fatal(err)
			}
			stop()
			// Match the existing replacement regression: the new own thread
			// must exist before the restarted waker resolves its target.
			before := func() {
				for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
					var n int
					if wt.db.QueryRow(`SELECT count(*) FROM threads WHERE scope = 'c1' AND confined = 1`).Scan(&n) == nil && n == 2 {
						return
					}
				}
				t.Error("replacement supervisor was not created")
			}
			wt.before.Store(&before)
			stop, owner, second := wt.start(t)
			if second.ID == first.ID {
				t.Fatal("closed supervisor was not replaced")
			}
			eventually(t, "the retargeted wake to finish", 15*time.Second, func() bool {
				checkTell()
				var key sql.NullString
				return wt.db.QueryRow(`SELECT send_key FROM supervisor_wakes WHERE scope = 'c1'`).Scan(&key) == nil && !key.Valid
			})
			conv := surface.Conversation{Channel: first.Links[0].Channel, Thread: first.Links[0].Thread}
			notices := func() []string {
				var out []string
				for _, c := range wt.r.driver.Calls(conv) {
					if c.Op == fakesurface.OpPost && strings.Contains(c.Message.Text, "a plugin stopped the wake") {
						out = append(out, c.Message.Text)
					}
				}
				return out
			}
			eventually(t, "one disposition notice in S1 after retarget", 10*time.Second, func() bool {
				checkTell()
				return len(notices()) > 0
			})
			checkNotice := func() {
				t.Helper()
				got := notices()
				if len(got) != 1 {
					t.Fatalf("retarget duplicated disposition notice: %q", got)
				}
				for _, text := range []string{in.Text, in.Files[0].Name, "retarget-veto-marker"} {
					if strings.Contains(got[0], text) {
						t.Errorf("disposition disclosed %q", text)
					}
				}
				key := fmt.Sprintf("notice:hataori-held-stopped-%d-%d-%d", first.ID, original.id, original.id)
				var n int
				if err := wt.db.QueryRow(`SELECT count(*) FROM chat_notices WHERE message = ?`, key).Scan(&n); err != nil || n != 1 {
					t.Fatal("notice identity did not survive retarget", n, err)
				}
			}
			checkNotice()
			row := read()
			to, _, ok := supervisor.ParseWakeKey(oldKey)
			wantKey := supervisor.WakeKey(second.ID, to, supervisor.WakeOnly(oldKey)...)
			want := original
			want.wake, want.stopped = sql.NullString{}, sql.NullString{String: wantKey, Valid: true}
			if !ok || row != want || row.text != in.Text+control.FileLines(in.Files) {
				t.Fatalf("retarget lost the payload or refused-key disposition: got %+v want %+v", row, want)
			}
			var undisposed int
			if err := wt.db.QueryRow(`SELECT count(*) FROM supervisor_held WHERE scope = 'c1' AND wake IS NULL AND stopped IS NULL`).Scan(&undisposed); err != nil || undisposed != 0 {
				t.Fatal("undisposed rows", undisposed, err)
			}
			// S2 has its initial greeting turn, but no turn from the refused wake.
			wt.noTurn(t, second.ID, 1, "after the retargeted plugin veto")
			if len(wt.wakes(t, second.ID)) != 0 || wt.turns(t, first.ID) != firstTurns {
				t.Fatal("veto started a supervisor turn")
			}
			stop()
			stop, owner, _ = wt.start(t)
			defer stop()
			// Closed S1 retains the ordinary ErrClosed rule; the same scoped
			// key sent to S2 must also be deduplicated, never redelivered.
			if err := send(first.ID); !errors.Is(err, core.ErrClosed) {
				t.Fatal("closed original thread accepted a replay", err)
			}
			if err := send(second.ID); err != nil {
				t.Fatal("original key replay to replacement", err)
			}
			wt.clock().advance(time.Minute)
			wt.noTurn(t, second.ID, 1, "after restart and key replay")
			if wt.heldCount() != 1 || read() != row {
				t.Fatal("restart/key replay changed retained work")
			}
			_, pos = wt.worker(t, owner, "c1", "retarget-later-worker", "reply independent-later-output")
			wt.read(t, pos)
			wt.quiet(t)
			got := wt.woken(t, owner, second.ID, 1)[0]
			if !strings.Contains(got, "independent-later-output") || strings.Contains(got, "retarget-private") || strings.Contains(got, "retarget-veto-marker") {
				t.Fatalf("later wake reoffered vetoed input: %s", got)
			}
			if wt.heldCount() != 1 || read() != row {
				t.Fatal("later success deleted retained work")
			}
			wt.noTurn(t, second.ID, 2, "after the unrelated successful wake")
			checkTell()
			checkNotice()
		})
	}
}

// A conversation waker shares the scope's usage-limit stop, but must never
// consume the own reader's held messages, including while its wake is stored.
func TestSupervisorLimitKeepsHeldMessagesOutOfConversationWakes(t *testing.T) {
	f := newSvTalks(t, "act", budget(0, 0, 0))
	ctx := context.Background()
	talk := f.talk(t, "limit-home")
	var entered, released atomic.Bool
	resume := make(chan struct{})
	unblock := func() {
		if released.CompareAndSwap(false, true) {
			close(resume)
		}
	}
	// Unblock before any daemon cleanup, including one registered by restart.
	defer unblock()
	hook := func(step string) error {
		if step == "stored" {
			var key sql.NullString
			if err := f.wt.db.QueryRow(`SELECT send_key FROM supervisor_wakes WHERE scope = 'c1'`).Scan(&key); err != nil {
				return err
			}
			if key.Valid && entered.CompareAndSwap(false, true) {
				<-resume
			}
		}
		return nil
	}
	f.wt.hook.Store(&hook)
	f.restart(t)
	api, err := wire.DialToken(f.wt.r.root, tokenOf(t, f.wt.r.root, talk))
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()

	sendAndRead(t, f.owner, f.sv.ID, "own-limit", "fail limit")
	f.wt.read(t, f.wt.ended(t, f.sv.ID, 2))
	end := f.wt.stopEnd(t)
	const ownText = "reply held-own-only"
	const conversationText = "reply conversation-person-only"
	if err := f.owner.Send(ctx, f.sv.ID, "held-own-person", control.Input{Text: ownText}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	type heldRow struct {
		id, thread, at  int64
		principal, text string
		wake, stopped   sql.NullString
	}
	readHeld := func() heldRow {
		t.Helper()
		if n := f.wt.heldCount(); n != 1 {
			t.Fatalf("held rows = %d, want the one own-thread message", n)
		}
		var row heldRow
		if err := f.wt.db.QueryRow(`SELECT id, thread, principal, text, at, wake, stopped FROM supervisor_held WHERE scope = 'c1'`).Scan(&row.id, &row.thread, &row.principal, &row.text, &row.at, &row.wake, &row.stopped); err != nil {
			t.Fatal(err)
		}
		return row
	}
	original := readHeld()
	if original.thread != int64(f.sv.ID) || original.text != ownText || original.wake.Valid || original.stopped.Valid {
		t.Fatalf("wrong held message: %+v", original)
	}
	startWorker := func(key string) uint64 {
		t.Helper()
		w, err := api.Start(ctx, control.StartRequest{Scope: "c1", Key: key, Repo: f.wt.repo, Input: control.Input{Text: "reply " + key}})
		if err != nil {
			t.Fatal(err)
		}
		return f.wt.ended(t, w, 1)
	}
	homeWake := func(key string, n int, pos uint64) {
		t.Helper()
		eventually(t, "conversation wake after the scope stop", 15*time.Second, func() bool {
			f.wt.clock().advance(30 * time.Second)
			return len(f.wt.wakes(t, talk)) >= n
		})
		got := f.wt.woken(t, f.owner, talk, n)[n-1]
		if !strings.Contains(got, "> "+key) || strings.Contains(got, ownText) || strings.Contains(got, conversationText) {
			t.Fatalf("conversation wake carried the wrong input: %q", got)
		}
		// Wait for clearsHeld/advance, not just the accepted turn.
		eventually(t, "conversation wake committed", 10*time.Second, func() bool {
			var cursor uint64
			var pending sql.NullString
			return f.wt.db.QueryRow(`SELECT pos, send_key FROM supervisor_conversation_wakes WHERE scope = 'c1' AND thread = ?`, talk).Scan(&cursor, &pending) == nil && cursor >= pos && !pending.Valid
		})
	}
	f.wt.noTurn(t, talk, 1, "while the scope's usage-limit stop is active")
	var active int
	if err := f.wt.db.QueryRow(`SELECT active FROM supervisor_stops WHERE scope = 'c1'`).Scan(&active); err != nil || active != 1 {
		t.Fatalf("conversation wake ended the own stop: active=%d, %v", active, err)
	}
	if got := readHeld(); got != original {
		t.Fatalf("conversation wake changed the held row during the stop: got %+v, want %+v", got, original)
	}
	if f.wt.turns(t, f.sv.ID) != 2 {
		t.Fatal("own thread ran before the stop ended")
	}

	f.wt.until(t, end)
	f.wt.settle(t, "own wake stored before delivery", entered.Load)
	carried := readHeld()
	var ownKey string
	if err := f.wt.db.QueryRow(`SELECT send_key FROM supervisor_wakes WHERE scope = 'c1'`).Scan(&ownKey); err != nil {
		t.Fatal(err)
	}
	want := original
	want.wake = sql.NullString{String: ownKey, Valid: true}
	if carried != want {
		t.Fatalf("own wake did not carry its held row: got %+v, want %+v", carried, want)
	}
	// The own waker is paused at its existing stored hook; conversation
	// readers continue. Their successful advance must not clear its row.
	homeWake("after-scope-stop", 1, startWorker("after-scope-stop"))
	if err := f.owner.Send(ctx, talk, "conversation-person", control.Input{Text: conversationText}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	f.wt.ended(t, talk, 3)
	if got := f.wt.inputs(t, talk); !strings.Contains(strings.Join(got, "\n"), conversationText) {
		t.Fatalf("conversation input was held after the scope stop ended: %q", got)
	}
	homeWake("while-own-wake-stored", 2, startWorker("while-own-wake-stored"))
	if got := readHeld(); got != carried {
		t.Fatalf("conversation success consumed the own wake's held row: got %+v, want %+v", got, carried)
	}
	unblock()
	got := f.wt.woken(t, f.owner, f.sv.ID, 1)[0]
	if !strings.Contains(got, "> "+ownText) || strings.Contains(got, conversationText) || strings.Contains(got, "after-scope-stop") || strings.Contains(got, "while-own-wake-stored") {
		t.Fatalf("own wake mixed conversation work with held input: %q", got)
	}
	eventually(t, "only the own wake to clear its delivered row", 10*time.Second, func() bool { return f.wt.heldCount() == 0 })
}
