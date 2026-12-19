package core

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
	"github.com/yousan/hataori/internal/handoff"
)

// Moving a worker thread to its scope's fallback agent (#2144): when a
// worker turn fails because its agent's usage window is used up, the thread
// goes on in a new session on the scope's fallback agent, in the same
// workspace, with the pointer handoff as its first input. The switch is
// SwitchAgent's; the decision is decideWorkerFallback's.

// workerFallbackKey is the key of the SwitchAgent call that moves a thread
// to its fallback, followed by the thread's number: one per thread, so that
// a thread moves at most once, and a repeated call switches nothing again.
const workerFallbackKey = "worker fallback "

// workerFallbackCatchUp is how long ago the limit failure of a thread that
// Run finds when it starts may have been for the thread to move: one that
// failed long before, as before the fallback was configured, stays as it
// is until its next turn fails.
const workerFallbackCatchUp = 24 * time.Hour

// workerFallbackInbox is the inbox key of thread id's move.
func workerFallbackInbox(scope string, id control.ThreadID) string {
	return "switch:" + scope + "\x00" + workerFallbackKey + strconv.FormatInt(int64(id), 10)
}

// WorkerFallbackMove returns the session that thread id of scope moved to
// on its scope's fallback agent, and false when it never moved. It reads q,
// the store's database or one of its transactions; a chat front end reads
// it to tell a session_replaced event of the move from another switch.
func WorkerFallbackMove(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, scope string, id control.ThreadID) (int64, bool, error) {
	return switchedIn(ctx, q, workerFallbackInbox(scope, id))
}

// FallbackThread is what WorkerFallbacks.Facts and Core.HandoffFacts are
// told about a thread that moves to another agent: its number, scope,
// machine, workspace and repository.
type FallbackThread struct {
	ID                        control.ThreadID
	Scope, Machine, Dir, Repo string
}

// WorkerFallbacks moves worker threads to their scope's fallback agent. Run
// follows the event log; it acts only in scopes whose Scope.Fallback is set.
type WorkerFallbacks struct {
	Core *Core
	// The move acts as whoever started the thread (starter), not as the
	// owner who configured the fallback, so that a thread never moves to an
	// agent its starter could not start.
	// Facts tells what is known of a thread's work for its handoff: its
	// branch, head commit and linked pull request. Nil, or any fact empty,
	// leaves it out of the handoff.
	Facts func(context.Context, FallbackThread) handoff.Facts
	Log   *slog.Logger
	// Retry is how often a thread that was busy when it was to move is
	// tried again; 0 for five seconds.
	Retry time.Duration
}

// Run moves the threads that are to move, until ctx ends: first those whose
// last turn already failed for the limit in the last workerFallbackCatchUp,
// as before a restart, and then each thread whose turn fails so.
func (w *WorkerFallbacks) Run(ctx context.Context) {
	if !w.any() {
		return
	}
	for ctx.Err() == nil {
		if err := w.run(ctx); err != nil && ctx.Err() == nil {
			w.Log.Error("worker fallback", "err", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

// any reports whether a scope has a fallback.
func (w *WorkerFallbacks) any() bool {
	for _, sc := range w.Core.Scopes {
		if sc.Fallback != nil {
			return true
		}
	}
	return false
}

func (w *WorkerFallbacks) run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	db := w.Core.Store.DB
	var from int64
	if err := db.QueryRowContext(ctx, `SELECT coalesce(max(pos), 0) FROM events`).Scan(&from); err != nil {
		return fmt.Errorf("core: worker fallback: %w", err)
	}
	// The threads whose turn failed before: those that are idle or asleep
	// now; one that runs now ends its turn after from.
	rows, err := db.QueryContext(ctx, `SELECT id, scope FROM threads WHERE kind = ? AND confined = 0 AND state IN (?, ?)`,
		string(control.KindOrdinary), string(control.Idle), string(control.Asleep))
	if err != nil {
		return fmt.Errorf("core: worker fallback: %w", err)
	}
	var ids []control.ThreadID
	for rows.Next() {
		var (
			id    int64
			scope string
		)
		if err := rows.Scan(&id, &scope); err != nil {
			rows.Close()
			return fmt.Errorf("core: worker fallback: %w", err)
		}
		if sc, ok := w.Core.Scopes[scope]; ok && sc.Fallback != nil {
			ids = append(ids, control.ThreadID(id))
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("core: worker fallback: %w", err)
	}
	busy := map[control.ThreadID]bool{}
	since := time.Now().Add(-workerFallbackCatchUp)
	for _, id := range ids {
		if err := w.consider(ctx, id, since, busy); err != nil {
			return err
		}
	}

	in := make(chan control.Event)
	followed := make(chan error, 1)
	go func() {
		followed <- w.Core.Store.Follow(ctx, control.Filter{}, uint64(from), in)
		close(in)
	}()
	defer func() {
		cancel()
		for range in { // let Follow see ctx and stop
		}
	}()
	every := w.Retry
	if every <= 0 {
		every = 5 * time.Second
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case e, ok := <-in:
			if !ok {
				return <-followed
			}
			if e.Thread == 0 || e.Kind != "turn_ended" && !busy[e.Thread] {
				continue
			}
			if sc, ok := w.Core.Scopes[e.Scope]; !ok || sc.Fallback == nil {
				continue
			}
			if err := w.consider(ctx, e.Thread, time.Time{}, busy); err != nil {
				return err
			}
		case <-tick.C:
			for id := range busy {
				if err := w.consider(ctx, id, time.Time{}, busy); err != nil {
					return err
				}
			}
		}
	}
}

// consider moves thread id when it is to move, and its last turn ended at
// or after since, when since is not zero. A thread that is busy, as
// one whose session has not gone idle yet, is kept in busy and tried again;
// any other refusal is logged, and the thread is not tried again until its
// next turn ends. Only a failure to read the store is returned.
func (w *WorkerFallbacks) consider(ctx context.Context, id control.ThreadID, since time.Time, busy map[control.ThreadID]bool) error {
	delete(busy, id)
	t, fb, move, wait, err := w.decide(ctx, id, since)
	if err != nil {
		return err
	}
	if wait {
		busy[id] = true
		return nil
	}
	if !move {
		return nil
	}
	// As whoever Start checked, not as the owner: the owner's subscription
	// is not shared with a thread because a fallback is configured.
	caller, approver, err := w.starter(ctx, id, t.Scope)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		var refused starterRefused
		if errors.As(err, &refused) {
			w.Log.Warn("worker fallback: the thread did not move", "thread", int64(id), "scope", t.Scope, "agent", fb.Agent, "err", err)
			return nil
		}
		return err
	}
	var facts handoff.Facts
	if w.Facts != nil {
		facts = w.Facts(ctx, t)
	}
	text, err := handoff.Compose(ctx, w.Core.Store.DB, id, facts)
	if err != nil {
		return fmt.Errorf("core: worker fallback of thread %d: %w", id, err)
	}
	a := w.Core.As(caller).(*api)
	a.approver = approver
	sid, err := a.switchAgent(ctx, SwitchRequest{Thread: id, Agent: fb.Agent, Model: fb.Model, Effort: fb.Effort,
		Key: workerFallbackKey + strconv.FormatInt(int64(id), 10), Input: control.Input{Text: text}})
	switch {
	case errors.Is(err, ErrBusy):
		busy[id] = true
	case err != nil && sid == 0:
		if ctx.Err() != nil {
			return nil
		}
		w.Log.Warn("worker fallback: the thread did not move", "thread", int64(id), "scope", t.Scope, "agent", fb.Agent, "err", err)
	case err != nil:
		w.Log.Error("worker fallback: the thread moved, but its new session did not launch", "thread", int64(id), "scope", t.Scope,
			"agent", fb.Agent, "session", sid, "err", err)
	default:
		w.Log.Info("worker fallback: the thread moved", "thread", int64(id), "scope", t.Scope, "agent", fb.Agent, "session", sid)
	}
	return nil
}

// decide reads what decideWorkerFallback needs about thread id, and says
// whether it moves, to fb, or is to be tried again (wait) because its
// session is not idle or asleep yet. Only the last turn of the thread
// counts, and only when its current session ran it, and, when since is not
// zero, it ended at or after since.
func (w *WorkerFallbacks) decide(ctx context.Context, id control.ThreadID, since time.Time) (t FallbackThread, fb ScopeFallback, move, wait bool, err error) {
	db := w.Core.Store.DB
	var (
		kind     string
		confined bool
		sid      int64
		agent    string
		state    string
	)
	t.ID = id
	err = db.QueryRowContext(ctx, `SELECT t.scope, t.kind, t.confined, coalesce(t.machine, ''), coalesce(t.workspace, ''), t.repo,
		s.id, s.agent, s.state
		FROM threads t JOIN sessions s ON s.thread_id = t.id WHERE t.id = ? ORDER BY s.id DESC LIMIT 1`, int64(id)).
		Scan(&t.Scope, &kind, &confined, &t.Machine, &t.Dir, &t.Repo, &sid, &agent, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return t, fb, false, false, nil
	}
	if err != nil {
		return t, fb, false, false, fmt.Errorf("core: worker fallback of thread %d: %w", id, err)
	}
	sc, ok := w.Core.Scopes[t.Scope]
	if !ok || sc.Fallback == nil {
		return t, fb, false, false, nil
	}
	fb = *sc.Fallback

	var (
		ekind string
		data  []byte
		at    int64
	)
	err = db.QueryRowContext(ctx, `SELECT kind, data, time FROM events WHERE thread_id = ? AND kind IN ('turn_started', 'turn_ended')
		ORDER BY pos DESC LIMIT 1`, int64(id)).Scan(&ekind, &data, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return t, fb, false, false, nil
	}
	if err != nil {
		return t, fb, false, false, fmt.Errorf("core: worker fallback of thread %d: %w", id, err)
	}
	var d struct {
		Session int64  `json:"session"`
		Outcome string `json:"outcome"`
		Reason  string `json:"reason"`
	}
	if ekind != "turn_ended" || json.Unmarshal(data, &d) != nil || d.Session != sid ||
		!since.IsZero() && at < since.UnixMilli() {
		return t, fb, false, false, nil
	}
	_, moved, err := switchedIn(ctx, db, workerFallbackInbox(t.Scope, id))
	if err != nil {
		return t, fb, false, false, err
	}
	move, _ = decideWorkerFallback(workerFallbackInput{Outcome: d.Outcome, Reason: d.Reason, Kind: control.ThreadKind(kind),
		Confined: confined, Agent: agent, FallbackAgent: fb.Agent, Moved: moved})
	if !move {
		return t, fb, false, false, nil
	}
	switch control.State(state) {
	case control.Idle, control.Asleep:
		return t, fb, true, false, nil
	case control.Closed, control.Removed, control.Failed:
		return t, fb, false, false, nil
	}
	return t, fb, false, true, nil
}

// starterRefused is why the thread's starter cannot be told: the move is
// not made, and is not an error of the store.
type starterRefused string

func (e starterRefused) Error() string { return string(e) }

// starter returns the caller that Start checked for thread id of scope:
// the id its thread_created event records it came from (a person, or a
// supervisor or plugin, which Start exempts from the subscription check),
// else the person its row names. A thread started from an approved proposal
// also returns its approver, as Start did (#2028). It is a starterRefused
// when the start cannot be told, or its person is not listed any more: the
// move then fails closed.
func (w *WorkerFallbacks) starter(ctx context.Context, id control.ThreadID, scope string) (control.Caller, *control.Caller, error) {
	db := w.Core.Store.DB
	caller := control.Caller{Scopes: []string{scope}, May: control.OpRead | control.OpStart}
	var (
		by   string
		data []byte
	)
	if err := db.QueryRowContext(ctx, `SELECT started_by FROM threads WHERE id = ?`, int64(id)).Scan(&by); err != nil {
		return caller, nil, fmt.Errorf("core: worker fallback of thread %d: %w", id, err)
	}
	err := db.QueryRowContext(ctx, `SELECT data FROM events WHERE thread_id = ? AND kind = 'thread_created' ORDER BY pos LIMIT 1`, int64(id)).Scan(&data)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return caller, nil, fmt.Errorf("core: worker fallback of thread %d: %w", id, err)
	}
	var created struct {
		From string `json:"from"`
		Via  string `json:"via"`
	}
	if len(data) > 0 {
		json.Unmarshal(data, &created)
	}
	if created.From != "" {
		caller.From = created.From
		if _, ok := w.Core.People.Resolve(created.From); !ok {
			return caller, nil, starterRefused("the thread's starter is not a person of the instance")
		}
	} else {
		name, ok := w.Core.People.Recorded(by, w.Core.Scopes[scope].Owner)
		if by != "" && by == w.Core.People.Owner() {
			name, ok = by, true
		}
		if !ok {
			return caller, nil, starterRefused("the thread's starter is not a person of the instance")
		}
		caller.Principal = control.Principal(name)
	}
	if created.Via != control.ViaProposal {
		return caller, nil, nil
	}
	var by2, from string
	err = db.QueryRowContext(ctx, `SELECT approved_by, approved_from FROM proposals WHERE action = 'start' AND target = ? ORDER BY id LIMIT 1`, int64(id)).Scan(&by2, &from)
	if errors.Is(err, sql.ErrNoRows) || err == nil && by2 == "" && from == "" {
		return caller, nil, starterRefused("the thread's start was a proposal whose approver is not recorded")
	}
	if err != nil {
		return caller, nil, fmt.Errorf("core: worker fallback of thread %d: %w", id, err)
	}
	return caller, &control.Caller{Principal: control.Principal(by2), From: from}, nil
}
