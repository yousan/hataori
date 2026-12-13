package runner

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/yousan/hataori/internal/control"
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
	if err := checkTakenNote(t); err != nil {
		return err
	}
	want, err := r.takenRecord(lv, t)
	if err != nil {
		return err
	}
	rec, ok, err := window.ReadRecord(r.Root, t.Server, t.Pane)
	if err != nil {
		return err
	}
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

// checkTakenNote refuses a window note that does not identify the window it
// names: the holder's window rebuilt from its server, pane and process, with
// a known process.
func checkTakenNote(t takenIn) error {
	w, err := reportWindow(window.Report{Holder: window.Tmux, Server: t.Server, Pane: t.Pane, PID: t.Window.Process})
	if err != nil || t.Window != w || t.Window.Process <= 0 {
		return errors.New("window note does not identify the taken-in window")
	}
	return nil
}

// takenRecord is the hook routing record the take-in noted in t would own.
func (r *Runner) takenRecord(lv *live, t takenIn) (window.Record, error) {
	var thread int64
	if err := r.Store.DB.QueryRow(`SELECT thread_id FROM sessions WHERE id=?`, lv.id).Scan(&thread); err != nil {
		return window.Record{}, err
	}
	return window.Record{Server: t.Server, Pane: t.Pane, PID: t.Window.Process,
		Socket: host.SocketPath(lv.dir), Thread: thread, Session: lv.id}, nil
}

// takeInState reads the stored state of session id for endedTakeIn.
// Tests replace it to fail this one read.
var takeInState = func(r *Runner, id int64) (control.State, error) {
	var s string
	err := r.Store.DB.QueryRow(`SELECT state FROM sessions WHERE id=?`, id).Scan(&s)
	return control.State(s), err
}

// endedTakeIn reports the window note of a take-in that finished starting and
// whose relay host has since ended, as when it died while the daemon was down.
// Such a session is no incomplete take-in: it is followed to its exit, which
// lets its window go at once (letGo removes only this session's own record).
// Only a state read that says idle, running or waiting shows the take-in
// finished: a failed read, a missing row or any other state is refused. The
// note must identify its window as checkTakenRouting requires, and the relay
// must have definitely ended. A route the session owns must be the one its
// note gives; one another session owns is left to it by letGo.
func (r *Runner) endedTakeIn(lv *live) (takenIn, bool) {
	state, err := takeInState(r, lv.id)
	if err != nil {
		return takenIn{}, false
	}
	switch state {
	case control.Idle, control.Running, control.Waiting:
	default:
		return takenIn{}, false
	}
	t, ok := takenOf(lv.dir)
	if !ok || checkTakenNote(t) != nil {
		return takenIn{}, false
	}
	want, err := r.takenRecord(lv, t)
	if err != nil {
		return takenIn{}, false
	}
	if rec, ok, err := window.ReadRecord(r.Root, t.Server, t.Pane); err != nil || ok && rec.Session == lv.id && rec != want {
		return takenIn{}, false
	}
	if !r.alive(lv.dir).Ended() {
		return takenIn{}, false
	}
	return t, true
}

// refuseTakenRouting records the incomplete attachment without cleaning up any
// external routing or touching the person's window. Exit gives the ordinary
// session failure/asleep transition, so no unusable idle session is advertised.
// The next Reconnect's existing stopSleepers pass cleans up the failed relay
// and its owned record. A stale owned route can remain until that restart.
func (r *Runner) refuseTakenRouting(id int64, cause error) error {
	err := fmt.Errorf("runner: session %d: incomplete take-in: %w", id, cause)
	if saveErr := r.Store.Update(context.Background(), func(tx *store.Tx) error {
		return r.markIncompleteTakeIn(context.Background(), tx, id, cause)
	}); saveErr != nil {
		return errors.Join(err, saveErr)
	}
	return err
}

func (r *Runner) markIncompleteTakeIn(ctx context.Context, tx *store.Tx, id int64, cause error) error {
	reason := fmt.Sprintf("runner: session %d: incomplete take-in: %s", id, cause)
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET io_error=? WHERE id=?`, reason, id); err != nil {
		return err
	}
	return r.Machine.ApplyTx(ctx, tx, id, session.Input{Kind: session.Exit, Reason: "incomplete take-in", Detail: cause.Error()})
}

// refuseUnstartedTakeIns handles the initial core transaction, before TakeIn
// stores its spec. Only take-in creates a foreign-workspace session with launch
// zero and no spec. Ordinary pending launches must remain for core recovery.
func (r *Runner) refuseUnstartedTakeIns(ctx context.Context) error {
	return r.Store.Update(ctx, func(tx *store.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT s.id FROM sessions s JOIN threads t ON t.id=s.thread_id
			WHERE t.foreign_workspace=1 AND t.machine=? AND t.state='creating'
			AND s.state='creating' AND s.launch=0 AND s.spec=''
			AND s.id=(SELECT max(current.id) FROM sessions current WHERE current.thread_id=t.id)`, store.LocalMachine)
		if err != nil {
			return err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, id)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for _, id := range ids {
			if err := r.markIncompleteTakeIn(ctx, tx, id, errors.New("take-in stopped before its specification was stored")); err != nil {
				return err
			}
		}
		return nil
	})
}
