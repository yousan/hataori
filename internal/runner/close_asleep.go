package runner

import (
	"context"
	"fmt"
	"time"

	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

var _ core.AsleepCloser = (*Runner)(nil)

// ShutAsleep adds the age pass's terminal and work checks to ordinary Shut.
func (r *Runner) ShutAsleep(ctx context.Context, id int64, also ...func(*store.Tx) error) error {
	checkedAt := time.Now().UnixMilli()
	remote, err := r.isRemote(ctx, id)
	if err != nil {
		return err
	}
	lv := &live{id: id, dir: StateDir(r.Root, id), remote: remote}
	if remote {
		lv.io, err = r.remoteSession(ctx, id)
		if err != nil {
			return err
		}
	}
	if r.attached(lv) {
		return fmt.Errorf("runner: session %d: terminal attached or recently detached: %w", id, session.ErrRefused)
	}
	check := func(tx *store.Tx) error {
		var state string
		var attach int64
		if err := tx.QueryRowContext(ctx, `SELECT state, attach_requested_at FROM sessions WHERE id = ?`, id).Scan(&state, &attach); err != nil {
			return err
		}
		if state != "asleep" || attach >= checkedAt || attach > 0 && r.activeAge(ctx, tx, id, time.UnixMilli(attach)) < r.idlePeriod() {
			return session.ErrRefused
		}
		background, _, err := r.background(ctx, tx, id)
		if err != nil {
			return err
		}
		if background > 0 {
			return session.ErrRefused
		}
		return nil
	}
	return r.Shut(ctx, id, core.ByCommand, append([]func(*store.Tx) error{check}, also...)...)
}
