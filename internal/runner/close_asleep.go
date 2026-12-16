package runner

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/holder"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/machineio"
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
	attached, ended := r.closeAttachments(ctx, lv)
	if attached {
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
		background, stale, _, err := r.backgroundStale(ctx, tx, id)
		if err != nil {
			return err
		}
		if background > 0 || stale > 0 && !ended {
			return session.ErrRefused
		}
		return nil
	}
	return r.Shut(ctx, id, core.ByCommand, append([]func(*store.Tx) error{check}, also...)...)
}

// Unlike the ordinary sleep probe, automatic closure refuses an uncertain
// attachment check. A definitely ended host cannot have an attached terminal.
func (r *Runner) closeAttachments(ctx context.Context, lv *live) (attached, ended bool) {
	if lv.remote {
		remote, ok := lv.io.(*machineio.Remote)
		if !ok {
			return true, false
		}
		probe, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		m, err := remote.Info(probe)
		if err != nil {
			return true, false
		}
		switch m.State {
		case "ended", "gone":
			return false, true
		case "running":
			return m.Attached > 0 || m.DetachedMS > 0 && r.activeAge(ctx, r.Store.DB, lv.id, time.UnixMilli(m.DetachedMS)) < r.idlePeriod(), false
		default:
			return true, false
		}
	}
	if _, held := heldOf(lv.dir); held {
		// Sleep commits before its asynchronous tmux stop. Wait until
		// the relay's end can supply the conservative detach grace below.
		return true, false
	}
	probe, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	client, err := host.DialContext(probe, lv.dir)
	if err != nil {
		state := r.alive(lv.dir).State
		ended := state == holder.Gone || state == holder.Exited
		if ended {
			status, known, err := host.ReadStatus(lv.dir)
			if err != nil {
				return true, false
			}
			if known && status.Relay {
				// A tmux relay has no durable detach timestamp. Its end is
				// a conservative upper bound: preserve an idle period from it.
				info, err := os.Stat(filepath.Join(lv.dir, host.StatusFile))
				if err != nil {
					return true, false
				}
				return r.activeAge(ctx, r.Store.DB, lv.id, info.ModTime()) < r.idlePeriod(), true
			}
		}
		return !ended, ended
	}
	defer client.Close()
	n, detached, err := client.Attached(probe)
	return err != nil || n > 0 || !detached.IsZero() && r.activeAge(ctx, r.Store.DB, lv.id, detached) < r.idlePeriod(), false
}
