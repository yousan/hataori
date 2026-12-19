package supervisor

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// A wake whose conversation was marked by outside text is told of to the
// person's resumed conversation without its answer: its line names the
// wake's time, threads and reminders, and says it was marked. An unmarked
// wake beside it is still quoted, and reading the lines marks nothing
// (design, section 7.1, "Text by others", rule 4; #2921).
func TestAnsweredDoesNotQuoteAMarkedWake(t *testing.T) {
	ctx := context.Background()
	s, _ := layerSessions(t, &bytes.Buffer{})
	c := s.Core
	svThread(t, c)
	const (
		markedAnswer   = "MARKED-ANSWER-7f3c from the outside text"
		unmarkedAnswer = "QUOTED-ANSWER-41aa"
	)
	startedAt := func(turn int64) int64 { return 1_700_000_000_000 + turn*60_000 }
	pos := 0
	event := func(kind, data string) {
		t.Helper()
		pos++
		exec(t, c, fmt.Sprintf(`INSERT INTO events (pos, scope, thread, thread_id, time, kind, data) VALUES (%d, 'c1', 'k1', 1, 0, '%s', '%s')`, pos, kind, data))
	}
	// wake runs one wake's turn in a conversation of its own, as the waker
	// does: the session's outside_key is the wake's key while it runs.
	wake := func(turn int64, key, digest, answer string, mark bool) {
		t.Helper()
		exec(t, c, fmt.Sprintf(`UPDATE sessions SET outside_key = '%s' WHERE id = 1`, key),
			fmt.Sprintf(`INSERT INTO turns (id, session_id, started_by, trigger, started_at, aside) VALUES (%d, 1, 'caller', '%s', %d, 1)`,
				turn, key, startedAt(turn)))
		event("input", fmt.Sprintf(`{"turn":%d,"key":"%s","text":%q}`, turn, key, digest))
		event("turn_started", fmt.Sprintf(`{"turn":%d,"key":"%s","session":1}`, turn, key))
		if mark {
			if err := c.Store.Update(ctx, func(tx *store.Tx) error {
				return store.MarkConversation(ctx, tx, 1, key, []control.OutsideText{{Kind: "message", ID: "outside"}})
			}); err != nil {
				t.Fatal(err)
			}
		}
		event("text", fmt.Sprintf(`{"turn":%d,"text":%q,"final":true}`, turn, answer))
		event("turn_ended", fmt.Sprintf(`{"turn":%d,"outcome":"completion"}`, turn))
		exec(t, c, fmt.Sprintf(`UPDATE turns SET ended_at = 1, status = 'completion' WHERE id = %d`, turn),
			`UPDATE sessions SET outside_key = '' WHERE id = 1`)
	}
	wake(1, WakeKeyPrefix+"1", "Woken.\n\nThread 2: done\n\nReminder 3, due now: look again", markedAnswer, true)
	var outside string
	if err := c.Store.DB.QueryRow(`SELECT outside FROM turns WHERE id = 1`).Scan(&outside); err != nil || outside == "[]" {
		t.Fatalf("the marked wake's turn has no mark: %q, %v", outside, err)
	}
	wake(2, WakeKeyPrefix+"2", "Woken.\n\nThread 4: done", unmarkedAnswer, false)

	var got string
	if err := c.Store.Update(ctx, func(tx *store.Tx) error {
		var err error
		got, err = Answered(ctx, tx, 1)
		if err != nil {
			return err
		}
		// The person's message that is given these lines.
		_, err = tx.ExecContext(ctx, `INSERT INTO turns (id, session_id, started_by, started_at, aside) VALUES (3, 1, 'person', 1, 0)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("want a line for each wake:\n%s", got)
	}
	if strings.Contains(got, "MARKED-ANSWER-7f3c") {
		t.Fatalf("the marked wake's answer is quoted:\n%s", got)
	}
	want := "hataori, meanwhile: the wake of " + time.UnixMilli(startedAt(1)).Format("2006-01-02 15:04 MST") +
		" on thread 2 and reminder 3 was answered in a conversation of its own; its conversation was marked by outside text, so its answer is not quoted."
	if lines[0] != want {
		t.Fatalf("the marked wake's line:\ngot  %s\nwant %s", lines[0], want)
	}
	if !strings.HasSuffix(lines[1], ` on thread 4 was answered in a conversation of its own; its answer began: "`+unmarkedAnswer+`".`) {
		t.Fatalf("the unmarked wake's line:\n%s", lines[1])
	}

	// Reading the lines marks neither the person's conversation nor its turn.
	var marks int
	if err := c.Store.DB.QueryRow(`SELECT count(*) FROM conversation_marks WHERE thread_id = 1 AND key = ''`).Scan(&marks); err != nil {
		t.Fatal(err)
	}
	if err := c.Store.DB.QueryRow(`SELECT outside FROM turns WHERE id = 3`).Scan(&outside); err != nil {
		t.Fatal(err)
	}
	if marks != 0 || outside != "[]" {
		t.Fatalf("the person's conversation was marked: %d marks, turn outside %s", marks, outside)
	}
}
