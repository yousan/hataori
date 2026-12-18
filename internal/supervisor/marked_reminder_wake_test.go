package supervisor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/store"
)

// sentWake is one Send of a waker: its key and its input.
type sentWake struct {
	key string
	in  control.Input
}

// recordingSend is the supervisor's caller whose Send of a wake is accepted
// and recorded, input and all.
type recordingSend struct {
	control.API
	sent *[]sentWake
}

func (a recordingSend) Send(_ context.Context, _ control.ThreadID, key string, in control.Input, _ control.Busy) error {
	*a.sent = append(*a.sent, sentWake{key: key, in: in})
	return nil
}

// markedSource is the outside source that marks the turn setting a marked
// reminder in these tests.
var markedSource = []control.OutsideText{{Kind: "message", ID: "marked-source"}}

// markedReminderStore is scope c1 with its own thread idle and an open
// conversation older, both of whose current conversations are marked by
// markedSource after the own thread set a reminder with "clean-note". A
// worker's turn end is stored at 10. setMarked sets a reminder from the
// marked turn of id, with note; all are due ten minutes after besideNow.
func markedReminderStore(t *testing.T) (c *core.Core, m *Reminders, clean int64, setMarked func(id control.ThreadID, note string) int64) {
	t.Helper()
	ctx := context.Background()
	c = remindStore(t)
	beside(t, c, control.Idle, control.Idle, "")
	exec(t, c, `INSERT INTO supervisor_wakes (scope, pos) VALUES ('c1', 0)`,
		`INSERT INTO events (pos, scope, thread, thread_id, time, kind, data) VALUES (10, 'c1', '', 2, 0, 'turn_ended', '{"outcome":"completion","session":3,"turn":7}')`)
	m = NewReminders(c, "c1", 20, c.Log)
	m.Clock = at(besideNow)
	clean = setFrom(t, m, own, "clean-note")
	key := "originating-turn"
	exec(t, c, `INSERT INTO sessions (id, thread_id, agent, state, outside_key, created_at, updated_at)
		VALUES (1, 1, 'fake', 'idle', 'originating-turn', 0, 0), (5, 5, 'fake', 'idle', 'originating-turn', 0, 0)`)
	for _, id := range []control.ThreadID{own, older} {
		if err := c.Store.Update(ctx, func(tx *store.Tx) error {
			return store.MarkConversation(ctx, tx, id, key, markedSource)
		}); err != nil {
			t.Fatal(err)
		}
	}
	setMarked = func(id control.ThreadID, note string) int64 {
		t.Helper()
		a, err := m.remindFrom(ctx, control.RemindRequest{Delay: 600, Note: note}, reminderOrigin{thread: id, key: &key})
		if err != nil {
			t.Fatal(err)
		}
		return a.Number
	}
	return c, m, clean, setMarked
}

// markedReminderWaking is the own thread's reader of scope c1 a minute
// after the reminders of markedReminderStore are due, having read up to
// read, whose Sends are recorded in sent. It has read the reminders, as
// Waker.run does when it starts.
func markedReminderWaking(t *testing.T, c *core.Core, m *Reminders, read uint64, sent *[]sentWake) *waking {
	t.Helper()
	w := &Waker{Core: c, Scope: "c1", Owner: "owner", Reminders: m, Log: c.Log, ThreadsMax: 20,
		Clock: limitClock{at(besideNow.Add(11 * time.Minute))}}
	r := newWaking(w)
	r.api = recordingSend{API: c.As(control.Caller{Principal: "owner", Scopes: []string{"c1"}, May: control.OpRead | control.OpSend, NoAnswer: true}), sent: sent}
	r.read = read
	if err := r.remind(context.Background()); err != nil {
		t.Fatal(err)
	}
	return r
}

func givenReminders(t *testing.T, c *core.Core) []int64 {
	t.Helper()
	rows, err := c.Store.DB.Query(`SELECT id FROM supervisor_reminders WHERE scope = 'c1' AND state = 'given' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var n int64
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

// A reminder set by a marked turn that falls due with a clean reminder and
// a worker's turn end, or a decision, is kept out of their wake, which goes
// unmarked and lists it as open by number and time; it comes next, in a wake
// of its own that carries its marks.
// Each is given once (#2601).
func TestMarkedReminderComesInAWakeOfItsOwn(t *testing.T) {
	for _, with := range []string{"turn end", "decision"} {
		t.Run(with, func(t *testing.T) {
			ctx := context.Background()
			c, m, clean, setMarked := markedReminderStore(t)
			marked := setMarked(own, "marked-note")
			var sent []sentWake
			r := markedReminderWaking(t, c, m, 10, &sent)
			if with == "turn end" {
				r.ended[worker] = turnEnd(10, worker)
			} else {
				r.decided = []control.Event{{Pos: 10, Scope: "c1", Thread: own, Kind: ProposalAnswered,
					Data: []byte(`{"number":1,"action":"start","outcome":"approved","principal":"ann"}`)}}
			}
			for range 3 {
				if err := r.attempt(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if len(sent) != 2 {
				t.Fatalf("%d wakes sent, want 2: %+v", len(sent), sent)
			}
			first, second := sent[0], sent[1]
			if first.key != WakeKey(own, 10) || len(first.in.Outside) != 0 ||
				!strings.Contains(first.in.Text, "> clean-note\n") || strings.Contains(first.in.Text, "marked-note") ||
				!strings.Contains(first.in.Text, fmt.Sprintf("\nOpen reminders:\n- %d, due ", marked)) {
				t.Fatalf("the wake of the %s and the clean reminder, under %s, marked %v:\n%s", with, first.key, first.in.Outside, first.in.Text)
			}
			if second.key != ReminderKey(own, 10, marked) || !slices.Equal(second.in.Outside, markedSource) ||
				!strings.Contains(second.in.Text, "> marked-note\n") || strings.Contains(second.in.Text, "clean-note") {
				t.Fatalf("the marked reminder's wake, under %s, marked %v:\n%s", second.key, second.in.Outside, second.in.Text)
			}
			if got := givenReminders(t, c); !slices.Equal(got, []int64{clean, marked}) {
				t.Fatalf("given reminders %v, want %v", got, []int64{clean, marked})
			}
		})
	}
}

// A marked reminder of a conversation closed before it is due wakes the own
// thread, in a wake of its own that carries its marks; the own thread's next
// wake, with no marked text, is unmarked (#2601).
func TestMarkedReminderOfAClosedConversationWakesTheOwnThread(t *testing.T) {
	ctx := context.Background()
	c, m, clean, setMarked := markedReminderStore(t)
	exec(t, c, fmt.Sprintf(`UPDATE supervisor_reminders SET state = 'cancelled' WHERE id = %d`, clean))
	marked := setMarked(older, "conversation-note")
	exec(t, c, `UPDATE threads SET state = 'closed' WHERE id = 1`)
	var sent []sentWake
	r := markedReminderWaking(t, c, m, 10, &sent)
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0].key != ReminderKey(own, 10, marked) || !slices.Equal(sent[0].in.Outside, markedSource) ||
		!strings.Contains(sent[0].in.Text, "> conversation-note\n") {
		t.Fatalf("the marked reminder's wake of the own thread: %+v", sent)
	}
	exec(t, c, `INSERT INTO events (pos, scope, thread, thread_id, time, kind, data) VALUES (20, 'c1', '', 2, 0, 'turn_ended', '{"outcome":"completion","session":3,"turn":8}')`)
	r.ended[worker] = turnEnd(20, worker)
	r.read = 20
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 || sent[1].key != WakeKey(own, 20) || len(sent[1].in.Outside) != 0 || strings.Contains(sent[1].in.Text, "conversation-note") {
		t.Fatalf("the own thread's next wake: %+v", sent[1:])
	}
}

// A wake carrying a marked reminder, stored and loaded again by the next
// run after a restart, is sent with the reminder's marks, once (#2601).
func TestStoredMarkedReminderWakeKeepsItsMarks(t *testing.T) {
	ctx := context.Background()
	c, m, clean, setMarked := markedReminderStore(t)
	exec(t, c, fmt.Sprintf(`UPDATE supervisor_reminders SET state = 'cancelled' WHERE id = %d`, clean))
	marked := setMarked(own, "marked-note")
	var sent []sentWake
	r := markedReminderWaking(t, c, m, 10, &sent)
	ended := errors.New("the run ends here")
	r.w.Hook = func(step string) error {
		if step == "stored" {
			return ended
		}
		return nil
	}
	if err := r.attempt(ctx); err == nil || !strings.Contains(err.Error(), ended.Error()) || len(sent) != 0 {
		t.Fatalf("the first run: %v, sent %+v", err, sent)
	}
	again := markedReminderWaking(t, c, m, 10, &sent)
	if err := again.load(ctx); err != nil {
		t.Fatal(err)
	}
	if again.sending == nil || again.sending.key != ReminderKey(own, 10, marked) || !slices.Equal(again.sending.outside, markedSource) {
		t.Fatalf("the stored wake, loaded: %+v", again.sending)
	}
	for range 2 {
		if err := again.attempt(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(sent) != 1 || sent[0].key != ReminderKey(own, 10, marked) || !slices.Equal(sent[0].in.Outside, markedSource) ||
		!strings.Contains(sent[0].in.Text, "> marked-note\n") {
		t.Fatalf("the stored wake, sent after the restart: %+v", sent)
	}
	if got := givenReminders(t, c); !slices.Equal(got, []int64{marked}) {
		t.Fatalf("given reminders %v, want %v", got, []int64{marked})
	}
}

// A marked reminder kept out of a wake with a worker's turn end is given
// in the next wake, alone and marked, though the worker ends another turn
// after each wake: the turn ends that came meanwhile wait for the wake
// after it, and each is given once (#3012).
func TestMarkedReminderIsNotKeptOutByTurnEndsThatKeepComing(t *testing.T) {
	ctx := context.Background()
	c, m, clean, setMarked := markedReminderStore(t)
	marked := setMarked(own, "marked-note")
	var sent []sentWake
	r := markedReminderWaking(t, c, m, 10, &sent)
	r.ended[worker] = turnEnd(10, worker)
	for pos := uint64(11); pos <= 14; pos++ {
		if err := r.attempt(ctx); err != nil {
			t.Fatal(err)
		}
		if pos == 14 {
			break
		}
		workerEnded(t, c, r, pos)
	}
	keys := sentKeys(sent)
	want := []string{WakeKey(own, 10), ReminderKey(own, 10, marked), WakeKey(own, 12), WakeKey(own, 13)}
	if !slices.Equal(keys, want) {
		t.Fatalf("wakes sent %v, want %v", keys, want)
	}
	if second := sent[1]; !slices.Equal(second.in.Outside, markedSource) || !strings.Contains(second.in.Text, "> marked-note\n") ||
		strings.Contains(second.in.Text, "clean-note") {
		t.Fatalf("the marked reminder's wake, marked %v:\n%s", second.in.Outside, second.in.Text)
	}
	if strings.Contains(sent[1].in.Text, "\nThread 2\n") {
		t.Fatalf("the marked reminder's wake gives the worker's turn end:\n%s", sent[1].in.Text)
	}
	for i, s := range sent {
		if i != 1 && (len(s.in.Outside) != 0 || strings.Contains(s.in.Text, "marked-note") || !strings.Contains(s.in.Text, "\nThread 2\n")) {
			t.Fatalf("wake %s, marked %v, gives the marked reminder or not the worker's turn end:\n%s", s.key, s.in.Outside, s.in.Text)
		}
	}
	if got := givenReminders(t, c); !slices.Equal(got, []int64{clean, marked}) {
		t.Fatalf("given reminders %v, want %v", got, []int64{clean, marked})
	}
	if len(r.ended) != 0 || r.pos != 13 {
		t.Fatalf("after the last wake: turn ends left %v, position %d; want none, 13", r.ended, r.pos)
	}
}

// workerEnded stores the worker's turn end at pos and feeds it to r.
func workerEnded(t *testing.T, c *core.Core, r *waking, pos uint64) {
	t.Helper()
	exec(t, c, fmt.Sprintf(`INSERT INTO events (pos, scope, thread, thread_id, time, kind, data) VALUES (%d, 'c1', '', 2, 0, 'turn_ended', '{"outcome":"completion","session":3,"turn":%d}')`, pos, pos))
	if err := r.event(context.Background(), control.Event{Pos: pos, Scope: "c1", Thread: worker, Kind: TurnEnded,
		Data: []byte(fmt.Sprintf(`{"outcome":"completion","background":0,"session":3,"turn":%d}`, pos))}); err != nil {
		t.Fatal(err)
	}
}

func sentKeys(sent []sentWake) []string {
	var keys []string
	for _, s := range sent {
		keys = append(keys, s.key)
	}
	return keys
}

// refusingSend takes each wake's key, as the core does, and fails the Send
// as a refused launch while refuse is set.
type refusingSend struct {
	recordingSend
	c      *core.Core
	refuse *bool
}

func (a refusingSend) Send(ctx context.Context, sv control.ThreadID, key string, in control.Input, busy control.Busy) error {
	if err := a.recordingSend.Send(ctx, sv, key, in, busy); err != nil {
		return err
	}
	if _, err := a.c.Store.DB.ExecContext(ctx, `INSERT OR IGNORE INTO inbox (key, data, accepted_at) VALUES (?, ?, 0)`,
		"send:c1\x00"+key, fmt.Sprintf(`{"Thread":%d}`, sv)); err != nil {
		return err
	}
	if *a.refuse {
		return errors.New("the launch was refused")
	}
	return nil
}

// A marked reminder's wake of its own whose launch the supervisor's thread
// refused does not come again under its taken key: the next wake gives the
// turn ends, and the one after it the marked reminder, alone (#3012).
func TestRefusedMarkedReminderWakeLetsTurnEndsThrough(t *testing.T) {
	ctx := context.Background()
	c, m, clean, setMarked := markedReminderStore(t)
	marked := setMarked(own, "marked-note")
	var sent []sentWake
	r := markedReminderWaking(t, c, m, 10, &sent)
	refuse := false
	r.api = refusingSend{recordingSend: r.api.(recordingSend), c: c, refuse: &refuse}
	r.ended[worker] = turnEnd(10, worker)
	for pos := uint64(11); pos <= 15; pos++ {
		refuse = pos == 12 // the wake made after the turn end at 11
		if err := r.attempt(ctx); err != nil {
			t.Fatal(err)
		}
		if pos < 15 {
			workerEnded(t, c, r, pos)
		}
	}
	want := []string{WakeKey(own, 10), ReminderKey(own, 10, marked), WakeKey(own, 12), ReminderKey(own, 12, marked), WakeKey(own, 14)}
	if keys := sentKeys(sent); !slices.Equal(keys, want) {
		t.Fatalf("wakes sent %v, want %v", keys, want)
	}
	if got := givenReminders(t, c); !slices.Equal(got, []int64{clean, marked}) {
		t.Fatalf("given reminders %v, want %v", got, []int64{clean, marked})
	}
	if len(r.ended) != 0 || r.pos != 14 {
		t.Fatalf("after the last wake: turn ends left %v, position %d; want none, 14", r.ended, r.pos)
	}
}

// holdingGate holds every wake for an hour while on, and lets each thread
// past the hold, as a budget's hourly limit lets one a person asked for.
type holdingGate struct{ on *bool }

func (g holdingGate) Admit(_ context.Context, _ string, threads []Ended) ([]Ended, time.Time, error) {
	if !*g.on {
		return threads, time.Time{}, nil
	}
	return threads, besideNow.Add(time.Hour), nil
}

// While a gate holds, a marked reminder kept out of the last wake waits with
// what the hold holds, and the turn ends the gate lets past it still come;
// once the hold ends, the marked reminder comes alone (#3012).
func TestMarkedReminderWaitsForAHoldAsBefore(t *testing.T) {
	ctx := context.Background()
	c, m, clean, setMarked := markedReminderStore(t)
	marked := setMarked(own, "marked-note")
	var sent []sentWake
	r := markedReminderWaking(t, c, m, 10, &sent)
	on := false
	r.w.Gates = []Gate{holdingGate{on: &on}}
	r.ended[worker] = turnEnd(10, worker)
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	on = true
	workerEnded(t, c, r, 11)
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	on = false
	r.later, r.until = nil, time.Time{}
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	want := []string{WakeKey(own, 10), WakeKey(own, 11, worker), ReminderKey(own, 10, marked)}
	if keys := sentKeys(sent); !slices.Equal(keys, want) {
		t.Fatalf("wakes sent %v, want %v", keys, want)
	}
	if strings.Contains(sent[1].in.Text, "marked-note") || len(sent[1].in.Outside) != 0 {
		t.Fatalf("the wake past the hold gives the marked reminder:\n%s", sent[1].in.Text)
	}
	if got := givenReminders(t, c); !slices.Equal(got, []int64{clean, marked}) {
		t.Fatalf("given reminders %v, want %v", got, []int64{clean, marked})
	}
}

// A routine turn end that a wake giving a marked reminder alone left for
// the next is not held for WakeEvery after it: it would have gone with that
// wake, and goes with the next one (#3012).
func TestRoutineTurnEndLeftByALoneMarkedReminderWakeGoesNext(t *testing.T) {
	ctx := context.Background()
	c, m, _, setMarked := markedReminderStore(t)
	marked := setMarked(own, "marked-note")
	var sent []sentWake
	r := markedReminderWaking(t, c, m, 10, &sent)
	r.ended[worker] = turnEnd(10, worker)
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	workerEnded(t, c, r, 11)
	r.w.WakeEvery = 30 * time.Minute
	r.routine[worker] = besideNow.Add(11 * time.Minute) // held, as holdRoutine holds it
	for range 2 {
		if err := r.attempt(ctx); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{WakeKey(own, 10), ReminderKey(own, 10, marked), WakeKey(own, 11)}
	if keys := sentKeys(sent); !slices.Equal(keys, want) {
		t.Fatalf("wakes sent %v, want %v", keys, want)
	}
}

// A marked reminder's wake of its own whose launch was refused is not made
// again under its taken key after a wake past a gate's hold, which leaves
// the position where it was: the next wake is an ordinary one (#3012).
func TestRefusedMarkedReminderWakeKeyIsNotTakenAgainAfterAHold(t *testing.T) {
	ctx := context.Background()
	c, m, clean, setMarked := markedReminderStore(t)
	marked := setMarked(own, "marked-note")
	var sent []sentWake
	r := markedReminderWaking(t, c, m, 10, &sent)
	refuse, on := false, false
	r.api = refusingSend{recordingSend: r.api.(recordingSend), c: c, refuse: &refuse}
	r.w.Gates = []Gate{holdingGate{on: &on}}
	r.ended[worker] = turnEnd(10, worker)
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	workerEnded(t, c, r, 11)
	refuse = true
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	refuse = false
	workerEnded(t, c, r, 12)
	on = true
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	on = false
	r.later, r.until = nil, time.Time{}
	workerEnded(t, c, r, 13)
	for range 2 {
		if err := r.attempt(ctx); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{WakeKey(own, 10), ReminderKey(own, 10, marked), WakeKey(own, 12, worker), WakeKey(own, 13), ReminderKey(own, 13, marked)}
	if keys := sentKeys(sent); !slices.Equal(keys, want) {
		t.Fatalf("wakes sent %v, want %v", keys, want)
	}
	if got := givenReminders(t, c); !slices.Equal(got, []int64{clean, marked}) {
		t.Fatalf("given reminders %v, want %v", got, []int64{clean, marked})
	}
}

// failingOnce fails its first Send, as a transient error does.
type failingOnce struct {
	recordingSend
	fail *bool
}

func (a failingOnce) Send(ctx context.Context, sv control.ThreadID, key string, in control.Input, busy control.Busy) error {
	if *a.fail {
		*a.fail = false
		return errors.New("a transient error")
	}
	return a.recordingSend.Send(ctx, sv, key, in, busy)
}

// A clean reminder's wake, sent again after an error while a routine turn
// end was held meanwhile, leaves it held for WakeEvery as before: only a
// wake that gives marked reminders alone lets it go with the next (#3012).
func TestCleanReminderWakeKeepsARoutineTurnEndHeld(t *testing.T) {
	ctx := context.Background()
	c, m, _, _ := markedReminderStore(t)
	var sent []sentWake
	r := markedReminderWaking(t, c, m, 10, &sent)
	r.pos = 10
	fail := true
	r.api = failingOnce{recordingSend: r.api.(recordingSend), fail: &fail}
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	r.retry = nil
	r.w.WakeEvery = 30 * time.Minute
	r.woke = besideNow.Add(11 * time.Minute)
	workerEnded(t, c, r, 11)
	r.routine[worker] = besideNow.Add(11 * time.Minute) // held, as holdRoutine holds it
	for range 2 {
		if err := r.attempt(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if keys := sentKeys(sent); len(keys) != 1 || WakeReminders(keys[0]) == nil {
		t.Fatalf("wakes sent %v, want the clean reminder's only", keys)
	}
}

// A routine turn end held while a wake giving a marked reminder alone was
// sent again after an error stays held for WakeEvery: that wake did not
// leave it (#3012).
func TestRoutineTurnEndHeldWhileALoneWakeIsSentStaysHeld(t *testing.T) {
	ctx := context.Background()
	c, m, _, setMarked := markedReminderStore(t)
	marked := setMarked(own, "marked-note")
	var sent []sentWake
	r := markedReminderWaking(t, c, m, 10, &sent)
	r.ended[worker] = turnEnd(10, worker)
	if err := r.attempt(ctx); err != nil { // the turn end's and the clean reminder's wake
		t.Fatal(err)
	}
	fail := true
	r.api = failingOnce{recordingSend: r.api.(recordingSend), fail: &fail}
	if err := r.attempt(ctx); err != nil { // the marked one's, stored, fails once
		t.Fatal(err)
	}
	r.retry = nil
	r.w.WakeEvery = 30 * time.Minute
	workerEnded(t, c, r, 11)
	r.routine[worker] = besideNow.Add(11 * time.Minute) // held, as holdRoutine holds it
	for range 2 {
		if err := r.attempt(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if keys, want := sentKeys(sent), []string{WakeKey(own, 10), ReminderKey(own, 10, marked)}; !slices.Equal(keys, want) {
		t.Fatalf("wakes sent %v, want %v", keys, want)
	}
	if _, held := r.routine[worker]; !held {
		t.Fatalf("the routine turn end is no longer held")
	}
}
