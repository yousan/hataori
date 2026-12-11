package supervisor

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
)

// another is a second worker thread of scope c1, beside worker.
const another = 3

const every = 10 * time.Minute

// everyTest is scope c1 with its supervisor's own thread idle and two
// workers, on a clock the test moves; sent lists the texts of the wakes
// given.
type everyTest struct {
	c     *core.Core
	clock *releaseClock
	sent  []string
}

func newEveryTest(t *testing.T) *everyTest {
	t.Helper()
	c := remindStore(t)
	c.People = people.New(nil, "owner", nil)
	c.Scopes = map[string]core.Scope{"c1": {Enabled: true}}
	beside(t, c, control.Idle, "", "")
	exec(t, c, fmt.Sprintf(`INSERT INTO threads (id, scope, key, started_by, state, confined, kind, workspace, created_at, updated_at)
		VALUES (%d, 'c1', 'k%d', 'p', 'idle', false, 'ordinary', '/root/%d', 0, 0)`, another, another, another))
	if err := Begin(context.Background(), c, "c1"); err != nil {
		t.Fatal(err)
	}
	return &everyTest{c: c, clock: &releaseClock{at: at(besideNow), timers: map[<-chan time.Time]releaseTimer{}}}
}

// waking is a run of the waker that reads the stored position, as a daemon
// that starts.
func (et *everyTest) waking(t *testing.T, reminders *Reminders) *waking {
	t.Helper()
	r := newWaking(&Waker{Core: et.c, Scope: "c1", Clock: et.clock, Log: et.c.Log, Quiet: 30 * time.Second, WakeEvery: every,
		OutputMax: 1024, ThreadsMax: 20, Reminders: reminders})
	if err := r.load(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.api = wakeSendAPI{API: et.c.As(control.Caller{Principal: "owner", Scopes: []string{"c1"}, May: control.OpRead}),
		send: func(_ context.Context, id control.ThreadID, key string) error {
			if id != own {
				t.Fatalf("a wake given to thread %d", id)
			}
			et.sent = append(et.sent, r.sending.text)
			return nil
		}}
	return r
}

// read gives r the events, then the end of the stored ones, as its
// subscription does, and sets the routine timer as the loop does.
func read(t *testing.T, r *waking, es ...control.Event) {
	t.Helper()
	for _, e := range append(es, control.Event{Kind: control.CaughtUp}) {
		if err := r.event(context.Background(), e); err != nil {
			t.Fatal(err)
		}
		r.armEvery()
	}
}

// ended is a worker's turn end at pos, at minutes after besideNow, with
// the fields of data over a routine one: a turn the supervisor started
// that completed with nothing running.
func ended(pos uint64, id control.ThreadID, minutes int, data string) control.Event {
	d := `"by":"caller","from":"supervisor:c1","outcome":"completion","background":0,"session":3,"turn":7`
	if data != "" {
		d = data
	}
	return control.Event{Pos: pos, Scope: "c1", Thread: id, Kind: TurnEnded, Time: besideNow.Add(time.Duration(minutes) * time.Minute),
		Data: []byte("{" + d + "}")}
}

// started records in the log that a turn of thread id began at pos, with
// the fields of data over one the supervisor started (turn 7 of session 3).
func (et *everyTest) started(t *testing.T, pos uint64, id control.ThreadID, data string) {
	t.Helper()
	if data == "" {
		data = `"by":"caller","from":"supervisor:c1","session":3,"turn":7`
	}
	exec(t, et.c, fmt.Sprintf(`INSERT INTO events (pos, scope, thread, thread_id, time, kind, data) VALUES (%d, 'c1', '', %d, 0, 'turn_started', '{%s}')`, pos, id, data))
}

// quiet runs the quiet period that r opened, as the loop does.
func (et *everyTest) quiet(t *testing.T, r *waking) {
	t.Helper()
	if r.quiet == nil {
		t.Fatal("no quiet period opened")
	}
	et.clock.fire(t, r.quiet)
	r.quiet = nil
	if err := r.attempt(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.armEvery()
}

// until runs r's routine timer, step by step, until the clock is at
// minutes after besideNow or the timer stops.
func (et *everyTest) until(t *testing.T, r *waking, minutes int) {
	t.Helper()
	end := besideNow.Add(time.Duration(minutes) * time.Minute)
	for r.every != nil && et.clock.Now().Before(end) {
		ch := r.every
		r.every = nil
		et.clock.fire(t, ch)
		if err := r.routineStep(context.Background()); err != nil {
			t.Fatal(err)
		}
		r.armEvery()
	}
}

// names reports whether text, a digest, has a paragraph for thread id.
func names(text string, id control.ThreadID) bool {
	at := fmt.Sprintf("\nThread %d", id)
	i := strings.Index(text, at)
	return i >= 0 && len(text) > i+len(at) && (text[i+len(at)] == ':' || text[i+len(at)] == '\n')
}

func (et *everyTest) handled(t *testing.T) uint64 {
	t.Helper()
	var pos uint64
	if err := et.c.Store.DB.QueryRow(`SELECT pos FROM supervisor_wakes WHERE scope = 'c1'`).Scan(&pos); err != nil {
		t.Fatal(err)
	}
	return pos
}

// Routine turn ends wake nothing by themselves: they are folded into one
// wake once wake_every has passed since the first, and the next ones wait
// wake_every after that wake.
func TestRoutineTurnEndsWakeOncePerWakeEvery(t *testing.T) {
	et := newEveryTest(t)
	et.started(t, 10, worker, "")
	et.started(t, 11, another, "")
	r := et.waking(t, nil)
	read(t, r, ended(20, worker, 0, ""))
	if r.quiet != nil || r.every == nil {
		t.Fatalf("a routine turn end opened a quiet period (%v) or no timer (%v)", r.quiet != nil, r.every != nil)
	}
	if err := r.attempt(context.Background()); err != nil || len(et.sent) != 0 {
		t.Fatalf("an attempt with only a routine turn end gave %d wakes, %v", len(et.sent), err)
	}
	read(t, r, ended(21, another, 4, ""))
	et.until(t, r, 9)
	if len(et.sent) != 0 || r.quiet != nil {
		t.Fatalf("%d wakes before wake_every passed", len(et.sent))
	}
	et.until(t, r, 11)
	if len(et.sent) != 1 || !names(et.sent[0], worker) || !names(et.sent[0], another) {
		t.Fatalf("at wake_every: wakes %q; want one that names threads %d and %d", et.sent, worker, another)
	}
	if got := et.handled(t); got != 21 {
		t.Errorf("handled up to %d after the wake, want 21", got)
	}

	// The next one, a minute later, waits wake_every after the wake.
	woke := et.clock.Now()
	read(t, r, ended(30, worker, 11, ""))
	et.until(t, r, 20)
	if len(et.sent) != 1 {
		t.Fatalf("%d wakes less than wake_every after the last", len(et.sent))
	}
	et.until(t, r, 40)
	if len(et.sent) != 2 || !names(et.sent[1], worker) || et.clock.Now().Before(woke.Add(every)) {
		t.Fatalf("wakes %q at %v; want a second one naming thread %d, wake_every after %v", et.sent, et.clock.Now(), worker, woke)
	}
}

// A turn end that needs judgment wakes as without wake_every, after the
// quiet period, and so does a due reminder; each wake carries the routine
// turn ends held so far.
func TestTurnEndThatNeedsJudgmentCarriesTheHeldOnes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		start string   // the turn start of thread another
		data  string   // its turn end
		log   []string // its events between them
	}{
		{name: "question", data: `"by":"caller","from":"supervisor:c1","outcome":"blocked","background":0,"session":3,"turn":7`},
		{name: "failure", data: `"by":"caller","from":"supervisor:c1","outcome":"failure","reason":"crashed","background":0,"session":3,"turn":7`},
		{name: "limit stop", data: `"by":"caller","from":"supervisor:c1","outcome":"failure","reason":"limit","background":0,"session":3,"turn":7`},
		{name: "person's turn", start: `"by":"caller","principal":"ann","from":"chat:ann","session":3,"turn":7`,
			data: `"by":"caller","principal":"ann","from":"chat:ann","outcome":"completion","background":0,"session":3,"turn":7`},
		{name: "agent continues a person's turn", start: `"by":"caller","principal":"ann","from":"chat:ann","session":3,"turn":7`,
			log:  []string{`'turn_started', '{"by":"agent","session":3,"turn":8}'`},
			data: `"by":"agent","outcome":"completion","background":0,"session":3,"turn":8`},
		{name: "person at the terminal", start: `"by":"terminal","session":3,"turn":7`, data: `"by":"terminal","outcome":"completion","background":0,"session":3,"turn":7`},
		{name: "person's message in it", log: []string{`'input', '{"session":3,"turn":7,"text":"also this","from":"chat:ann"}'`}},
		{name: "open question", log: []string{`'request', '{"session":3,"request":"q1","approval":false,"text":"which?"}'`}},
		{name: "reminder"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			et := newEveryTest(t)
			var reminders *Reminders
			if tc.name == "reminder" {
				reminders = NewReminders(et.c, "c1", 10, et.c.Log)
				reminders.Clock = et.clock
				if _, err := reminders.Remind(ctx, control.RemindRequest{Delay: 300, Note: "look"}); err != nil {
					t.Fatal(err)
				}
			}
			et.started(t, 10, worker, "")
			et.started(t, 11, another, tc.start)
			r := et.waking(t, reminders)
			for i, l := range tc.log {
				exec(t, et.c, fmt.Sprintf(`INSERT INTO events (pos, scope, thread, thread_id, time, kind, data) VALUES (%d, 'c1', '', %d, 0, %s)`, 22+i, another, l))
			}
			read(t, r, ended(20, worker, 0, ""))
			if tc.name == "reminder" {
				et.clock.at = at(besideNow.Add(6 * time.Minute))
				if err := r.reminded(ctx); err != nil {
					t.Fatal(err)
				}
			} else {
				read(t, r, ended(30, another, 1, tc.data))
				et.quiet(t, r)
			}
			if len(et.sent) != 1 || !names(et.sent[0], worker) {
				t.Fatalf("wakes %q; want one, at once, that names held thread %d", et.sent, worker)
			}
			if tc.name != "reminder" && !names(et.sent[0], another) {
				t.Errorf("the wake %q does not name thread %d", et.sent[0], another)
			}
			if len(r.ended) != 0 || len(r.routine) != 0 {
				t.Errorf("after the wake: folded %v, held %v; want nothing", r.ended, r.routine)
			}
		})
	}
}

// Held routine turn ends survive a restart: the waker's stored position
// stays before them, the run after it holds them again from their own
// times, and once their wake is given a further restart gives them no more.
func TestHeldRoutineTurnEndsAcrossARestart(t *testing.T) {
	for _, down := range []int{3, 30} { // a restart before they are due, and one after
		t.Run(fmt.Sprintf("down %dm", down), func(t *testing.T) {
			et := newEveryTest(t)
			start := et.handled(t)
			et.started(t, start+10, worker, "")
			et.started(t, start+11, another, "")
			first := et.waking(t, nil)
			log := []control.Event{ended(start+20, worker, 0, ""), ended(start+21, another, 2, "")}
			read(t, first, log...)
			et.until(t, first, 2)
			if len(et.sent) != 0 || et.handled(t) != start {
				t.Fatalf("before the restart: %d wakes, handled up to %d; want none, and %d", len(et.sent), et.handled(t), start)
			}

			et.clock.at = at(besideNow.Add(time.Duration(down) * time.Minute))
			et.clock.timers = map[<-chan time.Time]releaseTimer{}
			second := et.waking(t, nil)
			read(t, second, log...)
			if down < 10 && len(et.sent) != 0 {
				t.Fatalf("%d wakes at the restart, before wake_every", len(et.sent))
			}
			et.until(t, second, 60)
			if len(et.sent) != 1 || !names(et.sent[0], worker) || !names(et.sent[0], another) {
				t.Fatalf("after the restart: wakes %q; want one that names threads %d and %d", et.sent, worker, another)
			}
			if down < 10 && et.clock.Now().Before(besideNow.Add(every)) {
				t.Errorf("woken at %v, before wake_every after the first held turn end", et.clock.Now())
			}

			third := et.waking(t, nil)
			read(t, third, log...)
			et.until(t, third, 120)
			if len(et.sent) != 1 || len(third.ended) != 0 {
				t.Fatalf("after a second restart: %d wakes, folded %v; want the one, and nothing", len(et.sent), third.ended)
			}
		})
	}
}

// Without wake_every each turn end wakes as any, after the quiet period.
func TestRoutineTurnEndWithoutWakeEvery(t *testing.T) {
	et := newEveryTest(t)
	et.started(t, 10, worker, "")
	r := et.waking(t, nil)
	r.w.WakeEvery = 0
	read(t, r, ended(20, worker, 0, ""))
	et.quiet(t, r)
	if len(et.sent) != 1 || len(r.routine) != 0 {
		t.Fatalf("wakes %q, held %v; want one after the quiet period", et.sent, r.routine)
	}
}

// A thread that keeps ending routine turns does not keep its own wake away:
// wake_every counts from its first held turn end.
func TestRoutineTurnEndsOfABusyThreadStillWake(t *testing.T) {
	et := newEveryTest(t)
	et.started(t, 10, worker, "")
	r := et.waking(t, nil)
	for i := 0; i < 12; i++ {
		read(t, r, ended(uint64(20+i), worker, 5*i, ""))
		et.until(t, r, 5*i+5)
	}
	if len(et.sent) < 4 || !names(et.sent[0], worker) {
		t.Fatalf("an hour of routine turn ends every 5 minutes gave %d wakes; want one per wake_every", len(et.sent))
	}
}

// A routine turn end of a thread the supervisor started for a person is
// that person's: it wakes after the quiet period, not after wake_every.
func TestRoutineTurnEndOfAMarkedThreadWakesAfterQuiet(t *testing.T) {
	et := newEveryTest(t)
	if _, err := et.c.Store.DB.Exec(`INSERT INTO inbox(key,data,accepted_at) VALUES(?,?,0)`, "start:c1\x00work", fmt.Sprint(another)); err != nil {
		t.Fatal(err)
	}
	exec(t, et.c, fmt.Sprintf(`INSERT INTO supervisor_asked (scope, key, asks_in, person) VALUES ('c1', 'work', %d, 'ann')`, own))
	et.started(t, 11, another, "")
	r := et.waking(t, nil)
	read(t, r, ended(30, another, 0, ""))
	if !r.asks[another] {
		t.Fatalf("thread %d is not marked for a person", another)
	}
	if _, held := r.routine[another]; held || r.quiet == nil {
		t.Errorf("the marked thread's turn end was held (%v) or opened no quiet period (%v)", held, r.quiet == nil)
	}
	et.quiet(t, r)
	if len(et.sent) != 1 || !names(et.sent[0], another) || !et.clock.Now().Before(besideNow.Add(every)) {
		t.Fatalf("wakes %q at %v; want one naming thread %d after the quiet period", et.sent, et.clock.Now(), another)
	}
}

// A routine turn end that follows a waking one of the same thread, in one
// quiet period, does not hold the thread: the wake comes after the quiet
// period and carries the thread's latest turn end.
func TestRoutineTurnEndAfterAWakingOneOfTheThread(t *testing.T) {
	et := newEveryTest(t)
	et.started(t, 11, another, "")
	et.started(t, 25, another, `"by":"caller","from":"supervisor:c1","session":3,"turn":8`)
	r := et.waking(t, nil)
	read(t, r, ended(20, another, 0, `"by":"caller","from":"supervisor:c1","outcome":"failure","reason":"crashed","background":0,"session":3,"turn":7`))
	if r.quiet == nil {
		t.Fatal("a failed turn end opened no quiet period")
	}
	read(t, r, ended(30, another, 0, `"by":"caller","from":"supervisor:c1","outcome":"completion","background":0,"session":3,"turn":8`))
	if _, held := r.routine[another]; held {
		t.Errorf("thread %d's routine turn end was held after a waking one", another)
	}
	if e := r.ended[another]; e.Pos != 30 {
		t.Errorf("folded thread %d's turn end at %d; want the latest, at 30", another, e.Pos)
	}
	et.quiet(t, r)
	if len(et.sent) != 1 || !names(et.sent[0], another) || !et.clock.Now().Before(besideNow.Add(every)) {
		t.Fatalf("wakes %q at %v; want one naming thread %d after the quiet period", et.sent, et.clock.Now(), another)
	}
}

// A routine turn end stored before a wake and held after it, as one that
// came while the wake was on its way, waits wake_every from that wake, not
// from its own time.
func TestRoutineTurnEndHeldAfterAWakeWaitsFromTheWake(t *testing.T) {
	et := newEveryTest(t)
	et.started(t, 10, worker, "")
	r := et.waking(t, nil)
	read(t, r, ended(20, worker, 0, ""))
	et.until(t, r, 11)
	if len(et.sent) != 1 {
		t.Fatalf("%d wakes at wake_every; want one", len(et.sent))
	}
	woke := et.clock.Now()
	read(t, r, ended(30, worker, 8, ""))
	if _, held := r.routine[worker]; !held {
		t.Errorf("thread %d's routine turn end was not held", worker)
	}
	et.until(t, r, 19)
	if len(et.sent) != 1 {
		t.Fatalf("a wake at %v, less than wake_every after the last at %v", et.clock.Now(), woke)
	}
	et.until(t, r, 40)
	if len(et.sent) != 2 || !names(et.sent[1], worker) || et.clock.Now().Before(woke.Add(every)) {
		t.Fatalf("wakes %q at %v; want a second one naming thread %d, wake_every after %v", et.sent, et.clock.Now(), worker, woke)
	}
}
