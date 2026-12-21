package supervisor

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// homes runs readers for live conversations and drains the pending work of
// closed ones. A drained reader is retired until the conversation reopens.
func (w *Waker) homes(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	if err := Begin(ctx, w.Core, w.Scope); err != nil {
		return err
	}
	seen := map[control.ThreadID]bool{}
	done := make(chan *Waker)
	start := func(id control.ThreadID) error {
		if seen[id] {
			return nil
		}
		needed, err := w.needsReader(ctx, id)
		if err != nil || !needed {
			return err
		}
		seen[id] = true
		child := &Waker{Core: w.Core, Scope: w.Scope, Owner: w.Owner, Quiet: w.Quiet,
			OutputMax: w.OutputMax, ThreadsMax: w.ThreadsMax, Gates: w.Gates, Clock: w.Clock,
			Log: w.Log, Budget: w.Budget, Tell: w.Tell, Before: w.Before,
			Hook: w.Hook, Sleep: w.Sleep, Reminders: w.Reminders, inputHeld: w.inputHeld, target: id}
		wg.Add(1)
		go func() {
			defer wg.Done()
			child.Run(ctx)
			select {
			case done <- child:
			case <-ctx.Done():
			}
		}()
		return nil
	}
	var after uint64
	if err := w.Core.Store.DB.QueryRowContext(ctx, `SELECT coalesce(max(pos), 0) FROM events`).Scan(&after); err != nil {
		return err
	}
	rows, err := w.Core.Store.DB.QueryContext(ctx, `SELECT id FROM threads WHERE scope = ? AND kind = ?`, w.Scope, string(control.KindConversation))
	if err != nil {
		return err
	}
	var ids []control.ThreadID
	for rows.Next() {
		var id control.ThreadID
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
		if err := start(id); err != nil {
			return err
		}
	}
	api := w.Core.As(control.Caller{Principal: w.Owner, Scopes: []string{w.Scope}, May: control.OpRead})
	events, err := api.Events(ctx, control.Filter{Scope: w.Scope}, after)
	if err != nil {
		return err
	}
	defer func() {
		cancel()
		for range events {
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case child := <-done:
			if child.retired {
				delete(seen, child.target)
				// A reopen may have arrived before the retired reader stopped.
				if err := start(child.target); err != nil {
					return err
				}
			}
		case e, ok := <-events:
			if !ok {
				return ctx.Err()
			}
			if e.Kind == control.CaughtUp && w.Hook != nil {
				if err := w.Hook("homes caught up"); err != nil {
					return errHook{err}
				}
			}
			// Retrying a failed launch replaces its session, without a reopen.
			if e.Kind != "thread_created" && e.Kind != "session_replaced" && !(e.Kind == "state" && reopened(e)) {
				continue
			}
			kind, err := w.Core.Kind(ctx, e.Thread)
			if err != nil {
				return err
			}
			if kind == control.KindConversation {
				if err := start(e.Thread); err != nil {
					return err
				}
			}
		}
	}
}

// needsReader avoids subscribing closed conversations with no outstanding work.
// Retired cursors remain durable, so reopening does not replay their old wakes.
func (w *Waker) needsReader(ctx context.Context, id control.ThreadID) (bool, error) {
	var state control.State
	var retired sql.NullBool
	var pending bool
	var pos uint64
	err := w.Core.Store.DB.QueryRowContext(ctx, `SELECT t.state, r.retired, r.send_to IS NOT NULL, coalesce(r.pos, 0)
		FROM threads t LEFT JOIN supervisor_conversation_wakes r ON r.scope = t.scope AND r.thread = t.id
		WHERE t.id = ? AND t.scope = ? AND t.kind = 'conversation'`, int64(id), w.Scope).Scan(&state, &retired, &pending, &pos)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !terminalHome(state) {
		return true, nil
	}
	if retired.Valid && (!retired.Bool || pending) {
		return true, nil
	}
	// No unfinished cursor: check for work since retirement, including a
	// reopen/completion/close interval the manager has not read yet. Only
	// events written while the home was live can belong to it.
	// The child applies the remaining folding/background rules while draining.
	err = w.Core.Store.DB.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM events e WHERE e.scope = ? AND (e.kind = 'turn_ended' OR
		(e.kind = 'state' AND json_extract(e.data, '$.from') = 'creating' AND json_extract(e.data, '$.to') = 'failed'))
		AND e.pos > (SELECT max(?, since, coalesce((SELECT min(pos) FROM events WHERE thread_id = ? AND kind = 'thread_created'), 0)) FROM supervisor_wakes WHERE scope = ?)
		AND coalesce((SELECT CASE WHEN t.kind = 'conversation' AND coalesce((SELECT CASE WHEN s.kind = 'session_replaced' THEN 'creating' ELSE json_extract(s.data, '$.to') END
			FROM events s WHERE s.thread_id = t.id AND s.kind IN ('state', 'session_replaced') AND s.pos < e.pos ORDER BY s.pos DESC LIMIT 1), '') NOT IN ('closed', 'removed', 'failed') THEN h.home ELSE 0 END
			FROM thread_homes h JOIN threads t ON t.id = h.home WHERE h.thread = e.thread_id AND h.after < e.pos ORDER BY h.after DESC LIMIT 1), 0) = ?)`,
		w.Scope, int64(pos), int64(id), w.Scope, int64(id)).Scan(&pending)
	if err != nil || pending {
		return pending, err
	}
	// Or a decision of one of its requests, made while it was open (#878).
	err = w.Core.Store.DB.QueryRowContext(ctx, `SELECT EXISTS (
		SELECT 1 FROM events e WHERE e.thread_id = ? AND e.kind IN ('approval_answered', 'proposal_answered')
		AND e.pos > (SELECT max(?, since) FROM supervisor_wakes WHERE scope = ?)
		AND coalesce((SELECT CASE WHEN s.kind = 'session_replaced' THEN 'creating' ELSE json_extract(s.data, '$.to') END
			FROM events s WHERE s.thread_id = e.thread_id AND s.kind IN ('state', 'session_replaced') AND s.pos < e.pos ORDER BY s.pos DESC LIMIT 1), '') NOT IN ('closed', 'removed', 'failed'))`,
		int64(id), int64(pos), w.Scope).Scan(&pending)
	return pending, err
}

func terminalHome(state control.State) bool {
	return state == control.Closed || state == control.Removed || state == control.Failed
}

var errReaderRetired = errors.New("supervisor: conversation reader retired")

// checkpoint batches idle cursor writes on a timer and checks retirement on
// catch-up or a target lifecycle change. Closed readers stop only after their
// log and pending sends (including background waits) have been drained.
func (r *waking) checkpoint(ctx context.Context) error {
	if !r.caught || !r.empty() || r.sending != nil || len(r.waiting) != 0 {
		return nil
	}
	if r.read > r.pos && r.flush == nil {
		// Cursor persistence is maintenance wall time, independent of turn/gate clocks.
		r.flush = time.NewTimer(holdStep)
	}
	if r.w.target == 0 || !r.retiring {
		return nil
	}
	var state control.State
	var changed uint64
	err := r.w.Core.Store.DB.QueryRowContext(ctx, `SELECT state, coalesce((SELECT max(pos) FROM events WHERE thread_id = t.id AND kind IN ('state', 'thread_created')), 0) FROM threads t WHERE id = ?`, int64(r.w.target)).Scan(&state, &changed)
	if err != nil {
		return err
	}
	if !terminalHome(state) {
		r.retiring = false
		return nil
	}
	if r.read < changed {
		return nil
	}
	if err := r.advance(ctx, r.read, func(tx *store.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE supervisor_conversation_wakes SET retired = 1 WHERE scope = ? AND thread = ?`, r.w.Scope, int64(r.w.target))
		return err
	}); err != nil {
		return err
	}
	if r.flush != nil {
		r.flush.Stop()
		r.flush = nil
	}
	return errReaderRetired
}

// homeOf resolves the reader at the event position. Closing a home hands new
// events to the own reader; the closed reader still drains its earlier events.
// A replacement session makes a failed home live before its first state event,
// including while it waits asleep for a conversation place.
func (w *Waker) homeOf(ctx context.Context, e control.Event) (control.ThreadID, error) {
	return w.homeAt(ctx, e, e.Pos)
}

// homeAt permits a held message to include lifecycle events at its durable
// boundary without including an input accepted immediately after it. A home
// transfer records the preceding event position in thread_homes.after.
func (w *Waker) homeAt(ctx context.Context, e control.Event, lifecycleBefore uint64) (control.ThreadID, error) {
	var home control.ThreadID
	err := w.Core.Store.DB.QueryRowContext(ctx, `SELECT CASE WHEN t.kind = ? AND coalesce((SELECT CASE WHEN s.kind = 'session_replaced' THEN 'creating' ELSE json_extract(s.data, '$.to') END
			FROM events s WHERE s.thread_id = t.id AND s.kind IN ('state', 'session_replaced') AND s.pos < ? ORDER BY s.pos DESC LIMIT 1), '') NOT IN ('closed', 'removed', 'failed') THEN h.home ELSE 0 END
		FROM thread_homes h JOIN threads t ON t.id = h.home
		WHERE h.thread = ? AND h.after < ?
		ORDER BY h.after DESC LIMIT 1`, string(control.KindConversation), int64(lifecycleBefore), int64(e.Thread), int64(e.Pos)).Scan(&home)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return home, err
}

func (r *waking) destination(ctx context.Context) (control.ThreadID, control.State, error) {
	if state, live, err := r.home(ctx); err != nil {
		return 0, "", err
	} else if live {
		return r.w.target, state, nil
	}
	return r.w.Core.SupervisorThread(ctx, r.w.Scope)
}

// home reports whether this reader's wake goes to its own conversation,
// which is not closed, failed or gone, rather than to the own thread.
func (r *waking) home(ctx context.Context) (control.State, bool, error) {
	if r.w.target == 0 || r.sending != nil && r.sending.fallback {
		return "", false, nil
	}
	var state control.State
	err := r.w.Core.Store.DB.QueryRowContext(ctx, `SELECT state FROM threads WHERE id = ? AND scope = ? AND kind = ?`,
		int64(r.w.target), r.w.Scope, string(control.KindConversation)).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("supervisor: wake home: %w", err)
	}
	return state, state != control.Closed && state != control.Removed && state != control.Failed, nil
}

// readerKey preserves an immutable reader identity when a wake is retargeted.
func readerKey(key, previous string) string {
	if _, origin, ok := strings.Cut(previous, "~"); ok {
		return key + "~" + origin
	}
	return key
}

func sameReader(key string, target control.ThreadID) bool {
	_, origin, _ := strings.Cut(key, "~")
	if target == 0 {
		return origin == ""
	}
	return origin == strconv.FormatInt(int64(target), 10)
}

// accepted distinguishes input kept for a conversation place or an agent
// launch from a wake that actually started a turn. A closed home drops its
// queued input; its reader must still deliver that work to the own thread.
func (r *waking) accepted(ctx context.Context) (delivered, waiting bool, err error) {
	id, took, err := r.w.Core.SentTo(ctx, r.w.Scope, r.sending.key)
	if err != nil || !took {
		return false, false, err
	}
	if id != r.w.target {
		// Fallback retains the own waker's acceptance rule. A failed fresh
		// launch restores its asleep conversation and reports an unread wake;
		// it must not leave this reader waiting for a turn that cannot start.
		return true, false, nil
	}
	var state control.State
	// Read delivery and queued/launch ownership in one snapshot: an agent
	// becoming ready between separate reads must not look like dropped input.
	err = r.w.Core.Store.DB.QueryRowContext(ctx, `SELECT state,
		EXISTS (SELECT 1 FROM events WHERE thread_id = t.id AND kind = 'turn_started' AND json_extract(data, '$.key') = ?),
		EXISTS (SELECT 1 FROM waiting_inputs WHERE thread_id = t.id AND json_extract(input, '$.key') = ?)
		OR EXISTS (SELECT 1 FROM sessions s WHERE s.id = (SELECT max(id) FROM sessions WHERE thread_id = t.id)
			AND s.state = 'creating' AND CASE WHEN json_valid(s.first_input) THEN json_extract(s.first_input, '$.key') END = ?)
		FROM threads t WHERE id = ?`, r.sending.key, r.sending.key, r.sending.key, int64(id)).Scan(&state, &delivered, &waiting)
	if errors.Is(err, sql.ErrNoRows) {
		r.sending.fallback = true
		return false, false, nil
	}
	if err != nil || delivered {
		return delivered, false, err
	}
	waiting = waiting && state != control.Closed && state != control.Failed && state != control.Removed
	if !waiting {
		r.sending.fallback = true
	}
	return false, waiting, nil
}

// decidedIn returns the reader that a person's decision e of one of the
// supervisor's requests wakes, and whether e is one: the conversation that
// made the request, while it was not closed, failed or gone at e, and the
// own thread's otherwise (#878). A closed conversation's reader still gives
// what it folded before, through the own thread.
func (r *waking) decidedIn(ctx context.Context, e control.Event) (control.ThreadID, bool, error) {
	kind, err := r.kind(ctx, e.Thread)
	if err != nil || !Decides(e, kind == control.KindSupervisor || kind == control.KindConversation) {
		return 0, false, err
	}
	if kind != control.KindConversation {
		return 0, true, nil
	}
	var live bool
	err = r.w.Core.Store.DB.QueryRowContext(ctx, `SELECT coalesce((SELECT CASE WHEN s.kind = 'session_replaced' THEN 'creating' ELSE json_extract(s.data, '$.to') END
		FROM events s WHERE s.thread_id = ? AND s.kind IN ('state', 'session_replaced') AND s.pos < ? ORDER BY s.pos DESC LIMIT 1), '') NOT IN ('closed', 'removed', 'failed')`,
		int64(e.Thread), int64(e.Pos)).Scan(&live)
	if err != nil || !live {
		return 0, err == nil, err
	}
	return e.Thread, true, nil
}

// handedOver looks at the reminders again when e may have handed some
// from one reader to another: a conversation was closed, failed, removed,
// reopened or started again, so that its reminders wake the own thread
// now, or the conversation again (#878).
func (r *waking) handedOver(ctx context.Context, e control.Event) error {
	if r.w.Reminders == nil || e.Thread == 0 || e.Kind != "state" && e.Kind != "session_replaced" {
		return nil
	}
	if r.w.target != 0 {
		if e.Thread != r.w.target {
			return nil
		}
	} else if kind, err := r.kind(ctx, e.Thread); err != nil || kind != control.KindConversation {
		return err
	}
	return r.reminded(ctx)
}
