package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// limitHeldTx keeps in, a message to thread id of scope, for the
// supervisor's next wake instead of giving it to the agent, when id is one
// of the supervisor's threads that its agent's usage limit stops: the agent
// could only fail the turn again. It reports whether it kept it. The waker's
// notice of the stop says why; the first wake after it carries the message,
// with the lines of its files. For the loop guard one in the supervisor's
// own thread is a person's message there as of when it was written
// (supervisor_held_resets); held conversation messages retain their existing
// no-reset behavior. The own-thread boundaries are retained across later home
// changes so the loop guard can resolve each worker at the time it was held.
//
// The limit stops the thread while the scope's supervisor waker keeps its
// stop (supervisor_stops), and also from the thread's turn end that failed
// for the limit until the waker read it, so that nothing gets in between.
// A caller that may not answer, the waker itself, has its input refused as
// busy instead: its wake is made again once the stop ends.
func (c *Core) limitHeldTx(ctx context.Context, tx *store.Tx, scope string, id control.ThreadID, caller control.Caller, in control.Input, selectedStop uint64) (bool, error) {
	var kind string
	if err := tx.QueryRowContext(ctx, `SELECT kind FROM threads WHERE id = ?`, int64(id)).Scan(&kind); err != nil {
		return false, fmt.Errorf("core: send to %v: %w", id, err)
	}
	if control.ThreadKind(kind) != control.KindSupervisor && control.ThreadKind(kind) != control.KindConversation {
		return false, nil
	}
	stopped, err := limitStoppedTx(ctx, tx, scope, id)
	if err != nil || !stopped {
		return false, err
	}
	if caller.NoAnswer && selectedStop != 0 {
		var exact bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM supervisor_stops WHERE scope=? AND pos=? AND active=1)`, scope, int64(selectedStop)).Scan(&exact); err != nil {
			return false, err
		}
		if exact {
			return false, nil
		}
	}
	if caller.NoAnswer {
		return false, fmt.Errorf("core: send to %v: its agent's usage limit stops it: %w", id, ErrBusy)
	}
	if err := c.holdTx(ctx, tx, scope, id, caller, in); err != nil {
		return false, err
	}
	if control.ThreadKind(kind) != control.KindSupervisor {
		// Held conversation messages keep their existing no-reset behavior;
		// only an own-thread held message gets a durable reset boundary.
		return true, nil
	}
	// It writes no event, so the loop guard reads it as a reset here, as of
	// when it was written: after the last event so far (#1852).
	_, err = tx.ExecContext(ctx, `INSERT INTO supervisor_held_resets (scope, pos)
		SELECT ?, coalesce(max(pos), 0) FROM events WHERE true
		ON CONFLICT (scope, pos) DO NOTHING`, scope)
	if err != nil {
		return false, fmt.Errorf("core: send to %v: keeping it for the loop guard: %w", id, err)
	}
	return true, nil
}

// holdTx keeps in, which caller wrote to thread id of scope, with the lines
// of its files, for the supervisor's first wake after its usage limit's stop.
func (c *Core) holdTx(ctx context.Context, tx *store.Tx, scope string, id control.ThreadID, caller control.Caller, in control.Input) error {
	// Its outside sources stay with its text: the wake that carries it is
	// marked with them before its agent reads it.
	outside := []byte("[]")
	if len(in.Outside) != 0 {
		var err error
		if outside, err = json.Marshal(in.Outside); err != nil {
			return fmt.Errorf("core: input of %v: %w", id, err)
		}
	}
	// Which reader gives it is decided here, once: a conversation's own
	// reader gives the messages written in it after its agent started, so
	// that the answer comes back where it was asked (#2019). One written
	// before it started, as the call that starts a conversation during the
	// stop (#2034), stays with the supervisor's reader even when the agent
	// starts before that reader carried it.
	_, err := tx.ExecContext(ctx, `INSERT INTO supervisor_held (scope, thread, principal, text, at, outside, home)
		VALUES (?, ?, ?, ?, ?, ?, coalesce((SELECT t.kind = 'conversation' AND coalesce((SELECT s.spec != '' FROM sessions s WHERE s.thread_id = t.id ORDER BY s.id DESC LIMIT 1), 0)
			FROM threads t WHERE t.id = ?), 0))`,
		scope, int64(id), string(caller.Principal), in.Text+control.FileLines(in.Files), c.now().UnixMilli(), string(outside), int64(id))
	if err != nil {
		return fmt.Errorf("core: input of %v: keeping it for the supervisor's next wake: %w", id, err)
	}
	return nil
}

// limitStoppedTx reports whether the usage limit stops thread id of scope:
// the waker's stop is active, or a supervisor/conversation turn end failed for the
// limit after the stop the waker stored last and after the waker's
// position, so that it will read it and store its stop.
func limitStoppedTx(ctx context.Context, tx querier, scope string, id control.ThreadID) (bool, error) {
	var (
		active int
		stop   int64
	)
	err := tx.QueryRowContext(ctx, `SELECT active, pos FROM supervisor_stops WHERE scope = ?`, scope).Scan(&active, &stop)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("core: send to %v: the supervisor's stop: %w", id, err)
	}
	if err == nil && active == 1 {
		return true, nil
	}
	var (
		pos  int64
		data []byte
	)
	// Match the owner's transitions in limited: only completion releases a
	// limit failure. An unrelated failure or blocked turn leaves it stopped.
	err = tx.QueryRowContext(ctx, `SELECT pos, data FROM events WHERE kind = 'turn_ended'
		AND thread_id IN (SELECT id FROM threads WHERE scope = ? AND kind IN ('supervisor', 'conversation'))
		AND (json_extract(data, '$.outcome') = 'completion'
			OR (json_extract(data, '$.outcome') = 'failure' AND json_extract(data, '$.reason') = 'limit'))
		ORDER BY pos DESC LIMIT 1`, scope).Scan(&pos, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("core: send to %v: its last turn end: %w", id, err)
	}
	if pos <= stop {
		return false, nil // the stop it made, or one after it, ended
	}
	// Only one the waker will read: it reads on from its position, and a
	// failure before it, as one read before the waker kept stops, never makes
	// a stop that could end.
	var read int64
	err = tx.QueryRowContext(ctx, `SELECT pos FROM supervisor_wakes WHERE scope = ?`, scope).Scan(&read)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("core: send to %v: the supervisor waker's position: %w", id, err)
	}
	if pos <= read {
		return false, nil
	}
	var d struct {
		Outcome string `json:"outcome"`
		Reason  string `json:"reason"`
	}
	json.Unmarshal(data, &d) // the store checked the event against its schema
	return d.Outcome == "failure" && d.Reason == "limit", nil
}

// SupervisorLimitStopped lets a conversation's home reader observe the same
// barrier as Send, including a failure the scope reader has not stored yet.
// This is a snapshot; Send checks again inside its acceptance transaction.
func (c *Core) SupervisorLimitStopped(ctx context.Context, scope string, id control.ThreadID) (bool, error) {
	tx, err := c.Store.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	return limitStoppedTx(ctx, tx, scope, id)
}
