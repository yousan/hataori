package supervisor

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/store"
)

// These are retained-record fixtures, not service or agent output. Only the
// writer's empty-array and nil-slice encodings establish a clean origin.
func TestOpenReminderListStoredProvenance(t *testing.T) {
	for _, tc := range []struct {
		name, outside string
		clean         bool
	}{
		{"empty array", "[]", true},
		{"nil slice", "null", true},
		{"spaced array", " \n[ ]\t", true},
		{"marked", `[{"kind":"message","id":"private-source"}]`, false},
		{"unknown mark", `[{"future":"private-source"}]`, false},
		{"invalid mark", `[null]`, false},
		{"missing", "", false},
		{"malformed", "[", false},
		{"object", "{}", false},
		{"boolean", "false", false},
		{"number", "0", false},
		{"string", `"[]"`, false},
		{"trailing data", "[] null", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, m := conversationReminders(t, 10)
			n := setFrom(t, m, older, "private-note-marker")
			if _, err := c.Store.DB.Exec(`UPDATE supervisor_reminders SET outside = ? WHERE id = ?`, tc.outside, n); err != nil {
				t.Fatal(err)
			}
			mine, others, err := m.open(context.Background(), older)
			if err != nil || len(mine) != 1 || len(others) != 0 {
				t.Fatalf("open: %v, %v, %v", mine, others, err)
			}
			want := ReminderListEntry{Number: n, Due: besideNow.Add(10 * time.Minute)}
			if tc.clean {
				want.Note = "private-note-marker"
			}
			checkOpenReminderList(t, mine, others, []ReminderListEntry{want}, nil)
			// The other reader cannot see even a known-clean note.
			mine, others, err = m.open(context.Background(), 0)
			if err != nil {
				t.Fatal(err)
			}
			want.Note = ""
			checkOpenReminderList(t, mine, others, nil, []ReminderListEntry{want})
		})
	}
}

func checkOpenReminderList(t *testing.T, open, others []Reminder, wantMine, wantRest []ReminderListEntry) {
	t.Helper()
	mine, rest := projectOpenReminders(open, others)
	if !reflect.DeepEqual(mine, wantMine) || !reflect.DeepEqual(rest, wantRest) {
		t.Fatalf("structured list: %#v, %#v; want %#v, %#v", mine, rest, wantMine, wantRest)
	}
	want := ""
	if len(wantMine) != 0 {
		want += "\nOpen reminders:\n"
	}
	for _, r := range wantMine {
		want += r.String()
	}
	if len(wantRest) != 0 {
		want += "\nOpen reminders of other threads of this channel:\n"
	}
	for _, r := range wantRest {
		want += r.String()
	}
	if got := OpenReminders(open, others); got != want {
		t.Fatalf("formatted list: %q; want %q", got, want)
	}
	// Restricted structured entries must contain number/time only, including
	// JSON and diagnostic output; no note or source record may survive.
	for _, entries := range [][]ReminderListEntry{mine, rest} {
		for _, r := range entries {
			if r.Note != "" {
				continue
			}
			b, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(b, &fields); err != nil || len(fields) != 2 || fields["number"] == nil || fields["due"] == nil {
				t.Fatalf("restricted JSON: %s, %v", b, err)
			}
			if diagnostic := fmt.Sprintf("%#v", r); strings.Contains(diagnostic, "private-") {
				t.Fatalf("restricted diagnostic: %s", diagnostic)
			}
		}
	}
}

func TestOpenReminderListRetainsOriginAfterRestart(t *testing.T) {
	ctx := context.Background()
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
	beside(t, c, control.Idle, control.Idle, control.Idle)
	m := NewReminders(c, "c1", 20, c.Log)
	m.Clock = at(besideNow)
	clean := setFrom(t, m, older, "clean-note")
	key := "originating-turn"
	exec(t, c, `INSERT INTO sessions (id, thread_id, agent, state, outside_key, created_at, updated_at)
		VALUES (1, 1, 'fake', 'idle', 'originating-turn', 0, 0), (5, 5, 'fake', 'idle', 'originating-turn', 0, 0)`)
	for _, id := range []control.ThreadID{own, older} {
		if err := c.Store.Update(ctx, func(tx *store.Tx) error {
			return store.MarkConversation(ctx, tx, id, key, []control.OutsideText{{Kind: "message", ID: "private-source"}})
		}); err != nil {
			t.Fatal(err)
		}
	}
	setMarked := func(id control.ThreadID) int64 {
		t.Helper()
		a, err := m.remindFrom(ctx, control.RemindRequest{Delay: 600, Note: "private-note-marker"}, reminderOrigin{thread: id, key: &key})
		if err != nil {
			t.Fatal(err)
		}
		return a.Number
	}
	marked, ownMarked := setMarked(older), setMarked(own)
	other := NewReminders(c, "c2", 10, c.Log)
	if _, err := other.Remind(ctx, control.RemindRequest{Delay: 600, Note: "private-other-scope"}); err != nil {
		t.Fatal(err)
	}
	due := besideNow.Add(10 * time.Minute)
	check := func(target control.ThreadID, wantMine, wantRest []ReminderListEntry) {
		t.Helper()
		mine, rest, err := m.open(ctx, target)
		if err != nil {
			t.Fatal(err)
		}
		checkOpenReminderList(t, mine, rest, wantMine, wantRest)
	}
	conversation := []ReminderListEntry{{Number: clean, Due: due, Note: "clean-note"}, {Number: marked, Due: due}}
	self := []ReminderListEntry{{Number: ownMarked, Due: due}}
	check(older, conversation, self)
	check(0, self, []ReminderListEntry{{Number: clean, Due: due}, {Number: marked, Due: due}})

	// Close and reopen the actual store, then replace both readers' current
	// conversations. The retained originating-turn marks remain authoritative.
	if err := c.Store.Close(); err != nil {
		t.Fatal(err)
	}
	c.Store, err = store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	exec(t, c, `UPDATE sessions SET outside_key = 'replacement'`)
	m = NewReminders(c, "c1", 20, c.Log)
	m.Clock = at(besideNow)
	check(older, conversation, self)
	check(0, self, []ReminderListEntry{{Number: clean, Due: due}, {Number: marked, Due: due}})
	// Marking the new conversation cannot retroactively hide its clean note.
	if err := c.Store.Update(ctx, func(tx *store.Tx) error {
		return store.MarkConversation(ctx, tx, older, "replacement", []control.OutsideText{{Kind: "message", ID: "later-source"}})
	}); err != nil {
		t.Fatal(err)
	}
	check(older, conversation, self)

	// Closing the originating thread transfers ownership as before, while
	// the transferred marked note is still withheld from the own-thread list.
	exec(t, c, `UPDATE threads SET state = 'closed' WHERE id = 1`)
	check(0, append(conversation, self...), nil)
	check(older, nil, []ReminderListEntry{{Number: clean, Due: due}, {Number: marked, Due: due}, {Number: ownMarked, Due: due}})

	// Due selection and delivery still receive the original notes. The clean
	// one comes first, alone; the marked ones in a wake of their own, which
	// must quote both, never their list projection.
	text := prepared(t, c, m, 0, due.Add(time.Minute))
	if strings.Contains(text, "private-note-marker") || !strings.Contains(text, "> clean-note\n") {
		t.Fatalf("due delivery of the clean reminder:\n%s", text)
	}
	exec(t, c, fmt.Sprintf(`UPDATE supervisor_reminders SET state = 'given' WHERE id = %d`, clean))
	text = prepared(t, c, m, 0, due.Add(time.Minute))
	if strings.Count(text, "> private-note-marker\n") != 2 || strings.Contains(text, "clean-note") {
		t.Fatalf("due delivery lost source notes:\n%s", text)
	}
}
