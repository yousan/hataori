package core

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// AsleepCloser checks terminal attachments before Shut, and rechecks the
// asleep state in its transaction. Runners without that proof cannot age-close.
type AsleepCloser interface {
	ShutAsleep(context.Context, int64, ...func(*store.Tx) error) error
}

// CloseAsleep closes ordinary worker threads asleep longer than age. Zero
// disables the pass. Workspaces are kept; RemoveClosed owns their removal.
func (c *Core) CloseAsleep(ctx context.Context, age time.Duration) (int, error) {
	if age <= 0 {
		return 0, nil
	}
	closer, ok := c.Runner.(AsleepCloser)
	if !ok {
		return 0, errors.New("core: close asleep pass: runner cannot check attachments")
	}
	rows, err := c.Store.DB.QueryContext(ctx, `SELECT id FROM threads WHERE state = ? AND kind = ? AND confined = 0 AND foreign_workspace = 0 ORDER BY id`, string(control.Asleep), string(control.KindOrdinary))
	if err != nil {
		return 0, err
	}
	var ids []control.ThreadID
	for rows.Next() {
		var id control.ThreadID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			return n, ctx.Err()
		}
		err := func() error {
			defer c.locks.lock(threadLock(id))()
			if err := c.requireCheckedMachine(ctx, id); err != nil {
				return err
			}
			sid, _, err := c.current(ctx, c.Store.DB, id)
			if err != nil {
				return err
			}
			return closer.ShutAsleep(ctx, sid, func(tx *store.Tx) error {
				var eligible bool
				var updated int64
				err := tx.QueryRowContext(ctx, `SELECT t.state = 'asleep' AND s.state = 'asleep' AND t.kind = ? AND t.confined = 0 AND t.foreign_workspace = 0
     AND s.id = (SELECT max(id) FROM sessions WHERE thread_id = t.id)
     AND NOT EXISTS (SELECT 1 FROM turns WHERE session_id = s.id AND ended_at IS NULL)
     AND NOT EXISTS (SELECT 1 FROM requests WHERE session_id = s.id AND state = 'open')
     AND NOT EXISTS (SELECT 1 FROM pending_inputs WHERE session_id = s.id)
     AND NOT EXISTS (SELECT 1 FROM waiting_inputs WHERE thread_id = t.id), s.updated_at
     FROM threads t JOIN sessions s ON s.id = ? WHERE t.id = ?`, string(control.KindOrdinary), sid, int64(id)).Scan(&eligible, &updated)
				if err != nil {
					return err
				}
				elapsed, err := store.ActiveAge(ctx, tx, sid, time.UnixMilli(updated), c.now())
				if err != nil {
					return err
				}
				if !eligible || elapsed <= age {
					return session.ErrRefused
				}
				_, err = tx.ExecContext(ctx, `UPDATE threads SET closed_by_age = 1 WHERE id = ?`, int64(id))
				return err
			})
		}()
		if err == nil {
			n++
		} else if !errors.Is(err, session.ErrRefused) {
			c.Log.Warn("close asleep pass: thread kept", "thread", int64(id), "err", err)
		}
	}
	return n, nil
}

// ReopenByAge is an in-process chat capability, not a control operation.
// Send permission suffices only for a thread the age pass closed. Explicit
// close and removal keep the owner's ordinary Reopen gate.
func (a *api) ReopenByAge(ctx context.Context, id control.ThreadID, link control.LinkRef) (bool, error) {
	scope, err := a.actThread(ctx, control.OpSend, "ReopenByAge", id)
	if err != nil {
		return false, err
	}
	if err := a.left("ReopenByAge", scope); err != nil {
		return false, err
	}
	if err := a.subscriptionThread(ctx, "ReopenByAge", scope, id); err != nil {
		return false, err
	}
	if a.caller.Propose {
		return false, nil
	}
	defer a.c.locks.lock(threadLock(id))()
	// A chat message must belong to a conversation already linked to this thread.
	if owned, err := a.c.ownLink(ctx, a.c.Store.DB, id, &link, a.caller.From); err != nil || owned == nil {
		return false, err
	}
	var eligible bool
	if err := a.c.Store.DB.QueryRowContext(ctx, `SELECT closed_by_age != 0 AND state = 'closed' FROM threads WHERE id = ?`, int64(id)).Scan(&eligible); err != nil {
		return false, err
	}
	if !eligible {
		return false, nil
	}
	if err := a.c.requireCheckedMachine(ctx, id); err != nil {
		return false, err
	}
	if _, err := a.c.reopenLocked(ctx, id, scope, a.caller.Principal); err != nil {
		return false, fmt.Errorf("core: reopen age-closed thread %d: %w", id, err)
	}
	return true, nil
}
