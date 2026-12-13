package core

import (
	"context"
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// stopScope stores an active usage-limit stop of scope s's supervisor.
func stopScope(t *testing.T, k *kinds) {
	t.Helper()
	if _, err := k.core.Store.DB.Exec(`INSERT INTO supervisor_stops (scope, thread, pos, until, known, active) VALUES ('s', 1, 0, 9999999999999, 1, 1)`); err != nil {
		t.Fatal(err)
	}
}

func endStop(t *testing.T, k *kinds) {
	t.Helper()
	if _, err := k.core.Store.DB.Exec(`UPDATE supervisor_stops SET active = 0 WHERE scope = 's'`); err != nil {
		t.Fatal(err)
	}
}

type heldRow struct {
	thread    control.ThreadID
	principal string
	text      string
}

func heldRows(t *testing.T, k *kinds) []heldRow {
	t.Helper()
	rows, err := k.core.Store.DB.Query(`SELECT thread, principal, text FROM supervisor_held WHERE scope = 's' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []heldRow
	for rows.Next() {
		var r heldRow
		if err := rows.Scan(&r.thread, &r.principal, &r.text); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// A person's call that starts a conversation while the supervisor's usage
// limit stops it launches no agent: it is kept, with its file lines, for the
// supervisor's first wake after the stop, as a message to an existing
// conversation is. The conversation's next input after the stop starts its
// agent (#2034).
func TestScopeLimitHoldsConversationStart(t *testing.T) {
	ctx := context.Background()
	k := newKinds(t)
	er := &earlierRunner{fakeRunner: k.runner}
	k.core.Runner = er
	stopScope(t, k)
	caller := control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all}
	in := control.Input{Text: "person's first message", Files: []control.InputFile{{Name: "first.txt", Reason: "unavailable"}}}
	start := func() control.ThreadID {
		t.Helper()
		id, err := k.core.StartConfined(ctx, caller, control.StartRequest{Key: "first-call", Scope: "s", Thread: "first-call", Input: in}, control.KindConversation, InDir(k.dir))
		if err != nil || id == 0 {
			t.Fatalf("start during the stop: %d, %v", id, err)
		}
		return id
	}
	before := k.runner.Calls()
	id := start()
	if len(er.launches) != 0 || k.runner.Calls() != before {
		t.Fatalf("agent launched during the stop: %d launches, calls %q", len(er.launches), k.runner.Calls())
	}
	want := []heldRow{{id, "owner", in.Text + control.FileLines(in.Files)}}
	if got := heldRows(t, k); len(got) != 1 || got[0] != want[0] {
		t.Fatalf("held: %+v, want %+v", got, want)
	}
	if got := k.threadState(t, id); got != control.Asleep {
		t.Fatalf("thread state %s, want asleep", got)
	}
	// The same call again neither starts a second thread nor keeps it twice.
	if again := start(); again != id || len(heldRows(t, k)) != 1 || len(er.launches) != 0 {
		t.Fatalf("repeated call: thread %d, %d held, %d launches", again, len(heldRows(t, k)), len(er.launches))
	}
	// A wake may not take a conversation's start: it is told to try again.
	if _, err := k.core.StartConfined(ctx, control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all, NoAnswer: true},
		control.StartRequest{Key: "wake-call", Scope: "s", Thread: "wake-call", Input: control.Input{Text: "wake"}}, control.KindConversation, InDir(k.dir)); !errors.Is(err, ErrBusy) {
		t.Fatalf("wake's start during the stop: %v, want busy", err)
	}
	// A message in the new conversation during the stop is kept as well.
	owner := k.core.As(caller)
	if err := owner.Send(ctx, id, "second", control.Input{Text: "second message"}, control.Deliver); err != nil {
		t.Fatal(err)
	}
	if got := heldRows(t, k); len(got) != 2 || got[1].thread != id || len(er.launches) != 0 {
		t.Fatalf("message during the stop: held %+v, %d launches", got, len(er.launches))
	}

	endStop(t, k)
	if err := owner.Send(ctx, id, "after", control.Input{Text: "after the stop"}, control.Deliver); err != nil {
		t.Fatalf("message after the stop: %v", err)
	}
	if len(er.launches) != 1 {
		t.Fatalf("launches after the stop: %d, want 1", len(er.launches))
	}
	l := er.launches[0]
	if l.Thread != id || l.Dir != k.dir || !l.Confined || l.Input.Text != "after the stop" || l.Key != "after" {
		t.Fatalf("launch after the stop: %+v", l)
	}
	if got := len(heldRows(t, k)); got != 2 {
		t.Fatalf("held after the stop: %d, want 2 for the wake", got)
	}
}

// A call that starts a conversation during the stop keeps its outside
// sources with its text, as a held message does (#1909): the wake that
// carries it is marked with them.
func TestScopeLimitHeldStartKeepsOutsideSources(t *testing.T) {
	ctx := context.Background()
	k := newKinds(t)
	stopScope(t, k)
	caller := control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all}
	in := control.Input{Text: "quoted", Outside: []control.OutsideText{{Kind: "message", ID: "m1"}}}
	if _, err := k.core.StartConfined(ctx, caller, control.StartRequest{Key: "outside-call", Scope: "s", Thread: "outside-call", Input: in}, control.KindConversation, InDir(k.dir)); err != nil {
		t.Fatal(err)
	}
	var outside string
	if err := k.core.Store.DB.QueryRow(`SELECT outside FROM supervisor_held WHERE scope = 's'`).Scan(&outside); err != nil {
		t.Fatal(err)
	}
	if want := `[{"kind":"message","id":"m1"}]`; outside != want {
		t.Fatalf("held outside: %s, want %s", outside, want)
	}
}

// A call that retries a conversation whose start failed launches nothing
// while the stop lasts either; the thread stays failed, so a later call
// retries it (#2034).
func TestScopeLimitHoldsConversationRetry(t *testing.T) {
	ctx := context.Background()
	k := newKinds(t)
	er := &earlierRunner{fakeRunner: k.runner}
	k.core.Runner = er
	unavailable := errors.New("workspace unavailable")
	w := &retryWorkspaces{err: unavailable}
	k.core.Workspaces = w
	id, err := k.try(control.KindConversation, "failed-start")
	if id == 0 || !errors.Is(err, unavailable) || k.threadState(t, id) != control.Failed {
		t.Fatalf("failed start: thread %d, %v", id, err)
	}
	w.err = nil
	stopScope(t, k)
	caller := control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all}
	in := control.Input{Text: "call again", Files: []control.InputFile{{Name: "again.txt", Reason: "unavailable"}}}
	for range 2 { // the same call twice keeps it once
		if err := k.core.RetryConversation(ctx, caller, id, "retry-call", in); err != nil {
			t.Fatalf("retry during the stop: %v", err)
		}
	}
	if len(er.launches) != 0 || k.threadState(t, id) != control.Failed {
		t.Fatalf("retry during the stop: %d launches, state %s", len(er.launches), k.threadState(t, id))
	}
	want := heldRow{id, "owner", in.Text + control.FileLines(in.Files)}
	if got := heldRows(t, k); len(got) != 1 || got[0] != want {
		t.Fatalf("held: %+v, want %+v", got, want)
	}
	if err := k.core.RetryConversation(ctx, control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all, NoAnswer: true}, id, "wake-retry", control.Input{Text: "wake"}); !errors.Is(err, ErrBusy) {
		t.Fatalf("wake's retry during the stop: %v, want busy", err)
	}

	endStop(t, k)
	if err := k.core.RetryConversation(ctx, caller, id, "later-call", control.Input{Text: "later"}); err != nil {
		t.Fatalf("retry after the stop: %v", err)
	}
	if len(er.launches) != 1 || er.launches[0].Input.Text != "later" {
		t.Fatalf("retry after the stop: %+v", er.launches)
	}
	if got := len(heldRows(t, k)); got != 1 {
		t.Fatalf("held after the stop: %d, want 1", got)
	}
}

// Which reader gives a held message is decided when it is held: those kept
// before the conversation's agent started stay with the supervisor's reader,
// also after the agent starts; only a message kept after it belongs to the
// conversation's reader (#2019).
func TestScopeLimitHeldHomeIsDecidedWhenHeld(t *testing.T) {
	ctx := context.Background()
	k := newKinds(t)
	k.core.Runner = &earlierRunner{fakeRunner: k.runner}
	stopScope(t, k)
	caller := control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all}
	id, err := k.core.StartConfined(ctx, caller, control.StartRequest{Key: "first-call", Scope: "s", Thread: "first-call", Input: control.Input{Text: "start text"}}, control.KindConversation, InDir(k.dir))
	if err != nil || id == 0 {
		t.Fatalf("start during the stop: %d, %v", id, err)
	}
	owner := k.core.As(caller)
	if err := owner.Send(ctx, id, "before", control.Input{Text: "before the agent"}, control.Deliver); err != nil {
		t.Fatal(err)
	}
	// The conversation's agent starts (the runner records its spec).
	if _, err := k.core.Store.DB.Exec(`UPDATE sessions SET spec = 'agent' WHERE thread_id = ?`, int64(id)); err != nil {
		t.Fatal(err)
	}
	if err := owner.Send(ctx, id, "after", control.Input{Text: "after the agent"}, control.Deliver); err != nil {
		t.Fatal(err)
	}
	rows, err := k.core.Store.DB.Query(`SELECT text, home FROM supervisor_held WHERE scope = 's' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]int{}
	for rows.Next() {
		var text string
		var home int
		if err := rows.Scan(&text, &home); err != nil {
			t.Fatal(err)
		}
		got[text] = home
	}
	want := map[string]int{"start text": 0, "before the agent": 0, "after the agent": 1}
	if len(got) != len(want) {
		t.Fatalf("held homes %v, want %v", got, want)
	}
	for text, home := range want {
		if got[text] != home {
			t.Fatalf("held homes %v, want %v", got, want)
		}
	}
}
