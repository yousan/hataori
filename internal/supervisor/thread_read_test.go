package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// readSessions is outsideSessions on the store in root, so that a test can
// open it again as a restarted daemon does.
func readSessions(t *testing.T, root string) *Sessions {
	t.Helper()
	os.MkdirAll(filepath.Join(root, "state"), 0o700)
	st, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	log := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	c := &core.Core{Store: st, Machine: &session.Machine{Store: st}, Runner: noDevice{}, Agent: "fake", Log: log,
		People: people.New([]people.Person{{Name: "sv", IDs: []string{ID("c1")}}}, "owner", map[string][]string{"c1": {"sv"}}),
		Scopes: map[string]core.Scope{"c1": {Enabled: true, Owner: "chat"}}}
	return &Sessions{Core: c, Tokens: &recordingTokens{}, Root: "/root", Hataori: "hataori",
		Scopes: map[string]Scope{"c1": {Autonomy: Propose, Repos: []Repo{{Address: "https://example.com/o/listed", Forge: "o/listed"}},
			Limits: Limits{Turns: 12, Sends: 20, Tokens: 2_000_000}}},
		Log: log}
}

// noDevice is a runner whose sessions run on pipes: a read asks it only
// for a terminal.
type noDevice struct{ core.Runner }

func (noDevice) Device(context.Context, int64) string { return "" }

const (
	markedAnswer = "MARKED-ANSWER-a91c"
	cleanAnswer  = "clean answer"
)

// readFixture is supervisor thread 1 and worker thread 2 of c1. Thread 2's
// turn 10, marked by a guest's message, answered markedAnswer, when marked;
// its turn 11, unmarked, answered cleanAnswer after it.
func readFixture(t *testing.T, s *Sessions, marked bool) {
	t.Helper()
	ctx := context.Background()
	svThread(t, s.Core)
	exec(t, s.Core, `INSERT INTO threads (id, scope, key, title, started_by, state, confined, kind, created_at, updated_at)
		VALUES (2, 'c1', 'k2', 'the worker', 'owner', 'idle', 0, 'ordinary', 0, 0)`)
	sessionOf(t, s.Core, 2, 2)
	outside := `[]`
	if marked {
		outside = `[{"kind":"message","id":"guest"}]`
	}
	exec(t, s.Core,
		`INSERT INTO turns (id, session_id, started_by, started_at, ended_at, outside) VALUES (10, 2, 'owner', 0, 1, '`+outside+`')`,
		`INSERT INTO turns (id, session_id, started_by, started_at, ended_at, outside) VALUES (11, 2, 'owner', 2, 3, '[]')`)
	if marked {
		if err := s.Core.Store.Update(ctx, func(tx *store.Tx) error {
			return store.MarkConversation(ctx, tx, 2, "", []control.OutsideText{{Kind: "message", ID: "guest"}})
		}); err != nil {
			t.Fatal(err)
		}
	}
	appendEvents(t, s.Core.Store, 2,
		event("turn_started", map[string]any{"session": 2, "turn": 10, "by": "owner"}),
		event("text", map[string]any{"session": 2, "text": markedAnswer, "final": true}),
		event("turn_ended", map[string]any{"session": 2, "turn": 10, "by": "owner", "outcome": "done", "background": 0}),
		event("turn_started", map[string]any{"session": 2, "turn": 11, "by": "owner"}),
		event("text", map[string]any{"session": 2, "text": cleanAnswer, "final": true}),
		event("turn_ended", map[string]any{"session": 2, "turn": 11, "by": "owner", "outcome": "done", "background": 0}))
}

func event(kind string, data map[string]any) control.Event {
	b, _ := json.Marshal(data)
	return control.Event{Kind: control.EventKind(kind), Data: b}
}

func appendEvents(t *testing.T, st *store.Store, thread control.ThreadID, events ...control.Event) {
	t.Helper()
	ctx := context.Background()
	if err := st.Update(ctx, func(tx *store.Tx) error {
		for _, e := range events {
			e.Thread = thread
			if _, err := tx.Append(ctx, e); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// readThread is read_thread of thread 2, called in supervisor thread 1.
func readThread(t *testing.T, s *Sessions) (string, error) {
	t.Helper()
	return readThreadNumber(t, s, 2)
}

// readThreadNumber is read_thread of thread n, called in supervisor thread 1.
func readThreadNumber(t *testing.T, s *Sessions, n int) (string, error) {
	t.Helper()
	m := &MCP{Dial: func() (control.API, error) { return s.API("c1", 1), nil }, Scope: "c1"}
	return m.call(context.Background(), ToolRead, json.RawMessage(fmt.Sprintf(`{"number":%d}`, n)))
}

func readerMarks(t *testing.T, s *Sessions) []control.OutsideText {
	t.Helper()
	marks, err := store.CurrentMarks(context.Background(), s.Core.Store.DB, 1)
	if err != nil {
		t.Fatal(err)
	}
	return marks
}

var byTurn10 = control.OutsideText{Kind: outsideTurn, ID: "2/10"}

func TestReadThreadMarksReaderBeforeGivingMarkedTurn(t *testing.T) {
	s := readSessions(t, t.TempDir())
	readFixture(t, s, true)
	if marks := readerMarks(t, s); len(marks) != 0 {
		t.Fatalf("reader marked before the read: %v", marks)
	}
	out, err := readThread(t, s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, markedAnswer) || !strings.Contains(out, cleanAnswer) {
		t.Fatalf("read_thread gave %q", out)
	}
	if marks := readerMarks(t, s); !slices.Contains(marks, byTurn10) {
		t.Fatalf("reader's conversation not marked by the turn it read: %v", marks)
	}
	// The thread read keeps its own mark; only the reader's changed.
	var turnMark string
	if err := s.Core.Store.DB.QueryRow(`SELECT outside FROM turns WHERE id = 11`).Scan(&turnMark); err != nil || turnMark != "[]" {
		t.Fatalf("clean turn 11 changed: %q, %v", turnMark, err)
	}
}

func TestReadThreadGivesNothingWhenMarkingFails(t *testing.T) {
	s := readSessions(t, t.TempDir())
	readFixture(t, s, true)
	exec(t, s.Core, `CREATE TRIGGER refuse_marks BEFORE INSERT ON conversation_marks BEGIN SELECT RAISE(ABORT, 'refused for the test'); END`)
	out, err := readThread(t, s)
	if err == nil {
		t.Fatalf("read_thread gave %q without recording the reader's mark", out)
	}
	if out != "" || strings.Contains(err.Error(), markedAnswer) || strings.Contains(err.Error(), cleanAnswer) {
		t.Fatalf("a failed read gave text: %q, %v", out, err)
	}
	if marks := readerMarks(t, s); len(marks) != 0 {
		t.Fatalf("reader marked: %v", marks)
	}
}

// The mark is the producing turn's, so it holds after the read thread's
// conversation was replaced by one with no mark, and after a restart.
func TestReadThreadAttributesTurnAfterReplacementAndRestart(t *testing.T) {
	root := t.TempDir()
	s := readSessions(t, root)
	readFixture(t, s, true)
	exec(t, s.Core, `INSERT INTO sessions (id, thread_id, agent, state, outside_key, created_at, updated_at) VALUES (3, 2, 'fake', 'idle', 'replaced', 0, 0)`)
	if marks, err := store.CurrentMarks(context.Background(), s.Core.Store.DB, 2); err != nil || len(marks) != 0 {
		t.Fatalf("the replacing conversation is marked: %v, %v", marks, err)
	}
	if out, err := readThread(t, s); err != nil || !strings.Contains(out, markedAnswer) {
		t.Fatalf("read after replacement: %q, %v", out, err)
	}
	if marks := readerMarks(t, s); !slices.Contains(marks, byTurn10) {
		t.Fatalf("reader not marked after replacement: %v", marks)
	}

	// A restarted daemon: the store opened again, and a reader whose
	// conversation was replaced too, so it begins unmarked.
	s.Core.Store.Close()
	s = readSessions(t, root)
	exec(t, s.Core, `INSERT INTO sessions (id, thread_id, agent, state, outside_key, created_at, updated_at) VALUES (4, 1, 'fake', 'idle', 'after-restart', 0, 0)`)
	if marks := readerMarks(t, s); len(marks) != 0 {
		t.Fatalf("new reader conversation starts marked: %v", marks)
	}
	if out, err := readThread(t, s); err != nil || !strings.Contains(out, markedAnswer) {
		t.Fatalf("read after restart: %q, %v", out, err)
	}
	if marks := readerMarks(t, s); !slices.Contains(marks, byTurn10) {
		t.Fatalf("reader not marked after restart: %v", marks)
	}
}

// Dropping a successful tool result models a response that never reaches
// the reader. Its committed mark must survive reopening the store, and a
// retry must retain both that producer and any earlier unrelated mark.
func TestReadThreadDiscardedResultKeepsMarkAfterRestart(t *testing.T) {
	root := t.TempDir()
	s := readSessions(t, root)
	readFixture(t, s, true)
	exec(t, s.Core, `INSERT INTO sessions (id, thread_id, agent, state, outside_key, created_at, updated_at) VALUES (3, 2, 'fake', 'idle', 'replaced', 0, 0)`)
	prior := control.OutsideText{Kind: "file", ID: "earlier-read"}
	if err := s.Core.Store.Update(context.Background(), func(tx *store.Tx) error {
		return store.MarkConversation(context.Background(), tx, 1, "", []control.OutsideText{prior})
	}); err != nil {
		t.Fatal(err)
	}
	// Deliberately discard the result instead of handing it to an agent.
	if _, err := readThread(t, s); err != nil {
		t.Fatal(err)
	}
	if err := s.Core.Store.Close(); err != nil {
		t.Fatal(err)
	}
	s = readSessions(t, root)
	check := func(when string) {
		t.Helper()
		marks := readerMarks(t, s)
		if len(marks) != 2 || !slices.Contains(marks, prior) || !slices.Contains(marks, byTurn10) {
			t.Fatalf("%s: reader marks %v, want earlier mark and original producer %v", when, marks, byTurn10)
		}
	}
	check("after discarding the response and reopening the store")
	if out, err := readThread(t, s); err != nil || !strings.Contains(out, markedAnswer) {
		t.Fatalf("retry: %q, %v", out, err)
	}
	check("after retry")
}

func TestReadThreadWithoutMarkedTurnRecordsNothing(t *testing.T) {
	s := readSessions(t, t.TempDir())
	readFixture(t, s, false)
	out, err := readThread(t, s)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Core.As(Caller("c1", 1, Propose)).Thread(context.Background(), 2, DefaultOutputMax+1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if today := detail(d, DefaultOutputMax); out != today {
		t.Fatalf("read_thread gave\n%s\nwant what it gives today\n%s", out, today)
	}
	var n int
	if err := s.Core.Store.DB.QueryRow(`SELECT count(*) FROM conversation_marks`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d marks recorded, %v", n, err)
	}
}

// An open question, its choices and a proposal are given through the same
// gate as the output: a marked turn's question marks the reader.
func TestReadThreadMarksReaderForMarkedQuestion(t *testing.T) {
	s := readSessions(t, t.TempDir())
	readFixture(t, s, false)
	exec(t, s.Core,
		`UPDATE threads SET state = 'waiting' WHERE id = 2`,
		`INSERT INTO turns (id, session_id, started_by, started_at, outside) VALUES (12, 2, 'owner', 4, '[{"kind":"file","id":"f"}]')`,
		`INSERT INTO requests (session_id, request, handle, text, choices, state, opened_at) VALUES (2, 'q1', '`+string(session.RequestHandle(2, "q1"))+`', 'MARKED-QUESTION', '["MARKED-CHOICE"]', 'open', 0)`)
	appendEvents(t, s.Core.Store, 2,
		event("turn_started", map[string]any{"session": 2, "turn": 12, "by": "owner"}),
		event("request", map[string]any{"session": 2, "request": string(session.RequestHandle(2, "q1")), "approval": false, "text": "MARKED-QUESTION", "choices": []string{"MARKED-CHOICE"}}))
	out, err := readThread(t, s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "MARKED-QUESTION") || !strings.Contains(out, "MARKED-CHOICE") {
		t.Fatalf("read_thread gave %q", out)
	}
	if marks := readerMarks(t, s); !slices.Equal(marks, []control.OutsideText{{Kind: outsideTurn, ID: "2/12"}}) {
		t.Fatalf("reader marks %v, want only turn 12's", marks)
	}
}

// An interrupt approval is asked in the reader's own thread, and its event
// names the target's running turn, a turn of another thread. The reason is
// the asking thread's own text, so the read of that thread is attributed to
// the turn open there and does not fail on the target's turn.
func TestReadThreadOfApprovalThreadAttributesAskingTurn(t *testing.T) {
	s := readSessions(t, t.TempDir())
	readFixture(t, s, false)
	handle := "approval-0123456789abcdef"
	exec(t, s.Core,
		`INSERT INTO turns (id, session_id, started_by, started_at, outside) VALUES (20, 1, 'owner', 4, '[]')`,
		`INSERT INTO approvals (handle, asks_in, action, target, session_id, turn_id, reason, marked, principal, from_id, state, opened_at)
			VALUES ('`+handle+`', 1, 'interrupt', 2, 2, 11, 'MARKED-REASON', 'MARKED-REASON', 'owner', 'owner', 'open', 0)`)
	appendEvents(t, s.Core.Store, 1,
		event("turn_started", map[string]any{"session": 1, "turn": 20, "by": "owner"}),
		event("approval_asked", map[string]any{"request": handle, "action": "interrupt", "target": 2, "turn": 11, "reason": "MARKED-REASON",
			"outside": []control.OutsideText{{Kind: "message", ID: "guest"}}}))
	out, err := readThreadNumber(t, s, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "MARKED-REASON") {
		t.Fatalf("read_thread gave %q", out)
	}
	if marks := readerMarks(t, s); !slices.Equal(marks, []control.OutsideText{{Kind: outsideTurn, ID: "1/20"}}) {
		t.Fatalf("reader marks %v, want only the asking turn's", marks)
	}
}

// Output that no turn_started precedes is given as it is while nothing of
// the thread is marked, as it was before this layer; it is not turned into
// an empty string.
func TestReadThreadGivesUnattributedOutputOfUnmarkedThread(t *testing.T) {
	s := readSessions(t, t.TempDir())
	readFixture(t, s, false)
	exec(t, s.Core, `INSERT INTO sessions (id, thread_id, agent, state, outside_key, created_at, updated_at) VALUES (3, 2, 'fake', 'idle', '', 0, 0)`)
	appendEvents(t, s.Core.Store, 2, event("text", map[string]any{"session": 3, "text": "BEFORE-ANY-TURN", "final": true}))
	out, err := readThread(t, s)
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Core.As(Caller("c1", 1, Propose)).Thread(context.Background(), 2, DefaultOutputMax+1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "BEFORE-ANY-TURN") || out != detail(d, DefaultOutputMax) {
		t.Fatalf("read_thread gave\n%s\nwant what it gives today\n%s", out, detail(d, DefaultOutputMax))
	}
}

// Once the thread has a marked turn, or a marked conversation of any age,
// the same output is refused: it cannot be attributed, so it is not given.
func TestReadThreadRefusesUnattributedOutputOfMarkedThread(t *testing.T) {
	for name, mark := range map[string]func(*testing.T, *Sessions){
		"marked turn": func(t *testing.T, s *Sessions) { readFixture(t, s, true) },
		"replaced marked conversation": func(t *testing.T, s *Sessions) {
			readFixture(t, s, false)
			if err := s.Core.Store.Update(context.Background(), func(tx *store.Tx) error {
				return store.MarkConversation(context.Background(), tx, 2, "old", []control.OutsideText{{Kind: "message", ID: "guest"}})
			}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := readSessions(t, t.TempDir())
			mark(t, s)
			exec(t, s.Core, `INSERT INTO sessions (id, thread_id, agent, state, outside_key, created_at, updated_at) VALUES (3, 2, 'fake', 'idle', '', 0, 0)`)
			appendEvents(t, s.Core.Store, 2, event("text", map[string]any{"session": 3, "text": "BEFORE-ANY-TURN", "final": true}))
			out, err := readThread(t, s)
			if err == nil || strings.Contains(out, "BEFORE-ANY-TURN") || strings.Contains(err.Error(), "BEFORE-ANY-TURN") {
				t.Fatalf("read_thread gave %q, %v", out, err)
			}
		})
	}
}
