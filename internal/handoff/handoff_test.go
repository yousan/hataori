package handoff

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

const thread control.ThreadID = 1

// newStore returns a store holding thread 1 with session 1 and no events.
func newStore(t *testing.T) *store.Store {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(root, store.File)), 0700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, q := range []string{
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (1, 's', 't', 'owner', 'idle', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (1, 1, 'fake', 'idle', 0, 0)`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

// turn records one turn of session 1: its input and the agent's replies,
// the last of them final.
func turn(t *testing.T, st *store.Store, id int64, aside bool, input string, replies ...string) {
	t.Helper()
	ctx := context.Background()
	err := st.Update(ctx, func(tx *store.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO turns (id, session_id, started_by, started_at, aside) VALUES (?, 1, 'owner', 0, ?)`, id, aside); err != nil {
			return err
		}
		ev := func(kind string, data map[string]any) error {
			data["session"] = 1
			b, _ := json.Marshal(data)
			_, err := tx.Append(ctx, control.Event{Thread: thread, Kind: control.EventKind(kind), Data: b})
			return err
		}
		if err := ev("turn_started", map[string]any{"turn": id, "by": "owner"}); err != nil {
			return err
		}
		if err := ev("input", map[string]any{"turn": id, "text": input}); err != nil {
			return err
		}
		for i, r := range replies {
			if err := ev("text", map[string]any{"text": r, "final": i == len(replies)-1}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func compose(t *testing.T, st *store.Store, f Facts) string {
	t.Helper()
	h, err := Compose(context.Background(), st.DB, thread, f)
	if err != nil {
		t.Fatal(err)
	}
	if len(h) > Bytes {
		t.Fatalf("handoff has %d bytes, more than %d", len(h), Bytes)
	}
	return h
}

// in fails unless parts are all in s, in this order.
func in(t *testing.T, s string, parts ...string) {
	t.Helper()
	at := 0
	for _, p := range parts {
		i := strings.Index(s[at:], p)
		if i < 0 {
			t.Fatalf("handoff lacks %q after byte %d:\n%s", p, at, s)
		}
		at += i + len(p)
	}
}

func TestComposeHoldsTheThreadsFacts(t *testing.T) {
	st := newStore(t)
	turn(t, st, 1, false, "Do issue 42: add the frobnicator.", "looking at it", "reply 1")
	turn(t, st, 2, false, "go on", "reply 2")
	turn(t, st, 3, true, "aside question", "aside reply") // an aside is not the thread's work
	turn(t, st, 4, false, "and the tests", "working", "reply 3")
	turn(t, st, 5, false, "push it", "reply 4")
	if _, err := st.DB.Exec(`INSERT INTO requests (session_id, request, handle, approval, text, choices, state, opened_at)
		VALUES (1, 'q0', 'h0', 1, 'Allow rm -rf?', '[]', 'open', 0),
		       (1, 'q1', 'h1', 0, 'Merge now or wait for review?', '["merge","wait"]', 'open', 0),
		       (1, 'q2', 'h2', 0, 'An answered question', '[]', 'answered', 0)`); err != nil {
		t.Fatal(err)
	}

	h := compose(t, st, Facts{Branch: "issue-42-frob", Head: "0123abcd", PullRequest: "#43", PRState: "open", Notes: "notes/42"})
	in(t, h,
		start,
		"Original order:\nDo issue 42: add the frobnicator.\n",
		"Branch: issue-42-frob\n",
		"Head commit: 0123abcd\n",
		"Pull request: #43 (open)\n",
		"Notes directory: notes/42\n",
		"Open question, not answered yet:\nMerge now or wait for review?\nChoices: merge / wait\n",
		"Last replies, oldest first:\n---\nreply 2\n---\nreply 3\n---\nreply 4\n",
		readHistory,
		end,
	)
	for _, no := range []string{"reply 1", "aside", "looking at it", "working", "Allow rm", "answered question", "go on"} {
		if strings.Contains(h, no) {
			t.Errorf("handoff holds %q:\n%s", no, h)
		}
	}
}

// A fact that is absent leaves no heading, label or placeholder behind.
func TestComposeLeavesOutAbsentFacts(t *testing.T) {
	st := newStore(t)
	h := compose(t, st, Facts{})
	if want := start + "\n" + readHistory + end; h != want {
		t.Fatalf("handoff of a thread with no records and no facts:\n%q\nwant\n%q", h, want)
	}

	turn(t, st, 1, false, "the order", "the reply")
	h = compose(t, st, Facts{Branch: "b", PRState: "merged", Head: " \n "})
	for _, no := range []string{"Head commit", "Pull request", "merged", "Notes directory", "Open question", "Choices", "()", ": \n"} {
		if strings.Contains(h, no) {
			t.Errorf("handoff holds %q:\n%s", no, h)
		}
	}
	in(t, h, "Original order:\nthe order\n", "\nBranch: b\n\nLast replies, oldest first:\n---\nthe reply\n", readHistory)
}

// A very long order is cut and kept; long replies are dropped oldest
// first, and the handoff stays within its bound.
func TestComposeStaysWithinItsBound(t *testing.T) {
	st := newStore(t)
	order := "ORDER-START " + strings.Repeat("ő", 10000)
	turn(t, st, 1, false, order, "A"+strings.Repeat("a", 1000))
	turn(t, st, 2, false, "x", "B"+strings.Repeat("b", 1000))
	turn(t, st, 3, false, "y", "C"+strings.Repeat("c", 1000))
	long := strings.Repeat("f", 5000)
	longLine := "Branch: " + strings.Repeat("f", factBytes-len(cutLine)) + cutLine + "\n"
	h := compose(t, st, Facts{Branch: long, Head: long, PullRequest: long, PRState: long, Notes: long})
	in(t, h, "Original order:\nORDER-START ő", cut, "Last replies, oldest first:\n---\nBbbb", "---\nCccc", readHistory, end)
	in(t, h, longLine)
	if strings.Contains(h, "Aaaa") {
		t.Errorf("the oldest reply is kept while the bound drops replies:\n%s", h)
	}
	if !strings.Contains(h, strings.Repeat("ő", 1000)) {
		t.Error("the order is not kept")
	}

	// The newest reply alone is longer than what is left: it is cut, and
	// no older reply is kept.
	turn(t, st, 4, false, "z", "D"+strings.Repeat("d", 20000))
	h = compose(t, st, Facts{Branch: long})
	in(t, h, "Original order:\nORDER-START", "Last replies, oldest first:\n---\nDddd", cut+"\n", readHistory, end)
	if strings.Contains(h, "Cccc") {
		t.Errorf("an older reply is kept after a cut newer one:\n%s", h)
	}
}

func TestComposeSaysTheHistoryCanBeRead(t *testing.T) {
	st := newStore(t)
	turn(t, st, 1, false, "the order", "the reply")
	h := compose(t, st, Facts{Branch: "b"})
	if !strings.Contains(h, "The thread's full history is kept by hataori: read it yourself when you need details that are not here") {
		t.Fatalf("handoff lacks the sentence about reading the history:\n%s", h)
	}
}

const lastInputHeading = "Last input, not answered:\n"

// The input the failed last turn did not answer follows the last replies.
func TestComposeHoldsTheLastInputNotAnswered(t *testing.T) {
	st := newStore(t)
	turn(t, st, 1, false, "the order", "reply 1")
	turn(t, st, 2, false, "an earlier input", "reply 2")
	turn(t, st, 3, false, "and now push it") // failed: no reply
	h := compose(t, st, Facts{Branch: "b"})
	in(t, h, "Original order:\nthe order\n", "Last replies, oldest first:\n---\nreply 1\n---\nreply 2\n",
		"\n"+lastInputHeading+"and now push it\n", readHistory, end)
	if strings.Contains(h, "an earlier input") {
		t.Errorf("handoff holds an answered input:\n%s", h)
	}
}

// No section when the last input has a final reply, or when the only
// unanswered input is the original order.
func TestComposeLeavesOutAnAnsweredLastInput(t *testing.T) {
	st := newStore(t)
	turn(t, st, 1, false, "the order") // the order alone, not answered
	if h := compose(t, st, Facts{}); strings.Contains(h, lastInputHeading) {
		t.Errorf("the original order is also taken as the last input:\n%s", h)
	}

	st = newStore(t)
	turn(t, st, 1, false, "the order", "reply 1")
	turn(t, st, 2, false, "go on", "reply 2")
	if h := compose(t, st, Facts{}); strings.Contains(h, lastInputHeading) || strings.Contains(h, "go on") {
		t.Errorf("an answered last input is taken as not answered:\n%s", h)
	}
}

// An aside's input is not the last input, and an aside's reply does not
// answer the thread's input.
func TestComposeSkipsAsidesForTheLastInput(t *testing.T) {
	st := newStore(t)
	turn(t, st, 1, false, "the order", "reply 1")
	turn(t, st, 2, true, "aside question") // an aside, not answered
	if h := compose(t, st, Facts{}); strings.Contains(h, lastInputHeading) || strings.Contains(h, "aside") {
		t.Errorf("an aside input is taken as the last input:\n%s", h)
	}

	turn(t, st, 3, false, "the failed input")
	turn(t, st, 4, true, "another aside", "aside reply")
	h := compose(t, st, Facts{})
	in(t, h, "\n"+lastInputHeading+"the failed input\n", readHistory)
	if strings.Contains(h, "aside") {
		t.Errorf("handoff holds an aside:\n%s", h)
	}
}

// A very long last input is cut to its share, and the handoff stays within
// its bound even when every other part is at its cap.
func TestComposeClipsTheLastInput(t *testing.T) {
	st := newStore(t)
	turn(t, st, 1, false, "the order", "reply 1")
	turn(t, st, 2, false, "INPUT-START "+strings.Repeat("ő", 10000))
	h := compose(t, st, Facts{})
	in(t, h, "Last replies, oldest first:\n---\nreply 1\n", "\n"+lastInputHeading+"INPUT-START ő", cut+"\n", readHistory, end)
	i := strings.Index(h, lastInputHeading) + len(lastInputHeading)
	if j := strings.Index(h[i:], cut); j > inputBytes-len(cut) {
		t.Errorf("the last input keeps %d bytes, more than its share %d", j, inputBytes)
	}

	// Everything else at its cap: the last input is cut to what is left,
	// before any reply, and the bound still holds.
	st = newStore(t)
	turn(t, st, 1, false, "ORDER "+strings.Repeat("o", 10000), "R"+strings.Repeat("r", 5000))
	turn(t, st, 2, false, "INPUT-START "+strings.Repeat("i", 10000))
	long := strings.Repeat("é", 5000)
	if _, err := st.DB.Exec(`INSERT INTO requests (session_id, request, handle, approval, text, choices, state, opened_at)
		VALUES (1, 'q1', 'h1', 0, ?, ?, 'open', 0)`, long, `["`+long+`","`+long+`"]`); err != nil {
		t.Fatal(err)
	}
	h = compose(t, st, Facts{Branch: long, Head: long, PullRequest: long, PRState: long, Notes: long})
	in(t, h, "Original order:\nORDER ", "Open question, not answered yet:\n", "\n"+lastInputHeading+"INPUT-START i", readHistory, end)
}
