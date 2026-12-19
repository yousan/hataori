package supervisor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// deliveredWake is one Send of a waker: the thread it went to, its key and
// its input.
type deliveredWake struct {
	to  control.ThreadID
	key string
	in  control.Input
}

// deliveringSend is the supervisor's caller whose Send of a wake is
// recorded, thread, input and all. A Send to the conversation home is
// also taken by that thread and starts its turn, as the core and the
// agent would, so that the conversation's reader reads the wake as
// delivered (accepted).
type deliveringSend struct {
	control.API
	store *store.Store
	home  control.ThreadID
	sent  *[]deliveredWake
}

func (a deliveringSend) Send(ctx context.Context, id control.ThreadID, key string, in control.Input, _ control.Busy) error {
	*a.sent = append(*a.sent, deliveredWake{to: id, key: key, in: in})
	if id != a.home {
		return nil
	}
	return a.store.Update(ctx, func(tx *store.Tx) error {
		if _, err := tx.Accept(ctx, "send:c1\x00"+key, fmt.Appendf(nil, `{"thread":%d}`, id)); err != nil {
			return err
		}
		_, err := tx.Append(ctx, control.Event{Thread: id, Kind: "turn_started", Data: fmt.Appendf(nil, `{"session":1,"turn":%d,"by":"owner","key":%q}`, len(*a.sent), key)})
		return err
	})
}

// A clean and a marked reminder of the same conversation, both due when a
// wake is stored and the run ends before it is sent, are each given once
// by the runs after the restart, read from what was stored: the clean one
// in an unmarked wake that lists the marked one as open, the marked one in
// a wake of its own that carries the marks of the turn that set it. They go
// to the conversation that set them, or to the own thread once it is
// closed. Neither is cancelled, and a run after both were given sends
// nothing (#2736).
func TestCleanAndMarkedRemindersStaySeparateAcrossAStoredWakeRestart(t *testing.T) {
	for _, tc := range []struct {
		name   string
		closed bool
	}{
		{name: "conversation"},
		{name: "closed conversation falls back to the own thread", closed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			c := remindStore(t)
			beside(t, c, control.Idle, control.Idle, "")
			exec(t, c, `INSERT INTO supervisor_wakes (scope, pos) VALUES ('c1', 0)`,
				`INSERT INTO events (pos, scope, thread, thread_id, time, kind, data) VALUES (10, 'c1', '', 2, 0, 'turn_ended', '{"outcome":"completion","session":3,"turn":7}')`)
			m := NewReminders(c, "c1", 20, c.Log)
			m.Clock = at(besideNow)
			clean := setFrom(t, m, older, "clean-note")
			key := "originating-turn"
			exec(t, c, `INSERT INTO sessions (id, thread_id, agent, state, outside_key, created_at, updated_at)
				VALUES (1, 1, 'fake', 'idle', 'originating-turn', 0, 0)`)
			if err := c.Store.Update(ctx, func(tx *store.Tx) error {
				return store.MarkConversation(ctx, tx, older, key, markedSource)
			}); err != nil {
				t.Fatal(err)
			}
			a, err := m.remindFrom(ctx, control.RemindRequest{Delay: 600, Note: "marked-note"}, reminderOrigin{thread: older, key: &key})
			if err != nil {
				t.Fatal(err)
			}
			marked := a.Number

			// The reader that gives the reminders, and the wake keys and
			// thread it gives them under.
			var target, to control.ThreadID = older, older
			suffix := "~" + strconv.FormatInt(older, 10)
			if tc.closed {
				exec(t, c, `UPDATE threads SET state = 'closed' WHERE id = 1`)
				target, to, suffix = 0, own, ""
			}
			keyOf := func(n int64) string { return ReminderKey(to, 10, n) + suffix }

			var sent []deliveredWake
			ended := errors.New("the run ends here")
			// run is one run of the reader, from what is stored, a minute
			// after the reminders are due. With stop, it ends once it has
			// stored a wake, before sending it.
			run := func(stop bool) *waking {
				t.Helper()
				w := &Waker{Core: c, Scope: "c1", Owner: "owner", Reminders: m, Log: c.Log, ThreadsMax: 20, target: target,
					Clock: limitClock{at(besideNow.Add(11 * time.Minute))}}
				if stop {
					w.Hook = func(step string) error {
						if step == "stored" {
							return ended
						}
						return nil
					}
				}
				r := newWaking(w)
				r.api = deliveringSend{
					API:   c.As(control.Caller{Principal: "owner", Scopes: []string{"c1"}, May: control.OpRead | control.OpSend, NoAnswer: true}),
					store: c.Store, home: older, sent: &sent,
				}
				if err := r.load(ctx); err != nil {
					t.Fatal(err)
				}
				r.read = 10
				if err := r.remind(ctx); err != nil {
					t.Fatal(err)
				}
				return r
			}
			// stopsStored runs a reader that stores the next wake and ends.
			stopsStored := func(what string) {
				t.Helper()
				if err := run(true).attempt(ctx); err == nil || !strings.Contains(err.Error(), ended.Error()) {
					t.Fatalf("the run storing %s: %v, sent %+v", what, err, sent)
				}
			}

			stopsStored("the first wake")
			if len(sent) != 0 {
				t.Fatalf("sent before the restart: %+v", sent)
			}
			// The run after the restart loads the stored clean wake, unmarked,
			// sends it, and stores the marked reminder's wake.
			r := run(true)
			if r.sending == nil || r.sending.key != keyOf(clean) || len(r.sending.outside) != 0 {
				t.Fatalf("the stored clean wake, loaded: %+v", r.sending)
			}
			for i := 0; ; i++ {
				err := r.attempt(ctx)
				if err != nil && strings.Contains(err.Error(), ended.Error()) {
					break
				}
				if err != nil || i == 2 {
					t.Fatalf("the run storing the marked wake: %v, sent %+v", err, sent)
				}
			}
			if len(sent) != 1 {
				t.Fatalf("sent before the second restart: %+v", sent)
			}
			// The next run loads it with its marks and sends it.
			r = run(false)
			if r.sending == nil || r.sending.key != keyOf(marked) || !slices.Equal(r.sending.outside, markedSource) {
				t.Fatalf("the stored marked wake, loaded: %+v", r.sending)
			}
			for range 3 {
				if err := r.attempt(ctx); err != nil {
					t.Fatal(err)
				}
			}
			// Recovery once more, after both were given: nothing is sent.
			again := run(false)
			if again.sending != nil {
				t.Fatalf("a stored wake left after both were given: %+v", again.sending)
			}
			for range 3 {
				if err := again.attempt(ctx); err != nil {
					t.Fatal(err)
				}
			}

			if len(sent) != 2 {
				t.Fatalf("%d wakes sent, want 2: %+v", len(sent), sent)
			}
			first, second := sent[0], sent[1]
			if first.to != to || first.key != keyOf(clean) || len(first.in.Outside) != 0 ||
				!strings.Contains(first.in.Text, "> clean-note\n") || strings.Contains(first.in.Text, "marked-note") ||
				!strings.Contains(first.in.Text, fmt.Sprintf("\nOpen reminders:\n- %d, due ", marked)) {
				t.Fatalf("the clean reminder's wake, to %d under %s, marked %v:\n%s", first.to, first.key, first.in.Outside, first.in.Text)
			}
			if second.to != to || second.key != keyOf(marked) || !slices.Equal(second.in.Outside, markedSource) ||
				!strings.Contains(second.in.Text, "> marked-note\n") || strings.Contains(second.in.Text, "clean-note") {
				t.Fatalf("the marked reminder's wake, to %d under %s, marked %v:\n%s", second.to, second.key, second.in.Outside, second.in.Text)
			}
			if got := givenReminders(t, c); !slices.Equal(got, []int64{clean, marked}) {
				t.Fatalf("given reminders %v, want %v", got, []int64{clean, marked})
			}
		})
	}
}
