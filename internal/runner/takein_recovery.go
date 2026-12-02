package runner

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/window"
)

// checkTakenRouting refuses an incomplete take-in before opening its codec or
// replaying any input. The durable prefix may have no window note or no routing
// record. Neither is permission to claim a person's window again: recovery only
// accepts a complete, matching route, and never writes or removes a record.
func (r *Runner) checkTakenRouting(lv *live) error {
	t, ok := takenOf(lv.dir)
	if !ok {
		return errors.New("missing or unreadable window note")
	}
	w, err := reportWindow(window.Report{Holder: window.Tmux, Server: t.Server, Pane: t.Pane, PID: t.Window.Process})
	if err != nil || t.Window != w || t.Window.Process <= 0 {
		return errors.New("window note does not identify the taken-in window")
	}
	var thread int64
	if err := r.Store.DB.QueryRow(`SELECT thread_id FROM sessions WHERE id=?`, lv.id).Scan(&thread); err != nil {
		return err
	}
	rec, ok, err := window.ReadRecord(r.Root, t.Server, t.Pane)
	if err != nil {
		return err
	}
	want := window.Record{Server: t.Server, Pane: t.Pane, PID: t.Window.Process,
		Socket: host.SocketPath(lv.dir), Thread: thread, Session: lv.id}
	if !ok || rec != want {
		return errors.New("missing or mismatched hook routing record")
	}
	hs, ok, err := host.ReadSpec(lv.dir)
	if err != nil || !ok || !hs.Relay {
		return errors.New("missing or unreadable relay specification")
	}
	c, err := host.Dial(lv.dir)
	if err != nil {
		return err
	}
	c.Deadline(time.Now().Add(2 * time.Second))
	pid, err := c.PID()
	c.Deadline(time.Time{})
	if err != nil || pid != 0 {
		c.Close()
		return errors.New("hook relay is not available")
	}
	lv.taken, lv.client = &t, c
	return nil
}

// refuseTakenRouting records the incomplete attachment without cleaning up any
// external routing or touching the person's window. Exit gives the ordinary
// session failure/asleep transition, so no unusable idle session is advertised.
func (r *Runner) refuseTakenRouting(id int64, cause error) error {
	err := fmt.Errorf("runner: session %d: incomplete take-in: %w", id, cause)
	ctx := context.Background()
	if saveErr := r.Store.Update(ctx, func(tx *store.Tx) error {
		if _, e := tx.ExecContext(ctx, `UPDATE sessions SET io_error=? WHERE id=?`, err.Error(), id); e != nil {
			return e
		}
		return r.Machine.ApplyTx(ctx, tx, id, session.Input{Kind: session.Exit, Reason: "incomplete take-in", Detail: cause.Error()})
	}); saveErr != nil {
		return errors.Join(err, saveErr)
	}
	return err
}
