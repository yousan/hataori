package supervisor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/store"
)

type scopeReminderDelivery struct {
	scope  string
	target control.ThreadID
	sentWake
}

type scopeReminderSender struct {
	control.API
	scope string
	sent  *[]scopeReminderDelivery
}

func (a scopeReminderSender) Send(_ context.Context, target control.ThreadID, key string, in control.Input, _ control.Busy) error {
	*a.sent = append(*a.sent, scopeReminderDelivery{a.scope, target, sentWake{key, in}})
	return nil
}

// These are application-owned normalized facts, not simulated service output.
// Both scopes share one retained store, as they do in a daemon, but have
// distinct own threads, reminder bodies and event positions.
func TestMarkedReminderScopesStayIsolatedAfterRestart(t *testing.T) {
	for _, order := range []struct {
		name    string
		indices []int
	}{
		{"marked first", []int{0, 1}},
		{"clean first", []int{1, 0}},
	} {
		t.Run(order.name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "state"), 0o700); err != nil {
				t.Fatal(err)
			}
			var c *core.Core
			reopen := func() {
				t.Helper()
				if c != nil {
					if err := c.Store.Close(); err != nil {
						t.Fatal(err)
					}
				}
				st, err := store.Open(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				c = &core.Core{Store: st, Log: slog.New(slog.DiscardHandler)}
			}
			reopen()
			t.Cleanup(func() { c.Store.Close() })
			facts := []struct {
				scope   string
				own     control.ThreadID
				worker  control.ThreadID
				note    string
				outside []control.OutsideText
				end     control.Event
				number  int64
			}{
				{scope: "c1", own: own, worker: worker, note: "marked-scope-reminder", outside: markedSource},
				{scope: "c2", own: 15, worker: 12, note: "clean-scope-reminder"},
			}
			beside(t, c, control.Idle, "", "")
			exec(t, c,
				`INSERT INTO threads (id, scope, key, started_by, state, confined, kind, workspace, created_at, updated_at)
				 VALUES (15, 'c2', 'k15', 'p', 'idle', 1, 'supervisor', '', 0, 0),
				        (12, 'c2', 'k12', 'p', 'idle', 0, 'ordinary', '', 0, 0)`)
			persistEvent := func(e control.Event) {
				t.Helper()
				_, err := c.Store.DB.ExecContext(ctx, `INSERT INTO events (pos, scope, thread, thread_id, time, kind, data)
					VALUES (?, ?, '', ?, ?, ?, ?)`, e.Pos, e.Scope, int64(e.Thread), besideNow.UnixMilli(), string(e.Kind), string(e.Data))
				if err != nil {
					t.Fatal(err)
				}
			}
			for i := range facts {
				f := &facts[i]
				if err := Begin(ctx, c, f.scope); err != nil {
					t.Fatal(err)
				}
				key := "originating-turn"
				_, err := c.Store.DB.ExecContext(ctx, `INSERT INTO sessions (thread_id, agent, state, outside_key, created_at, updated_at)
					VALUES (?, 'fake', 'idle', ?, 0, 0)`, int64(f.own), key)
				if err != nil {
					t.Fatal(err)
				}
				if len(f.outside) != 0 {
					if err := c.Store.Update(ctx, func(tx *store.Tx) error {
						return store.MarkConversation(ctx, tx, f.own, key, f.outside)
					}); err != nil {
						t.Fatal(err)
					}
				}
				m := NewReminders(c, f.scope, 20, c.Log)
				m.Clock = at(besideNow)
				a, err := m.remindFrom(ctx, control.RemindRequest{Delay: 600, Note: f.note}, reminderOrigin{thread: f.own, key: &key})
				if err != nil {
					t.Fatal(err)
				}
				f.number = a.Number
				f.end = turnEnd(uint64(10*(i+1)), f.own)
				f.end.Scope = f.scope
				persistEvent(f.end)
			}

			var sent []scopeReminderDelivery
			reader := func(i int) *waking {
				t.Helper()
				f := facts[i]
				m := NewReminders(c, f.scope, 20, c.Log)
				m.Clock = at(besideNow.Add(11 * time.Minute))
				r := newWaking(&Waker{Core: c, Scope: f.scope, Owner: "owner", Reminders: m,
					Log: c.Log, ThreadsMax: 20, Clock: at(besideNow.Add(11 * time.Minute))})
				r.api = scopeReminderSender{c.As(control.Caller{Principal: "owner", Scopes: []string{f.scope}, May: control.OpRead | control.OpSend, NoAnswer: true}), f.scope, &sent}
				if err := r.load(ctx); err != nil {
					t.Fatal(err)
				}
				if err := r.remind(ctx); err != nil {
					t.Fatal(err)
				}
				return r
			}
			checkReminder := func(i int, state, key string) {
				t.Helper()
				f := facts[i]
				var gotState, gotKey string
				if err := c.Store.DB.QueryRowContext(ctx, `SELECT state, coalesce(wake, '') FROM supervisor_reminders WHERE scope = ? AND id = ?`,
					f.scope, f.number).Scan(&gotState, &gotKey); err != nil {
					t.Fatal(err)
				}
				if gotState != state || gotKey != key {
					t.Fatalf("%s reminder: state/key %q/%q, want %q/%q", f.scope, gotState, gotKey, state, key)
				}
			}
			checkDelivery := func(i int, got scopeReminderDelivery, key, note string, outside []control.OutsideText) {
				t.Helper()
				f := facts[i]
				if got.scope != f.scope || got.target != f.own || got.key != key || !slices.Equal(got.in.Outside, outside) ||
					!strings.Contains(got.in.Text, note) || strings.Contains(got.in.Text, facts[1-i].note) {
					t.Fatalf("scope isolation: %s wants target %d, key %s, note %q, marks %v; got %+v", f.scope, f.own, key, note, outside, got)
				}
			}

			// Restart with due reminders, materialize both wakes through attempt,
			// then stop after storage and before either Send is accepted.
			reopen()
			stopped := errors.New("fixture stops after storing the wake")
			for _, i := range order.indices {
				r := reader(i)
				if err := r.event(ctx, facts[i].end); err != nil {
					t.Fatal(err)
				}
				r.w.Hook = func(step string) error {
					if step == "stored" {
						return stopped
					}
					return nil
				}
				if err := r.attempt(ctx); err == nil || !strings.Contains(err.Error(), stopped.Error()) {
					t.Fatalf("store %s: %v", facts[i].scope, err)
				}
				checkReminder(i, "open", ReminderKey(facts[i].own, facts[i].end.Pos, facts[i].number))
			}
			if len(sent) != 0 {
				t.Fatalf("sent before reopening stored wakes: %+v", sent)
			}

			// Rebuild both readers from disk. Delivery of one must leave the
			// other reminder attached to its own pending wake, unconsumed.
			reopen()
			for n, i := range order.indices {
				f := facts[i]
				r := reader(i)
				if r.sending == nil {
					t.Fatalf("%s lost its stored wake", f.scope)
				}
				if err := r.event(ctx, f.end); err != nil {
					t.Fatal(err)
				}
				if err := r.attempt(ctx); err != nil {
					t.Fatal(err)
				}
				if len(sent) != n+1 {
					t.Fatalf("delivery count %d, want %d", len(sent), n+1)
				}
				key := ReminderKey(f.own, f.end.Pos, f.number)
				checkDelivery(i, sent[n], key, "> "+f.note+"\n", f.outside)
				checkReminder(i, "given", key)
				other := facts[1-i]
				state := "open"
				if n == 1 {
					state = "given"
				}
				checkReminder(1-i, state, ReminderKey(other.own, other.end.Pos, other.number))
			}

			// Replay retained positions after another real reopen, in reverse
			// order. Neither a consumed reminder nor its old event wakes again.
			reopen()
			for n := len(order.indices) - 1; n >= 0; n-- {
				i := order.indices[n]
				f := facts[i]
				r := reader(i)
				if r.pos != f.end.Pos || r.sending != nil || r.due {
					t.Fatalf("%s retained position/wake/due: %d/%+v/%v", f.scope, r.pos, r.sending, r.due)
				}
				if err := r.event(ctx, f.end); err != nil {
					t.Fatal(err)
				}
				if err := r.attempt(ctx); err != nil {
					t.Fatal(err)
				}
				if len(sent) != 2 {
					t.Fatalf("duplicate delivery after replay: %+v", sent)
				}
			}
			// Both scopes' ordinary subsequent worker wakes stay unmarked and
			// contain neither reminder body, including in the formerly marked scope.
			for i, f := range facts {
				r := reader(i)
				e := turnEnd(uint64(30+10*i), f.worker)
				e.Scope = f.scope
				persistEvent(e)
				if err := r.event(ctx, e); err != nil {
					t.Fatal(err)
				}
				if err := r.attempt(ctx); err != nil {
					t.Fatal(err)
				}
				if len(sent) != 3+i {
					t.Fatalf("ordinary delivery count %d, want %d", len(sent), 3+i)
				}
				got := sent[2+i]
				checkDelivery(i, got, WakeKey(f.own, e.Pos), fmt.Sprintf("Thread %d\n", f.worker), nil)
				if strings.Contains(got.in.Text, f.note) {
					t.Fatalf("ordinary wake retained reminder body: %+v", got)
				}
			}
		})
	}
}
