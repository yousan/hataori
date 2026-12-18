package supervisor

import (
	"context"
	"encoding/json"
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

// These are normalized retained turn/session facts, not agent or service
// output. Replacement uses the existing sessionOf fixture lifecycle; no host
// or provider is started. The clock and synchronous attempts are the barriers.
func TestMarkedReminderRetainsOriginAfterSessionReplacement(t *testing.T) {
	ctx := context.Background()
	// Use a named store so each restart closes and reopens the actual DB.
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	c := &core.Core{Store: st, Log: slog.New(slog.DiscardHandler)}
	t.Cleanup(func() { c.Store.Close() })
	beside(t, c, control.Idle, "", "")
	sessionOf(t, c, own, 5)
	exec(t, c, `UPDATE sessions SET state = 'idle', outside_key = 'originating-turn' WHERE id = 5`,
		`INSERT INTO supervisor_wakes (scope, pos) VALUES ('c1', 0)`,
		`INSERT INTO events (pos, scope, thread, thread_id, time, kind, data)
		 VALUES (10, 'c1', '', 2, 0, 'turn_ended', '{"outcome":"completion","session":3,"turn":7}')`)
	source := []control.OutsideText{{Kind: "message", ID: "replacement-origin-source"}}
	origin := "originating-turn"
	raw, err := json.Marshal(source)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Store.Update(ctx, func(tx *store.Tx) error {
		if err := store.MarkConversation(ctx, tx, own, origin, source); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO turns (id, session_id, started_by, trigger, started_at, ended_at, outside)
			VALUES (7, 5, 'owner', ?, 0, 1, ?)`, origin, string(raw))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	m := NewReminders(c, "c1", 20, c.Log)
	m.Clock = at(besideNow)
	const body = "retained-reminder-body"
	var recordedOrigin string
	if err := c.Store.DB.QueryRow(`SELECT trigger FROM turns WHERE id = 7 AND session_id = 5`).Scan(&recordedOrigin); err != nil {
		t.Fatal(err)
	}
	marked, err := m.remindFrom(ctx, control.RemindRequest{Delay: 600, Note: body}, reminderOrigin{thread: own, key: &recordedOrigin})
	if err != nil {
		t.Fatal(err)
	}
	// Retire the old session, then create an unrelated one in the same thread.
	// Its own new conversation receives none of the originating exchange.
	exec(t, c, `UPDATE sessions SET state = 'closed' WHERE id = 5`)
	sessionOf(t, c, own, 6)
	exec(t, c, `UPDATE sessions SET state = 'idle', outside_key = 'unrelated-clean' WHERE id = 6`)
	if got, err := store.CurrentMarks(ctx, c.Store.DB, own); err != nil || len(got) != 0 {
		t.Fatalf("replacement's current marks: %v, %v", got, err)
	}
	if got, err := store.ConversationMarks(ctx, c.Store.DB, own, origin); err != nil || !slices.Equal(got, source) {
		t.Fatalf("retained originating marks: %v, %v", got, err)
	}
	clean := setFrom(t, m, own, "replacement-clean-note")
	checkOpen := func() {
		t.Helper()
		var state string
		var unclaimed bool
		if err := c.Store.DB.QueryRow(`SELECT state, wake IS NULL FROM supervisor_reminders WHERE id = ?`, marked.Number).Scan(&state, &unclaimed); err != nil {
			t.Fatal(err)
		}
		if state != reminderOpen || !unclaimed {
			t.Fatalf("replacement consumed reminder: state %q, unclaimed %t", state, unclaimed)
		}
	}
	checkOpen()
	var sent []sentWake
	before := markedReminderWaking(t, c, m, 10, &sent)
	before.w.Clock = at(besideNow.Add(9 * time.Minute))
	if err := before.remind(ctx); err != nil {
		t.Fatal(err)
	}
	if err := before.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	if before.due || len(sent) != 0 {
		t.Fatalf("reminder delivered before due: due %t, sent %+v", before.due, sent)
	}
	checkOpen()
	reopen := func() {
		t.Helper()
		if err := c.Store.Close(); err != nil {
			t.Fatal(err)
		}
		c.Store, err = store.Open(ctx, root)
		if err != nil {
			t.Fatal(err)
		}
		m = NewReminders(c, "c1", 20, c.Log)
		m.Clock = at(besideNow)
	}
	reopen()
	checkOpen()
	r := markedReminderWaking(t, c, m, 10, &sent)
	if err := r.load(ctx); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := r.attempt(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(sent) != 2 {
		t.Fatalf("sent %d wakes, want separate clean and marked wakes: %+v", len(sent), sent)
	}
	if first := sent[0]; first.key != ReminderKey(own, 10, clean) || len(first.in.Outside) != 0 ||
		strings.Count(first.in.Text, "> replacement-clean-note\n") != 1 || strings.Contains(first.in.Text, body) ||
		strings.Contains(first.in.Text, source[0].ID) {
		t.Fatalf("clean replacement's wake: %+v", first)
	}
	if second := sent[1]; second.key != ReminderKey(own, 10, marked.Number) || !slices.Equal(second.in.Outside, source) ||
		strings.Count(second.in.Text, "> "+body+"\n") != 1 || strings.Contains(second.in.Text, "replacement-clean-note") {
		t.Fatalf("retained originating turn's wake: %+v", second)
	}
	if got := givenReminders(t, c); !slices.Equal(got, []int64{marked.Number, clean}) {
		t.Fatalf("given reminders %v, want %v", got, []int64{marked.Number, clean})
	}
	// Reopen after delivery and replay the retained position through event,
	// as the waker does on reconnect. Neither reminder may be delivered again.
	reopen()
	again := markedReminderWaking(t, c, m, 10, &sent)
	if err := again.load(ctx); err != nil {
		t.Fatal(err)
	}
	if again.pos != 10 || again.sending != nil {
		t.Fatalf("delivered wake position %d, pending %+v", again.pos, again.sending)
	}
	if err := again.event(ctx, turnEnd(10, worker)); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := again.attempt(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(sent) != 2 {
		t.Fatalf("replayed reminders delivered twice: %+v", sent)
	}
	if got := givenReminders(t, c); !slices.Equal(got, []int64{marked.Number, clean}) {
		t.Fatalf("given reminders after replay: %v", got)
	}
}
