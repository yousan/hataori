package supervisor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/workspace"
)

// This file retains, for each worker turn its scope's supervisor started,
// the worker's workspace HEAD at the turn's start and at its end (#1739):
// the observations the loop guard's progress reducer (loop_progress.go)
// compares. Nothing here changes LoopGuard's counts; #1740 wires them.
//
// An observation is hataori's own read of the workspace, never what a
// worker or its agent says about it. The read changes nothing (see
// workspace.ObserveTurnHead). It is taken only through the thread's
// recorded machine: a workspace on another machine is not opened here, and
// its observation is unknown. Every observation is stored with what it was
// taken for: the scope, the thread, the session and turn, and the workspace,
// so that a reader never compares the start of one turn with the end of
// another, or one workspace with the one that replaced it.
//
// The start is read once the turn's turn_started is in the event log, the
// end once its turn_ended is. A read that cannot be shown to have happened
// in its place is unknown: a start read after the turn ended, and an end read
// after the thread's next turn started, or after its workspace was reopened.
// A start read late can only include more of the turn's own work, so it can
// hide progress but never make it.
//
// The observer reads the log from where its last stored observation was, so
// a restart neither loses an observation nor reads one twice: the first
// stored for a turn's side is kept.

// HeadObserver records the workspace HEAD observations of Scope's worker
// turns.
type HeadObserver struct {
	Core  *core.Core
	Scope string
	Log   *slog.Logger

	// observe reads a local workspace's HEAD; tests replace it.
	observe func(ctx context.Context, dir string) workspace.TurnHead
	// now is the time stored with an observation; tests replace it.
	now func() time.Time
}

// The sides of a turn that are observed.
const (
	headBefore = "before"
	headAfter  = "after"
)

// Reasons of an unknown observation. Like the workspace's own reasons, they
// are the only text an observation carries.
const (
	headOtherMachine = "workspace on another machine"
	headNoWorkspace  = "no workspace"
	headLate         = "read after its place"
	headNoThread     = "thread not found"
)

// Run records observations until ctx ends. A failure to read the log or the
// store is logged, and reading starts again from the stored position.
func (o *HeadObserver) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if err := o.run(ctx); err != nil && ctx.Err() == nil {
			o.Log.Error("supervisor workspace heads", "scope", o.Scope, "err", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

func (o *HeadObserver) run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	from, err := o.start(ctx)
	if err != nil {
		return err
	}
	in := make(chan control.Event)
	followed := make(chan error, 1)
	go func() {
		followed <- o.Core.Store.Follow(ctx, control.Filter{Scope: o.Scope}, from, in)
		close(in)
	}()
	defer func() {
		cancel()
		for range in { // let Follow see ctx and stop
		}
	}()
	for e := range in {
		if err := o.handle(ctx, e); err != nil {
			return err
		}
	}
	return <-followed
}

// start returns the position after which the log is read: that of the last
// observation stored for the scope; for a scope with none, the end of the
// log, so that a first run does not read the workspaces for turns long
// past.
func (o *HeadObserver) start(ctx context.Context) (uint64, error) {
	db := o.Core.Store.DB
	var pos int64
	err := db.QueryRowContext(ctx, `SELECT coalesce(max(pos), 0) FROM turn_heads WHERE scope = ?`, o.Scope).Scan(&pos)
	if err == nil && pos == 0 {
		err = db.QueryRowContext(ctx, `SELECT coalesce(max(pos), 0) FROM events`).Scan(&pos)
	}
	if err != nil {
		return 0, fmt.Errorf("supervisor: workspace heads: %w", err)
	}
	return uint64(pos), nil
}

// handle observes the workspace for e, when e starts or ends a turn the
// scope's supervisor started in one of its threads.
func (o *HeadObserver) handle(ctx context.Context, e control.Event) error {
	side := ""
	switch e.Kind {
	case "turn_started":
		side = headBefore
	case TurnEnded:
		side = headAfter
	default:
		return nil
	}
	if e.Thread == 0 || e.Scope != o.Scope {
		return nil
	}
	var d struct {
		Session *int64 `json:"session"`
		Turn    *int64 `json:"turn"`
		From    string `json:"from"`
	}
	if json.Unmarshal(e.Data, &d) != nil || d.Session == nil || d.Turn == nil || d.From != ID(o.Scope) {
		return nil
	}
	db := o.Core.Store.DB
	var n int
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM turn_heads WHERE session_id = ? AND turn = ? AND side = ?`,
		*d.Session, *d.Turn, side).Scan(&n); err != nil {
		return fmt.Errorf("supervisor: workspace heads: %w", err)
	}
	if n > 0 {
		return nil // read before a restart: the first read is kept
	}
	obs, reason, err := o.read(ctx, e, side, *d.Session, *d.Turn)
	if err != nil {
		return err
	}
	return o.keep(ctx, e, side, obs, reason)
}

// read observes the workspace of e's thread for side of turn (session,
// turn), and says what it was taken for; the reason says why it is not
// known.
func (o *HeadObserver) read(ctx context.Context, e control.Event, side string, session, turn int64) (loopProgressObservation, string, error) {
	db := o.Core.Store.DB
	obs := loopProgressObservation{Scope: o.Scope, Worker: e.Thread, Session: session, Turn: turn, State: loopProgressHeadUnknown}
	unknown := func(reason string) (loopProgressObservation, string, error) {
		obs.State, obs.Head = loopProgressHeadUnknown, ""
		return obs, reason, nil
	}
	var machine, dir string
	err := db.QueryRowContext(ctx, `SELECT coalesce(machine, ''), coalesce(workspace, '') FROM threads WHERE id = ? AND scope = ?`,
		int64(e.Thread), o.Scope).Scan(&machine, &dir)
	if errors.Is(err, sql.ErrNoRows) {
		return unknown(headNoThread)
	}
	if err != nil {
		return obs, "", fmt.Errorf("supervisor: workspace heads: %w", err)
	}
	// The workspace's generation: hataori reopening a thread may restore or
	// remake it.
	var cycle int64
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM events WHERE thread_id = ? AND kind = 'reopened' AND pos < ?`,
		int64(e.Thread), int64(e.Pos)).Scan(&cycle); err != nil {
		return obs, "", fmt.Errorf("supervisor: workspace heads: %w", err)
	}
	obs.Workspace = machine + "/" + strconv.FormatInt(int64(e.Thread), 10) + "/" + strconv.FormatInt(cycle, 10)
	switch {
	case machine != store.LocalMachine:
		// Its path names a directory on that machine: never open it here.
		return unknown(headOtherMachine)
	case dir == "":
		return unknown(headNoWorkspace)
	}
	observe := o.observe
	if observe == nil {
		observe = workspace.ObserveTurnHead
	}
	h := observe(ctx, dir)
	obs.Workspace += "/" + h.Root
	switch h.State {
	case workspace.TurnHeadKnown:
		obs.State, obs.Head = loopProgressHeadKnown, h.Head
	case workspace.TurnHeadMissing:
		obs.State = loopProgressHeadMissing
	default:
		obs.State = loopProgressHeadFailed
	}
	if obs.State != loopProgressHeadKnown {
		return obs, h.Reason, nil
	}
	// Whether the read happened in its place, checked after it: a start
	// before the turn's end, an end before anything that comes after it in
	// the thread.
	late := `SELECT count(*) FROM events WHERE thread_id = ? AND pos > ? AND (kind IN ('turn_started', 'reopened')`
	args := []any{int64(e.Thread), int64(e.Pos)}
	if side == headBefore {
		late += ` OR (kind = 'turn_ended' AND json_extract(data, '$.session') = ? AND json_extract(data, '$.turn') = ?)`
		args = append(args, session, turn)
	}
	var n int
	if err := db.QueryRowContext(context.WithoutCancel(ctx), late+`)`, args...).Scan(&n); err != nil {
		return obs, "", fmt.Errorf("supervisor: workspace heads: %w", err)
	}
	if n > 0 {
		return unknown(headLate)
	}
	return obs, "", nil
}

// keep stores obs as the observation of side, unless one is stored already.
// It is stored also when ctx ended during the read, as the interrupted
// observation it is.
func (o *HeadObserver) keep(ctx context.Context, e control.Event, side string, obs loopProgressObservation, reason string) error {
	now := time.Now
	if o.now != nil {
		now = o.now
	}
	_, err := o.Core.Store.DB.ExecContext(context.WithoutCancel(ctx), `INSERT INTO turn_heads
		(session_id, turn, side, scope, thread_id, workspace, state, head, reason, pos, at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT (session_id, turn, side) DO NOTHING`,
		obs.Session, obs.Turn, side, obs.Scope, int64(obs.Worker), obs.Workspace, string(obs.State), obs.Head, reason,
		int64(e.Pos), now().UnixMilli())
	if err != nil {
		return fmt.Errorf("supervisor: workspace heads: %w", err)
	}
	return nil
}

// turnHeads returns the retained observations of the start and the end of
// worker's turn (session, turn) in scope, as the progress reducer takes
// them. A side never observed, or observed for another scope or thread, is
// unknown and names the turn it was asked for, so it never matches anything.
func turnHeads(ctx context.Context, db *sql.DB, scope string, worker control.ThreadID, session, turn int64) (before, after loopProgressObservation, err error) {
	asked := loopProgressObservation{Scope: scope, Worker: worker, Session: session, Turn: turn, State: loopProgressHeadUnknown}
	before, after = asked, asked
	rows, err := db.QueryContext(ctx, `SELECT side, scope, thread_id, workspace, state, head FROM turn_heads
		WHERE session_id = ? AND turn = ?`, session, turn)
	if err != nil {
		return asked, asked, fmt.Errorf("supervisor: workspace heads: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		obs := loopProgressObservation{Session: session, Turn: turn}
		var side, state string
		var thread int64
		if err := rows.Scan(&side, &obs.Scope, &thread, &obs.Workspace, &state, &obs.Head); err != nil {
			return asked, asked, fmt.Errorf("supervisor: workspace heads: %w", err)
		}
		obs.Worker, obs.State = control.ThreadID(thread), loopProgressHeadState(state)
		if obs.Scope != scope || obs.Worker != worker {
			continue
		}
		switch side {
		case headBefore:
			before = obs
		case headAfter:
			after = obs
		}
	}
	if err := rows.Err(); err != nil {
		return asked, asked, fmt.Errorf("supervisor: workspace heads: %w", err)
	}
	return before, after, nil
}
