package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// Shut closes a failed session only while it is its thread's newest: one
// that was replaced, as replace does when the agent cannot resume, is
// refused, and the thread, whose new session runs, is left as it is. So is
// an idle session whose last turn left background tasks running, unless the
// turn was stopped, failed longer ago than the background wait or completed
// longer ago than the completed background wait (#2189), and an
// idle session with input or an answer no turn has reported. A closed
// session is not closed again.
func TestShutRefusesAReplacedSession(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "state"), 0o700)
	st, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, q := range []string{
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (1, 's', 't1', 'owner', 'creating', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (1, 1, 'test', 'failed', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (2, 1, 'test', 'creating', 0, 0)`,
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (2, 's', 't2', 'owner', 'failed', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (3, 2, 'test', 'failed', 0, 0)`,
		// A failed session runs no more turns: input left pending in it
		// does not keep it from being closed.
		`INSERT INTO pending_inputs (session_id, data) VALUES (3, '{"text":"left"}')`,
		// Idle, with background tasks left running by its last turn, which
		// completed just now (updated_at below).
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (3, 's', 't3', 'owner', 'idle', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (4, 3, 'test', 'idle', 0, 0)`,
		`INSERT INTO turns (session_id, started_by, started_at, ended_at, status, background) VALUES (4, 'caller', 0, 1, 'completion', 2)`,
		// Idle, with input the core accepted that no turn has reported:
		// one not written to the agent yet, one written.
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (4, 's', 't4', 'owner', 'idle', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (5, 4, 'test', 'idle', 0, 0)`,
		`INSERT INTO pending_inputs (session_id, data, written) VALUES (5, '{"text":"held"}', 0)`,
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (5, 's', 't5', 'owner', 'idle', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (6, 5, 'test', 'idle', 0, 0)`,
		`INSERT INTO pending_inputs (session_id, data, written) VALUES (6, '{"text":"written"}', 1)`,
		// Idle, with an answer the host has not taken.
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (6, 's', 't6', 'owner', 'idle', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (7, 6, 'test', 'idle', 0, 0)`,
		`INSERT INTO pending_inputs (session_id, request, data) VALUES (7, 'r1', '{"text":"yes"}')`,
		// Idle, with no pending input.
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (7, 's', 't7', 'owner', 'idle', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (8, 7, 'test', 'idle', 0, 0)`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	// Idle, with background tasks left running by a turn that failed just
	// now, by one that failed longer ago than the background wait, and by
	// one that was stopped just now; and one interrupted just now that
	// nobody stopped, as by a key at the agent's terminal.
	now := time.Now().UnixMilli()
	// Idle, with background tasks left running by a turn that completed
	// longer ago than the completed background wait, with no news since.
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`UPDATE sessions SET updated_at = ? WHERE id = 4`, []any{now}},
		{`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (12, 's', 't12', 'owner', 'idle', 0, 0)`, nil},
		{`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (13, 12, 'test', 'idle', 0, ?)`, []any{now - session.CompletedBackgroundWait.Milliseconds()}},
		{`INSERT INTO turns (session_id, started_by, started_at, ended_at, status, background) VALUES (13, 'caller', 0, 1, 'completion', 2)`, nil},
	} {
		if _, err := st.DB.Exec(q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	for s, turn := range map[int64]struct {
		reason, stoppedBy string
		updated           int64
	}{9: {"api_error", "", now}, 10: {"api_error", "", now - session.BackgroundWait.Milliseconds()},
		11: {session.ReasonInterrupted, "owner", now}, 12: {session.ReasonInterrupted, "", now}} {
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (?, 's', ?, 'owner', 'idle', 0, 0)`, []any{s - 1, fmt.Sprint("t", s-1)}},
			{`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (?, ?, 'test', 'idle', 0, ?)`, []any{s, s - 1, turn.updated}},
			{`INSERT INTO turns (session_id, started_by, started_at, ended_at, status, reason, background, stopped_by) VALUES (?, 'caller', 0, 1, 'failure', ?, 2, ?)`, []any{s, turn.reason, turn.stoppedBy}},
		} {
			if _, err := st.DB.Exec(q.sql, q.args...); err != nil {
				t.Fatal(err)
			}
		}
	}
	// What Confine gave is taken back when the session is closed, and only
	// then (#871).
	type closed struct {
		thread  control.ThreadID
		session int64
	}
	var unconfined []closed
	unconfine := func(thread control.ThreadID, id int64) { unconfined = append(unconfined, closed{thread, id}) }
	r := &Runner{Store: st, Machine: &session.Machine{Store: st}, Root: root, Unconfine: unconfine}
	state := func(table string, id int) string {
		var s string
		st.DB.QueryRow(`SELECT state FROM `+table+` WHERE id = ?`, id).Scan(&s)
		return s
	}
	if err := r.Shut(ctx, 1, "command"); !errors.Is(err, session.ErrRefused) {
		t.Fatalf("shut of a replaced session: %v, want refused", err)
	}
	if state("threads", 1) != "creating" || state("sessions", 1) != "failed" {
		t.Fatalf("after a refused shut: thread %s, session %s", state("threads", 1), state("sessions", 1))
	}
	if err := r.Shut(ctx, 4, "command"); !errors.Is(err, session.ErrRefused) || state("sessions", 4) != "idle" {
		t.Fatalf("shut of an idle session with background tasks: %v, state %s", err, state("sessions", 4))
	}
	for _, s := range []int{9, 12} {
		if err := r.Shut(ctx, int64(s), "command"); !errors.Is(err, session.ErrRefused) || state("sessions", s) != "idle" {
			t.Fatalf("shut of idle session %d whose last turn did not complete and left background tasks: %v, state %s", s, err, state("sessions", s))
		}
	}
	for _, s := range []int{10, 11, 13} {
		if err := r.Shut(ctx, int64(s), "command"); err != nil || state("sessions", s) != "closed" {
			t.Fatalf("shut of session %d: %v, state %s", s, err, state("sessions", s))
		}
	}
	for _, s := range []int{5, 6, 7} {
		var before int
		st.DB.QueryRow(`SELECT count(*) FROM events`).Scan(&before)
		if err := r.Shut(ctx, int64(s), "command"); !errors.Is(err, session.ErrRefused) {
			t.Fatalf("shut of idle session %d with a pending input: %v, want refused", s, err)
		}
		var rows, after int
		st.DB.QueryRow(`SELECT count(*) FROM pending_inputs WHERE session_id = ?`, s).Scan(&rows)
		st.DB.QueryRow(`SELECT count(*) FROM events`).Scan(&after)
		if state("sessions", s) != "idle" || state("threads", s-1) != "idle" || rows != 1 || after != before {
			t.Fatalf("after a refused shut of session %d: session %s, thread %s, %d pending rows, %d new events",
				s, state("sessions", s), state("threads", s-1), rows, after-before)
		}
	}
	if err := r.Shut(ctx, 8, "command"); err != nil || state("sessions", 8) != "closed" || state("threads", 7) != "closed" {
		t.Fatalf("shut of an idle session with no pending input: %v, session %s", err, state("sessions", 8))
	}
	if err := r.Shut(ctx, 3, "command"); err != nil {
		t.Fatal(err)
	}
	if state("threads", 2) != "closed" || state("sessions", 3) != "closed" {
		t.Fatalf("after shut: thread %s, session %s", state("threads", 2), state("sessions", 3))
	}
	var events int
	st.DB.QueryRow(`SELECT count(*) FROM events`).Scan(&events)
	if err := r.Shut(ctx, 3, "command"); err != nil {
		t.Fatalf("shut of a closed session: %v", err)
	}
	var again int
	st.DB.QueryRow(`SELECT count(*) FROM events`).Scan(&again)
	if again != events {
		t.Fatal("a closed session was closed again")
	}
	if want := []closed{{9, 10}, {10, 11}, {12, 13}, {7, 8}, {2, 3}, {2, 3}}; !slices.Equal(unconfined, want) {
		t.Fatalf("what Confine gave was taken back from thread and session %v, want %v: each one closed, none refused", unconfined, want)
	}
}

// Supersede ends a session for a newer one with end in place of the Close:
// no state event, the thread left as end leaves it, and what Confine gave
// kept. It refuses, as Shut does, an idle session with input no turn has
// reported or background tasks still running, wrapping core.ErrBusy, and
// a closed or replaced session; end then does not run and nothing changes.
func TestSupersedeEndsASessionForANewerOne(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "state"), 0o700)
	st, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, q := range []string{
		// Idle, with nothing in flight.
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (1, 's', 't1', 'owner', 'idle', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (1, 1, 'test', 'idle', 0, 0)`,
		// Idle, with input no turn has reported.
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (2, 's', 't2', 'owner', 'idle', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (2, 2, 'test', 'idle', 0, 0)`,
		`INSERT INTO pending_inputs (session_id, data) VALUES (2, '{"text":"held"}')`,
		// Idle, with background tasks left running by its last turn.
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (3, 's', 't3', 'owner', 'idle', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (3, 3, 'test', 'idle', 0, 0)`,
		`INSERT INTO turns (session_id, started_by, started_at, ended_at, status, background) VALUES (3, 'caller', 0, 1, 'completion', 2)`,
		// Closed.
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (4, 's', 't4', 'owner', 'closed', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (4, 4, 'test', 'closed', 0, 0)`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	// Its last turn completed just now: its background tasks still hold it.
	if _, err := st.DB.Exec(`UPDATE sessions SET updated_at = ? WHERE id = 3`, time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	unconfined := 0
	r := &Runner{Store: st, Machine: &session.Machine{Store: st}, Root: root, Unconfine: func(control.ThreadID, int64) { unconfined++ }}
	ran := 0
	end := func(id int64) func(*store.Tx) error {
		return func(tx *store.Tx) error {
			ran++
			if _, err := tx.ExecContext(ctx, `UPDATE sessions SET state = 'closed' WHERE id = ?`, id); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO sessions (thread_id, agent, state, created_at, updated_at)
				SELECT thread_id, 'next', 'creating', 0, 0 FROM sessions WHERE id = ?`, id)
			return err
		}
	}
	count := func(q string, args ...any) int {
		var n int
		st.DB.QueryRow(q, args...).Scan(&n)
		return n
	}
	for _, id := range []int64{2, 3} {
		if err := r.Supersede(ctx, id, end(id)); !errors.Is(err, core.ErrBusy) || !errors.Is(err, session.ErrRefused) {
			t.Fatalf("supersede of busy session %d: %v, want ErrBusy", id, err)
		}
	}
	if err := r.Supersede(ctx, 4, end(4)); err == nil || errors.Is(err, core.ErrBusy) {
		t.Fatalf("supersede of a closed session: %v", err)
	}
	if ran != 0 || count(`SELECT count(*) FROM sessions`) != 4 || count(`SELECT count(*) FROM events`) != 0 {
		t.Fatalf("a refused supersede changed something: end ran %d times", ran)
	}
	if err := r.Supersede(ctx, 1, end(1)); err != nil {
		t.Fatal(err)
	}
	if ran != 1 || count(`SELECT count(*) FROM sessions WHERE thread_id = 1 AND state = 'creating'`) != 1 ||
		count(`SELECT count(*) FROM events`) != 0 || unconfined != 0 {
		t.Fatalf("after supersede: end ran %d times, %d events, unconfined %d", ran, count(`SELECT count(*) FROM events`), unconfined)
	}
	var thread string
	st.DB.QueryRow(`SELECT state FROM threads WHERE id = 1`).Scan(&thread)
	if thread != "idle" {
		t.Fatalf("thread is %s, as end left it: idle", thread)
	}
	// The superseded session has a newer one now.
	if err := r.Supersede(ctx, 1, end(1)); !errors.Is(err, session.ErrRefused) || ran != 1 {
		t.Fatalf("supersede again: %v", err)
	}
	if err := r.Supersede(ctx, 1, nil); err == nil {
		t.Fatal("supersede with nothing to end it")
	}
}
