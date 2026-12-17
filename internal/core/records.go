package core

import (
	"context"
	"fmt"

	"github.com/yousan/hataori/internal/control"
)

// sessionsOf returns the sessions of thread id, oldest first.
func (c *Core) sessionsOf(ctx context.Context, id control.ThreadID) ([]int64, error) {
	rows, err := c.Store.DB.QueryContext(ctx, `SELECT id FROM sessions WHERE thread_id = ? ORDER BY id`, int64(id))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var s int64
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// compressRecords compresses the records of every session of the removed
// thread id. The caller holds the thread's lock. A failure is logged and
// returned; the removal stands, and the next CompressRemoved tries again.
func (c *Core) compressRecords(ctx context.Context, id control.ThreadID) error {
	if c.Records == nil {
		return nil
	}
	sessions, err := c.sessionsOf(ctx, id)
	if err != nil {
		c.Log.Error("compressing a removed thread's records", "thread", int64(id), "err", err)
		return err
	}
	for _, s := range sessions {
		if err := c.Records.CompressRecords(ctx, s); err != nil {
			c.Log.Error("compressing a removed thread's records", "thread", int64(id), "session", s, "err", err)
			return err
		}
	}
	return nil
}

// expandRecords puts the records of every session of thread id back as
// they were before its removal, for a reopen. The caller holds the
// thread's lock.
func (c *Core) expandRecords(ctx context.Context, id control.ThreadID) error {
	if c.Records == nil {
		return nil
	}
	sessions, err := c.sessionsOf(ctx, id)
	if err != nil {
		return err
	}
	for _, s := range sessions {
		if err := c.Records.ExpandRecords(ctx, s); err != nil {
			return fmt.Errorf("its session records could not be put back: %w", err)
		}
	}
	return nil
}

// CompressRemoved compresses the records of every removed thread's
// sessions, as a removal does: what a crash stopped is finished, and a
// thread removed before records were compressed is compressed. A thread
// that is not removed is not touched. It returns how many threads it went
// through, and the first error; one thread's failure does not stop the
// others.
func (c *Core) CompressRemoved(ctx context.Context) (int, error) {
	if c.Records == nil {
		return 0, nil
	}
	rows, err := c.Store.DB.QueryContext(ctx, `SELECT id FROM threads WHERE state = ? ORDER BY id`, string(control.Removed))
	if err != nil {
		return 0, fmt.Errorf("core: compressing removed threads' records: %w", err)
	}
	var ids []control.ThreadID
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, control.ThreadID(id))
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	n := 0
	var first error
	for _, id := range ids {
		if ctx.Err() != nil {
			return n, ctx.Err()
		}
		err := func() error {
			defer c.locks.lock(threadLock(id))()
			// A reopen may have taken it back meanwhile.
			_, state, err := c.current(ctx, c.Store.DB, id)
			if err != nil || state != control.Removed {
				return err
			}
			n++
			return c.compressRecords(ctx, id)
		}()
		if err != nil && first == nil {
			first = err
		}
	}
	return n, first
}
