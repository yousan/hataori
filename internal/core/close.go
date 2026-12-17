package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// What asked for a Close or a Remove, as the state and removal_refused
// events say.
const (
	ByCommand   = "command"    // a call of the control API, such as hataori close or hataori remove
	ByClosedAge = "closed age" // the removal pass, for a thread closed longer than the configured age
)

// KindRemovalRefused is the event of a Remove that was refused.
const KindRemovalRefused control.EventKind = "removal_refused"

// Reasons of a refused removal that the core gives, besides the Remover's.
const (
	NotClosed    = "thread not closed"                  // the thread is not closed
	NoRemover    = "the instance removes no workspaces" // the core has no Remover
	AgentRunning = "agent not stopped"                  // the closed thread's agent could not be stopped
	// ConfinedDir: the thread was started confined, as a supervisor's is.
	// Its directory is its scope's, shared with the scope's other
	// supervisor threads, and is never removed (design, section 7.1).
	ConfinedDir = "the directory of a confined thread is never removed"
	// MovedNotRemoved starts the reason of a refusal after which the
	// workspace is no longer at its place: the remover moved it into trash
	// and could not finish. The detail says where it is.
	MovedNotRemoved = "workspace moved into trash, removal not finished"
)

// threadLock is the key that serializes Close and Remove of one thread.
func threadLock(id control.ThreadID) string { return fmt.Sprintf("thread:%d", id) }

func (a *api) CloseThread(ctx context.Context, id control.ThreadID) error {
	return a.closeThread(ctx, id, nil)
}

// CloseBlockedStart closes only the failed start named by the choice. The
// ordinary thread-wide CloseThread remains available to explicit close commands.
func (a *api) CloseBlockedStart(ctx context.Context, id control.ThreadID, expected int64) error {
	return a.closeThread(ctx, id, &expected)
}

func (a *api) closeThread(ctx context.Context, id control.ThreadID, expected *int64) error {
	scope, err := a.actThread(ctx, control.OpClose, "CloseThread", id)
	if err != nil {
		return err
	}
	defer a.c.locks.lock(threadLock(id))()
	if err := a.c.requireCheckedMachine(ctx, id); err != nil {
		return err
	}
	sid, state, err := a.c.current(ctx, a.c.Store.DB, id)
	if err != nil {
		return err
	}
	// Refuse before cancellation or runner I/O. Retries take this same lock;
	// the transaction callback below also checks changes made by the machine.
	if expected != nil {
		if _, err := a.blockedClose(ctx, a.c.Store.DB, id, *expected); err != nil {
			return err
		}
	}
	if state == control.Closed {
		// An explicit close takes ownership even of an earlier automatic close.
		if _, err := a.c.Store.DB.ExecContext(ctx, `UPDATE threads SET closed_by_age = 0 WHERE id = ?`, int64(id)); err != nil {
			return err
		}
	}
	if expected == nil {
		if canceled, err := a.c.cancelUnplaced(ctx, id, sid, a.caller.Principal, "waiting start canceled"); err != nil || canceled {
			return err
		}
	}
	// The runner applies the Close, so that nothing the agent reports after
	// it is read. Which states may be closed is the machine's to decide, in
	// the same transaction as the change: a thread that is running, waiting
	// or starting, or started a turn since it was read here, is refused. A
	// closed thread is not closed again, but its agent is stopped if it
	// still runs, as after a stop that failed.
	//
	// Closing a thread whose start files blocked is one of the choices it
	// had, and is recorded as one. Read under the thread's lock, which every
	// choice takes.
	var also []func(*store.Tx) error
	if expected != nil {
		also = append(also, func(tx *store.Tx) error {
			pos, err := a.blockedClose(ctx, tx, id, *expected)
			if err != nil {
				return err
			}
			return a.startChosen(ctx, tx, id, scope, sid, pos, control.StartClosed, 0, a.c.now())
		})
	} else if state == control.Failed {
		files, pos, err := blockedFiles(ctx, a.c.Store.DB, id, sid)
		if err != nil {
			return fmt.Errorf("core: close %v: %w", id, err)
		}
		if files != nil {
			also = append(also, func(tx *store.Tx) error {
				return a.startChosen(ctx, tx, id, scope, sid, pos, control.StartClosed, 0, a.c.now())
			})
		}
	}
	// What waits for a place is not given to a closed thread.
	var dropped int64
	also = append(also, func(tx *store.Tx) (err error) {
		if _, err := tx.ExecContext(ctx, `UPDATE threads SET closed_by_age = 0 WHERE id = ?`, int64(id)); err != nil {
			return err
		}
		dropped, err = dropWaiting(ctx, tx, id)
		return err
	})
	if err := a.c.Runner.Shut(ctx, sid, ByCommand, also...); err != nil {
		return fmt.Errorf("core: close %v (%s): %w", id, state, err)
	}
	if dropped > 0 {
		a.c.Log.Warn("input that waited for a place is dropped: its thread was closed", "thread", int64(id), "inputs", dropped,
			"principal", string(a.caller.Principal))
	}
	if state != control.Closed {
		a.c.Log.Info("thread closed", "thread", int64(id), "principal", string(a.caller.Principal))
	}
	return nil
}

// blockedClose checks both the session identity and the last state event:
// a failed session that was not blocked by trust files offers no close choice.
func (a *api) blockedClose(ctx context.Context, q interface {
	querier
	rowsQuerier
}, id control.ThreadID, expected int64) (uint64, error) {
	sid, state, err := a.c.current(ctx, q, id)
	if err != nil {
		return 0, err
	}
	files, pos, err := blockedFiles(ctx, q, id, sid)
	if err != nil {
		return 0, err
	}
	if expected <= 0 || sid != expected || state != control.Failed || len(files) == 0 {
		return 0, fmt.Errorf("core: close blocked start of thread %d: its session is no longer blocked by files: %w", id, session.ErrRefused)
	}
	return pos, nil
}

func (a *api) RemoveThread(ctx context.Context, id control.ThreadID) error {
	if _, err := a.actThread(ctx, control.OpRemove, "RemoveThread", id); err != nil {
		return err
	}
	return a.c.remove(ctx, id, a.caller.Principal, ByCommand)
}

// remove removes the workspace of the closed thread id through the
// Remover, and marks the thread removed. Every outcome writes one event:
// the state change to removed, or removal_refused with the reason.
func (c *Core) remove(ctx context.Context, id control.ThreadID, principal control.Principal, trigger string) error {
	return c.removeAt(ctx, id, principal, trigger, nil)
}

type closedCandidate struct {
	id           control.ThreadID
	sid, updated int64
}

func (c *Core) removeAt(ctx context.Context, id control.ThreadID, principal control.Principal, trigger string, expected *closedCandidate) error {
	defer c.locks.lock(threadLock(id))()
	if expected != nil {
		var sid, updated int64
		if err := c.Store.DB.QueryRowContext(ctx, `SELECT s.id,t.updated_at FROM threads t
			JOIN sessions s ON s.id=(SELECT max(id) FROM sessions WHERE thread_id=t.id) WHERE t.id=?`, int64(id)).Scan(&sid, &updated); err != nil {
			return err
		}
		if sid != expected.sid || updated != expected.updated {
			return session.ErrRefused
		}
	}
	if err := c.requireCheckedMachine(ctx, id); err != nil {
		return err
	}
	machine, err := c.workspaceMachine(ctx, id)
	if err != nil {
		return err
	}
	if machine != store.LocalMachine {
		return c.removeOnWorker(ctx, id, principal, trigger)
	}
	sid, state, err := c.current(ctx, c.Store.DB, id)
	if err != nil {
		return err
	}
	if state != control.Closed {
		c.refuseRemoval(ctx, id, sid, principal, trigger, NotClosed, "", "", string(state))
		return fmt.Errorf("core: remove %v: the thread is %s, not closed: %w", id, state, session.ErrRefused)
	}
	// The directory of a session a person started may hold the only copy of
	// their work, and hataori did not make it: it is never touched. Only
	// hataori's own of the thread goes.
	foreign, err := c.foreignWorkspace(ctx, id)
	if err != nil {
		c.refuseRemoval(ctx, id, sid, principal, trigger, "error", "", "", err.Error())
		return fmt.Errorf("core: remove %v: %w: %w", id, ErrRemovalRefused, err)
	}
	if foreign {
		return c.removeTakenIn(ctx, id, sid, principal, trigger)
	}
	// A confined thread's directory outlives the thread: it holds the
	// notes of its scope's supervisor threads, the next one's included. It
	// is never given to the Remover.
	confined, err := c.Confined(ctx, id)
	if err != nil {
		c.refuseRemoval(ctx, id, sid, principal, trigger, "error", "", "", err.Error())
		return fmt.Errorf("core: remove %v: %w: %w", id, ErrRemovalRefused, err)
	}
	if confined {
		c.refuseRemoval(ctx, id, sid, principal, trigger, ConfinedDir, "", "", "")
		return fmt.Errorf("core: remove %v: %w: %s", id, ErrRemovalRefused, ConfinedDir)
	}
	if c.Remover == nil {
		c.refuseRemoval(ctx, id, sid, principal, trigger, NoRemover, "", "", "")
		return fmt.Errorf("core: remove %v: %w: %s", id, ErrRemovalRefused, NoRemover)
	}
	// The proof looks for a process using the directory; this makes sure
	// first that the closed thread's own agent has ended, as when closing it
	// could not stop it, or a daemon restart is still stopping it.
	if err := c.Runner.Shut(ctx, sid, trigger); err != nil {
		c.refuseRemoval(ctx, id, sid, principal, trigger, AgentRunning, "", "", err.Error())
		return fmt.Errorf("core: remove %v: %w: %w", id, ErrRemovalRefused, err)
	}
	dir, err := c.workspaceDir(ctx, id)
	if err != nil {
		// Nothing is known to be lost or not: refused, as any step that
		// cannot be answered is.
		c.refuseRemoval(ctx, id, sid, principal, trigger, "no workspace recorded", "", "", err.Error())
		return fmt.Errorf("core: remove %v: %w: %w", id, ErrRemovalRefused, err)
	}
	_, before := os.Lstat(dir)
	trash, err := c.Remover.Remove(ctx, dir)
	if err != nil {
		reason, repo, kind, detail := "error", "", "", err.Error()
		var r RemovalRefusal
		if errors.As(err, &r) {
			reason, repo, kind, detail = r.RemovalRefused()
		}
		if _, after := os.Lstat(dir); before == nil && errors.Is(after, fs.ErrNotExist) {
			// The remover moved it and then could not finish, as when the
			// rename out of trash/pending- fails: it is in trash, and its
			// detail says where. The thread stays closed.
			c.Log.Error("removal refused after the workspace was moved", "thread", int64(id), "detail", detail)
			reason = MovedNotRemoved + ": " + reason
		}
		c.refuseRemoval(ctx, id, sid, principal, trigger, reason, repo, kind, detail)
		return fmt.Errorf("core: remove %v: %w: %w", id, ErrRemovalRefused, err)
	}
	// The workspace is in trash. The thread follows; if that fails, the
	// workspace is still in trash for the retention, and the log says where.
	// A caller that gave up meanwhile does not keep it from being recorded.
	// Where it went is kept with the thread, so that a reopen can take it
	// back while it is there (ReopenThread).
	done := context.WithoutCancel(ctx)
	err = c.Store.Update(done, func(tx *store.Tx) error {
		if err := c.Machine.ApplyTx(done, tx, sid, session.Input{Kind: session.Remove, Reason: trigger}); err != nil {
			return err
		}
		_, err := tx.ExecContext(done, `UPDATE threads SET trash = ? WHERE id = ?`, trash, int64(id))
		return err
	})
	if err != nil {
		c.Log.Error("workspace moved to trash, but the thread was not marked removed", "thread", int64(id),
			"trash", trash, "err", err)
		return fmt.Errorf("core: remove %v: the workspace is in trash, but: %w", id, err)
	}
	c.Log.Info("workspace removed", "thread", int64(id), "trigger", trigger,
		"principal", string(principal), "trash", trash)
	// Nothing appends to a removed thread's records: they are compressed.
	// A failure is logged and leaves the removal as it is; the next
	// CompressRemoved finishes it.
	c.compressRecords(done, id)
	return nil
}

// refuseRemoval writes the log line and the removal_refused event of a
// refused removal. A failure to write the event is logged.
func (c *Core) refuseRemoval(ctx context.Context, id control.ThreadID, sid int64, principal control.Principal,
	trigger, reason, repo, kind, detail string) {
	c.Log.Warn("removal refused", "thread", int64(id), "trigger", trigger,
		"principal", string(principal), "reason", reason, "repo", repo, "detail", detail)
	d := map[string]any{"session": sid, "trigger": trigger, "reason": reason}
	if principal != "" {
		d["principal"] = string(principal)
	}
	if repo != "" {
		d["repo"] = repo
		d["kind"] = kind
	}
	if detail != "" {
		d["detail"] = detail
	}
	data, _ := json.Marshal(d)
	ctx = context.WithoutCancel(ctx) // the refusal is recorded even when the caller gave up
	err := c.Store.Update(ctx, func(tx *store.Tx) error {
		_, err := tx.Append(ctx, control.Event{Thread: id, Time: c.now(), Kind: KindRemovalRefused, Data: data})
		return err
	})
	if err != nil {
		c.Log.Error("recording a refused removal", "thread", int64(id), "err", err)
	}
}

// RemoveClosed is the automatic removal pass: it removes the workspace of
// every thread closed for longer than age, through the same proof as
// Remove. A thread whose removal the pass was refused is tried again only
// once age has passed since, so that a workspace that holds work writes
// one refusal per age, not one per pass. It returns how many it removed.
func (c *Core) RemoveClosed(ctx context.Context, age time.Duration) (int, error) {
	if age <= 0 {
		return 0, errors.New("core: removal pass: no age set")
	}
	now := c.now()
	// Keep the closed-age and refusal retry budgets in active time. Real
	// timestamps remain unchanged for history and external observers.
	rows, err := c.Store.DB.QueryContext(ctx, `SELECT t.id,s.id,t.updated_at,
		coalesce((SELECT max(e.time) FROM events e WHERE e.thread_id=t.id AND e.kind=? AND json_extract(CAST(e.data AS TEXT),'$.trigger')=?),0)
		FROM threads t JOIN sessions s ON s.id=(SELECT max(v.id) FROM sessions v WHERE v.thread_id=t.id)
		WHERE t.state=? AND t.confined=0 AND t.foreign_workspace=0 ORDER BY t.id`, string(KindRemovalRefused), ByClosedAge, string(control.Closed))
	if err != nil {
		return 0, fmt.Errorf("core: removal pass: %w", err)
	}
	type candidate struct {
		id                    control.ThreadID
		sid, updated, refused int64
	}
	var candidates []candidate
	for rows.Next() {
		var v candidate
		if err := rows.Scan(&v.id, &v.sid, &v.updated, &v.refused); err != nil {
			rows.Close()
			return 0, err
		}
		candidates = append(candidates, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	var ids []closedCandidate
	for _, v := range candidates {
		elapsed, err := store.ActiveAge(ctx, c.Store.DB, v.sid, time.UnixMilli(v.updated), now)
		if err != nil {
			return 0, err
		}
		if elapsed < age {
			continue
		}
		if v.refused != 0 {
			elapsed, err = store.ActiveAge(ctx, c.Store.DB, v.sid, time.UnixMilli(v.refused), now)
			if err != nil {
				return 0, err
			}
			if elapsed < age {
				continue
			}
		}
		ids = append(ids, closedCandidate{id: v.id, sid: v.sid, updated: v.updated})
	}
	n := 0
	for _, id := range ids {
		if ctx.Err() != nil {
			return n, ctx.Err()
		}
		if err := c.removeAt(ctx, id.id, "", ByClosedAge, &id); err == nil {
			n++
		}
	}
	return n, nil
}
