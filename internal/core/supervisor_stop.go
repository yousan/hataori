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
// with the lines of its files.
//
// The limit stops the thread while the scope's supervisor waker keeps its
// stop (supervisor_stops), and also from the thread's turn end that failed
// for the limit until the waker read it, so that nothing gets in between.
// A caller that may not answer, the waker itself, has its input refused as
// busy instead: its wake is made again once the stop ends.
func (c *Core) limitHeldTx(ctx context.Context, tx *store.Tx, scope string, id control.ThreadID, caller control.Caller, in control.Input, selected bool) (bool, error) {
	var kind string
	if err := tx.QueryRowContext(ctx, `SELECT kind FROM threads WHERE id = ?`, int64(id)).Scan(&kind); err != nil {
		return false, fmt.Errorf("core: send to %v: %w", id, err)
	}
	if control.ThreadKind(kind) != control.KindSupervisor {
		return false, nil
	}
	stopped, err := limitStoppedTx(ctx, tx, scope, id)
	if err != nil || !stopped {
		return false, err
	}
	if caller.NoAnswer && selected {
		return false, nil
	}
	if caller.NoAnswer {
		return false, fmt.Errorf("core: send to %v: its agent's usage limit stops it: %w", id, ErrBusy)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO supervisor_held (scope, thread, principal, text, at) VALUES (?, ?, ?, ?, ?)`,
		scope, int64(id), string(caller.Principal), in.Text+control.FileLines(in.Files), c.now().UnixMilli())
	if err != nil {
		return false, fmt.Errorf("core: send to %v: keeping it for the supervisor's next wake: %w", id, err)
	}
	return true, nil
}

// limitStoppedTx reports whether the usage limit stops thread id of scope:
// the waker's stop is active, or the thread's last turn end failed for the
// limit after the stop the waker stored last and after the waker's
// position, so that it will read it and store its stop.
func limitStoppedTx(ctx context.Context, tx *store.Tx, scope string, id control.ThreadID) (bool, error) {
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
	err = tx.QueryRowContext(ctx, `SELECT pos, data FROM events WHERE thread_id = ? AND kind = 'turn_ended' ORDER BY pos DESC LIMIT 1`, int64(id)).Scan(&pos, &data)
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
