package supervisor

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/store"
)

// conversationReminders is a scope with its own thread and two open
// conversations, older and newer, and its reminders, at most max open.
func conversationReminders(t *testing.T, max int) (*core.Core, *Reminders) {
	t.Helper()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Idle, control.Idle)
	m := NewReminders(c, "c1", max, c.Log)
	m.Clock = at(besideNow)
	return c, m
}

func setFrom(t *testing.T, m *Reminders, id control.ThreadID, note string) int64 {
	t.Helper()
	a, err := m.remindFrom(context.Background(), control.RemindRequest{Delay: 600, Note: note}, reminderOrigin{thread: id})
	if err != nil {
		t.Fatalf("thread %d sets a reminder: %v", id, err)
	}
	return a.Number
}

// prepared is the wake that the reader of target, or the own thread's
// with 0, makes at now.
func prepared(t *testing.T, c *core.Core, m *Reminders, target control.ThreadID, now time.Time) string {
	t.Helper()
	w := &Waker{Core: c, Scope: "c1", Owner: "p", Reminders: m, Clock: at(now), Log: c.Log, ThreadsMax: 20, target: target}
	r := newWaking(w)
	r.sv = cmp.Or(target, own)
	r.api = c.As(control.Caller{Principal: "p", Scopes: []string{"c1"}, May: control.OpRead})
	wk, ok, err := r.prepare(context.Background())
	if err != nil || !ok {
		t.Fatalf("reader %d: wake %v, %v", target, ok, err)
	}
	return wk.text
}

// A reminder that a conversation set wakes that conversation, with its
// note, and no other thread: they see its number and time alone. When the
// conversation is closed before it is given, it wakes the own thread; one
// that the conversation's stored wake carries stays with that wake (#878).
func TestConversationReminderWakesItsConversation(t *testing.T) {
	ctx := context.Background()
	c, m := conversationReminders(t, 10)
	mine := setFrom(t, m, older, "older-note")
	ours := setFrom(t, m, own, "own-note")
	theirs := setFrom(t, m, newer, "newer-note")
	before := m.Remind // one set before reminders kept their thread
	legacy, err := before(ctx, control.RemindRequest{Delay: 600, Note: "legacy-note"})
	if err != nil {
		t.Fatal(err)
	}
	due := besideNow.Add(11 * time.Minute)
	listed := func(n int64) string {
		return fmt.Sprintf("- %d, due %s\n", n, dueTime(besideNow.Add(10*time.Minute).UTC()))
	}

	text := prepared(t, c, m, older, due)
	if !strings.Contains(text, "older-note") || strings.Contains(text, "own-note") || strings.Contains(text, "newer-note") || strings.Contains(text, "legacy-note") {
		t.Fatalf("the conversation's wake:\n%s", text)
	}
	for _, n := range []int64{ours, theirs, legacy.Number} {
		if !strings.Contains(text, listed(n)) {
			t.Fatalf("the conversation's wake does not list reminder %d by number and time:\n%s", n, text)
		}
	}
	text = prepared(t, c, m, 0, due)
	if !strings.Contains(text, "own-note") || !strings.Contains(text, "legacy-note") || strings.Contains(text, "older-note") || strings.Contains(text, "newer-note") {
		t.Fatalf("the own thread's wake:\n%s", text)
	}
	if !strings.Contains(text, listed(mine)) || !strings.Contains(text, listed(theirs)) {
		t.Fatalf("the own thread's wake does not list the conversations' reminders:\n%s", text)
	}

	// The conversation's reader stores its wake: the own one does not take
	// it back, and does not show it, as it is being given.
	child := newWaking(&Waker{Core: c, Scope: "c1", Reminders: m, target: older})
	self := newWaking(&Waker{Core: c, Scope: "c1", Reminders: m})
	do := func(f func(*store.Tx) error) error { return c.Store.Update(ctx, f) }
	if err := do(child.carriesReminders(ctx, WakeKey(older, 20)+"~1", []Reminder{{Number: mine}})); err != nil {
		t.Fatal(err)
	}
	if err := do(self.dropsReminders(ctx)); err != nil {
		t.Fatal(err)
	}
	if err := do(self.carriesReminders(ctx, WakeKey(own, 21), []Reminder{{Number: mine}})); err == nil {
		t.Fatal("the own thread's wake carried the conversation's carried reminder")
	}
	if text := prepared(t, c, m, 0, due); strings.Contains(text, listed(mine)) {
		t.Fatalf("a carried reminder is listed:\n%s", text)
	}
	if err := do(child.dropsReminders(ctx)); err != nil {
		t.Fatal(err)
	}

	// Closed: the own thread gets it, the conversation no more.
	exec(t, c, `UPDATE threads SET state = 'closed' WHERE id = 1`)
	if text := prepared(t, c, m, 0, due); !strings.Contains(text, "older-note") {
		t.Fatalf("a closed conversation's reminder does not wake the own thread:\n%s", text)
	}
	if got, _, err := m.open(ctx, older); err != nil || len(got) != 0 {
		t.Fatalf("a closed conversation keeps its reminders: %v, %v", got, err)
	}
	// Reopened before it was given: its own again.
	exec(t, c, `UPDATE threads SET state = 'asleep' WHERE id = 1`)
	if got, _, err := m.open(ctx, older); err != nil || len(got) != 1 || got[0].Number != mine {
		t.Fatalf("a reopened conversation's reminders: %v, %v", got, err)
	}
}

// A reminder is due when the reader looks again, also after the daemon was
// down at its time: it is open until a wake carries it, and the reader of
// its conversation, started again, finds it due.
func TestConversationReminderDueAfterRestart(t *testing.T) {
	ctx := context.Background()
	c, m := conversationReminders(t, 10)
	n := setFrom(t, m, newer, "late-note")
	later := NewReminders(c, "c1", 10, c.Log) // as the daemon starts again
	later.Clock = at(besideNow.Add(3 * time.Hour))
	r := newWaking(&Waker{Core: c, Scope: "c1", Reminders: later, Clock: later.Clock, target: newer})
	if err := r.remind(ctx); err != nil || !r.due {
		t.Fatalf("reminder %d not due for its conversation's reader: %v, %v", n, r.due, err)
	}
	r = newWaking(&Waker{Core: c, Scope: "c1", Reminders: later, Clock: later.Clock})
	if err := r.remind(ctx); err != nil || r.due {
		t.Fatalf("reminder %d due for the own thread's reader: %v, %v", n, r.due, err)
	}
}

// A conversation's reader whose wake, carrying a reminder, is refused as
// busy after the conversation was closed gives the reminder back and tells
// the other readers, as the own thread's has it now.
func TestDroppedConversationWakeTellsOfItsReminders(t *testing.T) {
	ctx := context.Background()
	c, m := conversationReminders(t, 10)
	if err := Begin(ctx, c, "c1"); err != nil {
		t.Fatal(err)
	}
	n := setFrom(t, m, older, "older-note")
	r := newWaking(&Waker{Core: c, Scope: "c1", Reminders: m, Clock: at(besideNow.Add(11 * time.Minute)), Log: c.Log, target: older})
	if err := r.load(ctx); err != nil {
		t.Fatal(err)
	}
	key := fmt.Sprintf("%s~%d", WakeKey(older, 20), older)
	if err := c.Store.Update(ctx, r.carriesReminders(ctx, key, []Reminder{{Number: n}})); err != nil {
		t.Fatal(err)
	}
	r.sending = &wake{to: 20, key: key, text: "pending", reminders: []Reminder{{Number: n}}}
	if err := r.store(ctx); err != nil {
		t.Fatal(err)
	}
	exec(t, c, `UPDATE threads SET state = 'closed' WHERE id = 1`)
	told, end := m.subscribe()
	defer end()
	r.api = wakeSendAPI{send: func(context.Context, control.ThreadID, string) error { return core.ErrBusy }}
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-told:
	default:
		t.Fatal("the other readers were not told of the reminder given back")
	}
	self := newWaking(&Waker{Core: c, Scope: "c1", Reminders: m, Clock: r.w.Clock})
	if err := self.remind(ctx); err != nil || !self.due {
		t.Fatalf("the own thread's reader: due %v, %v", self.due, err)
	}
}

// Each reader is told when a reminder is set, not only one of them.
func TestEveryReaderIsToldOfAReminder(t *testing.T) {
	_, m := conversationReminders(t, 10)
	a, endA := m.subscribe()
	b, endB := m.subscribe()
	defer endA()
	endB()
	setFrom(t, m, older, "note")
	select {
	case <-a:
	default:
		t.Fatal("a reader was not told")
	}
	select {
	case <-b:
		t.Fatal("an ended subscription was told")
	default:
	}
}

// A session cancels its own thread's reminders, and the own thread also
// those set before reminders kept their thread; another thread's is
// refused as one that is not there, in the same words.
func TestCancelOnlyOwnReminders(t *testing.T) {
	ctx := context.Background()
	c, m := conversationReminders(t, 10)
	mine := setFrom(t, m, older, "older-secret")
	ours := setFrom(t, m, own, "own-secret")
	legacy, err := m.Remind(ctx, control.RemindRequest{Delay: 600, Note: "legacy-secret"})
	if err != nil {
		t.Fatal(err)
	}
	cancel := func(by control.ThreadID, n int64) error {
		_, err := m.remindFrom(ctx, control.RemindRequest{Cancel: n}, reminderOrigin{thread: by})
		return err
	}
	missing := cancel(newer, 999)
	if missing == nil {
		t.Fatal("cancelled a reminder that is not there")
	}
	for _, c := range []struct {
		by control.ThreadID
		n  int64
	}{{newer, mine}, {newer, ours}, {newer, legacy.Number}, {older, ours}, {older, legacy.Number}, {own, mine}} {
		err := cancel(c.by, c.n)
		if err == nil {
			t.Fatalf("thread %d cancelled reminder %d of another thread", c.by, c.n)
		}
		if want := strings.Replace(missing.Error(), "999", fmt.Sprint(c.n), 1); err.Error() != want {
			t.Fatalf("thread %d cancelling reminder %d: %q, want %q as for one that is not there", c.by, c.n, err, want)
		}
		if strings.Contains(err.Error(), "secret") {
			t.Fatalf("a refusal shows a note: %v", err)
		}
	}
	for _, c := range []struct {
		by control.ThreadID
		n  int64
	}{{older, mine}, {own, ours}, {own, legacy.Number}} {
		if err := cancel(c.by, c.n); err != nil {
			t.Fatalf("thread %d cancelling its reminder %d: %v", c.by, c.n, err)
		}
	}
	if err := cancel(older, mine); err == nil {
		t.Fatal("cancelled a reminder twice")
	}
	// A new own thread, after the last one was closed, has the reminders of
	// the last one.
	carried := setFrom(t, m, own, "kept")
	exec(t, c, `UPDATE threads SET state = 'closed' WHERE id = 5`, `INSERT INTO threads (id, scope, key, started_by, state, confined, kind, workspace, created_at, updated_at)
		VALUES (6, 'c1', 'k6', 'p', 'idle', true, 'supervisor', '/root/confined/6', 0, 0)`)
	if err := cancel(own, carried); err == nil {
		t.Fatal("a closed own thread cancelled")
	}
	if err := cancel(6, carried); err != nil {
		t.Fatalf("the new own thread cancelling the last one's reminder: %v", err)
	}
	// A look-up or an ordinary thread has no reminders.
	if err := cancel(lookUp, 999); err == nil {
		t.Fatal("a look-up cancelled")
	}
	if _, err := m.remindFrom(ctx, control.RemindRequest{Delay: 600, Note: "n"}, reminderOrigin{thread: worker}); err == nil {
		t.Fatal("an ordinary thread set a reminder")
	}
}

// A conversation's reminder wakes the own thread once the conversation is
// closed, failed or gone, and that wake lists it with its note: the current
// own thread may cancel it then, and before it may not; no other thread may
// (#2919).
func TestOwnThreadCancelsHandedOverReminders(t *testing.T) {
	for _, state := range []string{"closed", "failed", "removed", "deleted"} {
		t.Run(state, func(t *testing.T) {
			ctx := context.Background()
			c, m := conversationReminders(t, 10)
			cancel := func(by control.ThreadID, n int64) error {
				_, err := m.remindFrom(ctx, control.RemindRequest{Cancel: n}, reminderOrigin{thread: by})
				return err
			}
			theirs := setFrom(t, m, older, "older-secret")
			// Refused as one that is not there, in the same words.
			refused := func(by control.ThreadID, who string) {
				t.Helper()
				if err := cancel(by, theirs); err == nil {
					t.Fatalf("%s cancelled the reminder", who)
				} else if want := fmt.Sprintf("remind: no open reminder %d of this thread", theirs); err.Error() != want {
					t.Fatalf("%s cancelling the reminder: %q, want %q", who, err, want)
				}
			}
			refused(own, "the own thread, with the conversation open,")
			if state == "deleted" {
				exec(t, c, `DELETE FROM threads WHERE id = 1`)
			} else {
				exec(t, c, fmt.Sprintf(`UPDATE threads SET state = '%s' WHERE id = 1`, state))
			}
			if text := prepared(t, c, m, 0, besideNow.Add(time.Hour)); !strings.Contains(text, "older-secret") {
				t.Fatalf("the own thread's wake does not give the conversation's reminder:\n%s", text)
			}
			refused(newer, "another conversation")
			// A former own thread does not.
			exec(t, c, `INSERT INTO threads (id, scope, key, started_by, state, confined, kind, workspace, created_at, updated_at)
				VALUES (3, 'c1', 'k3', 'p', 'closed', true, 'supervisor', '/root/confined/3', 0, 0)`)
			refused(3, "a former own thread")
			if err := cancel(own, theirs); err != nil {
				t.Fatalf("the own thread cancelling a %s conversation's reminder: %v", state, err)
			}
			if mine, others, err := m.open(ctx, 0); err != nil || len(mine)+len(others) != 0 {
				t.Fatalf("open after the cancel: %v, %v, %v", mine, others, err)
			}
			if err := cancel(own, theirs); err == nil {
				t.Fatal("cancelled a reminder twice")
			}
		})
	}
}

// One more than reminders_max open in the scope is refused, whichever
// thread sets it, and so is one more than half of it set by the
// conversations together, closed ones too.
func TestReminderCapOfTheScope(t *testing.T) {
	ctx := context.Background()
	c, m := conversationReminders(t, 4)
	try := func(id control.ThreadID) error {
		_, err := m.remindFrom(ctx, control.RemindRequest{Delay: 600, Note: "n"}, reminderOrigin{thread: id})
		return err
	}
	setFrom(t, m, older, "a")
	setFrom(t, m, newer, "b")
	if err := try(older); err == nil || !strings.Contains(err.Error(), "half") {
		t.Fatalf("a third conversation reminder of 4: %v", err)
	}
	exec(t, c, `UPDATE threads SET state = 'closed' WHERE id = 1`)
	if err := try(newer); err == nil {
		t.Fatal("a closed conversation's reminder left the conversations' share")
	}
	setFrom(t, m, own, "c")
	if _, err := m.Remind(ctx, control.RemindRequest{Delay: 600, Note: "d"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []control.ThreadID{own, newer} {
		if err := try(id); err == nil || !strings.Contains(err.Error(), "4 reminders are open already") {
			t.Fatalf("a fifth reminder of 4 from thread %d: %v", id, err)
		}
	}
	// The own thread may fill what the conversations leave.
	_, m2 := conversationReminders(t, 3)
	for i := 0; i < 3; i++ {
		setFrom(t, m2, own, "o")
	}
	if _, err := m2.remindFrom(ctx, control.RemindRequest{Delay: 600, Note: "n"}, reminderOrigin{thread: older}); err == nil {
		t.Fatal("a fourth reminder of 3")
	}
}

// A person's decision of a request that a conversation made reaches that
// conversation's reader alone: approved, refused, and approved but not
// run. One in a conversation that was closed then reaches the own
// thread's, as one in the own thread does; one in a look-up none.
func TestDecisionsComeBackToTheirConversation(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Idle, control.Idle)
	exec(t, c, `INSERT INTO events (pos, scope, thread, thread_id, time, kind, data) VALUES
		(30, 'c1', '', 8, 0, 'state', '{"session":0,"from":"idle","to":"closed","reason":"closed"}')`,
		`UPDATE threads SET state = 'closed' WHERE id = 8`)
	readers := map[control.ThreadID]*waking{}
	for _, id := range []control.ThreadID{0, older, newer} {
		readers[id] = newWaking(&Waker{Core: c, Scope: "c1", Log: c.Log, Clock: at(besideNow), target: id})
	}
	decided := func(pos uint64, id control.ThreadID, kind control.EventKind, outcome string) control.Event {
		return control.Event{Pos: pos, Scope: "c1", Thread: id, Kind: kind, Data: []byte(`{"number":1,"outcome":"` + outcome + `"}`)}
	}
	for i, d := range []struct {
		e    control.Event
		want control.ThreadID // the reader, -1 for none
	}{
		{decided(10, older, ProposalAnswered, "run"), older},
		{decided(11, older, ProposalAnswered, "refused"), older},
		{decided(12, older, ProposalAnswered, "failed"), older},
		{decided(13, older, ApprovalAnswered, "approved"), older},
		{decided(14, older, ApprovalAnswered, "refused"), older},
		{decided(20, newer, ProposalAnswered, "run"), newer},
		{decided(40, newer, ProposalAnswered, "failed"), 0}, // after it was closed
		{decided(41, own, ApprovalAnswered, "approved"), 0},
		{decided(42, lookUp, ProposalAnswered, "run"), -1},
		{decided(43, worker, ProposalAnswered, "run"), -1},
	} {
		for id, r := range readers {
			n := len(r.decided)
			if err := r.event(ctx, d.e); err != nil {
				t.Fatal(err)
			}
			if got := len(r.decided) > n; got != (id == d.want) {
				t.Fatalf("decision %d of thread %d: reader %d folded it %v, want it in reader %d", i, d.e.Thread, id, got, d.want)
			}
		}
	}
}

// A closed conversation's reader starts again for a decision it did not
// fold before the daemon stopped, as for a turn end.
func TestClosedConversationReaderStartsForADecision(t *testing.T) {
	ctx := context.Background()
	c := remindStore(t)
	beside(t, c, control.Idle, control.Closed, "")
	if err := Begin(ctx, c, "c1"); err != nil {
		t.Fatal(err)
	}
	exec(t, c, `INSERT INTO supervisor_conversation_wakes (scope, thread, pos, since, retired) VALUES ('c1', 1, 10, 0, 1)`)
	w := &Waker{Core: c, Scope: "c1"}
	if needed, err := w.needsReader(ctx, older); err != nil || needed {
		t.Fatalf("retired reader with nothing to do: %v, %v", needed, err)
	}
	exec(t, c, `INSERT INTO events (pos, scope, thread, thread_id, time, kind, data) VALUES
		(20, 'c1', '', 1, 0, 'state', '{"session":0,"from":"closed","to":"idle","reason":"reopened"}'),
		(21, 'c1', '', 1, 0, 'proposal_answered', '{"number":1,"outcome":"run"}'),
		(22, 'c1', '', 1, 0, 'state', '{"session":0,"from":"idle","to":"closed","reason":"closed"}')`)
	if needed, err := w.needsReader(ctx, older); err != nil || !needed {
		t.Fatalf("a decision while it was open: %v, %v", needed, err)
	}
}
