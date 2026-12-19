package supervisor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
)

// LoopGuard stops a worker thread from waking its scope's supervisor
// after Cycles cycles with no person's message in between (design,
// section 7.1). A cycle on thread W is a turn of W started by the
// supervisor's input, its end, and the supervisor's wake that told it: a
// wake (a supervisor turn whose key starts with WakeKeyPrefix) that covers
// such a turn end. Only a turn that started after the last reset counts,
// so a person's message delivered into one takes it out. Several such ends
// in one wake are one cycle.
//
// What a person does resets W's count: in W, an input or an answer from
// anyone but the supervisor, or a turn typed at W's terminal; in W's
// effective supervisor home, a person's input or answer (not the wake or
// startup input hataori gives there). Own-thread terminal turns and a
// person's decisions there retain their scope-wide reset behavior. A message
// held in the own thread or a conversation during the supervisor's usage
// limit counts at its durable write boundary, as a person's input in that
// thread, not as part of the wake that gives it.
//
// It counts from the event log, so a restart keeps the counts. A thread
// at the count does not wake the supervisor: Admit drops its turn ends.
// Other threads keep waking it. A person is told once for each stop, in
// the supervisor's thread, naming the thread and its home: when the wake
// that makes the last cycle was accepted (Woken), or else at the first turn
// end dropped. It is the waker's first gate, in front of the budget, so that
// what it drops spends nothing.
type LoopGuard struct {
	Core   *core.Core
	Scope  string
	Cycles int // the count; 0 turns the guard off
	// Tell is the budget's: a line in a thread, once for each key.
	Tell func(ctx context.Context, thread control.ThreadID, key, text string) error
	Log  *slog.Logger

	mu sync.Mutex
	// Incremental reset projections of the confined threads' events.
	resets map[control.ThreadID]*loopResetCursor
	told   map[string]bool // notice keys told by this run
}

var (
	_ Gate  = (*LoopGuard)(nil)
	_ Woken = (*LoopGuard)(nil)
)

type turnRef struct{ session, turn int64 }

// Each worker replays the immutable event log against its event-time homes.
// Keeping a cursor per worker also lets a newly observed worker replay old
// resets without borrowing another worker's current home or scan position.
type loopResetCursor struct {
	scanned     uint64
	heldScanned uint64 // the position of the last held boundary read
	reset       uint64
	skip        map[turnRef]bool
}

// LoopKeyPrefix starts the key of a loop guard's notice; the rest is the
// thread and the position of the last reset before it stopped.
const LoopKeyPrefix = "hataori-loop-"

// startedKeyPrefix starts the key of every input hataori itself gives a
// supervisor's thread: its first message (StartKey) and each wake
// (WakeKeyPrefix).
const startedKeyPrefix = "hataori-"

// Admit drops the threads that reached the count, and tells a person once
// for each.
func (g *LoopGuard) Admit(ctx context.Context, scope string, threads []Ended) ([]Ended, time.Time, error) {
	if g.Cycles <= 0 {
		return threads, time.Time{}, nil
	}
	var kept []Ended
	for _, t := range threads {
		home, err := (&Waker{Core: g.Core, Scope: g.Scope}).homeOf(ctx, t.Event)
		if err != nil {
			return nil, time.Time{}, err
		}
		svReset, err := g.supervisorReset(ctx, t.Thread)
		if err != nil {
			return nil, time.Time{}, err
		}
		n, reset, err := g.count(ctx, t.Thread, svReset, 0, home)
		if err != nil {
			return nil, time.Time{}, err
		}
		if n < g.Cycles || t.Failure != nil { // a failed start is no round
			kept = append(kept, t)
			continue
		}
		g.tell(ctx, t.Thread, n, reset, home)
	}
	return kept, time.Time{}, nil
}

// Woken tells a person of each thread whose count the accepted wake, which
// covers the events up to to, made reach the limit. The wake counts though
// its turn_started may not be in the log yet, as for a wake that starts
// the agent of an asleep thread (#676).
func (g *LoopGuard) Woken(ctx context.Context, scope string, to uint64, threads []Ended) error {
	if g.Cycles <= 0 {
		return nil
	}
	for _, t := range threads {
		home, err := (&Waker{Core: g.Core, Scope: g.Scope}).homeOf(ctx, t.Event)
		if err != nil {
			return err
		}
		svReset, err := g.supervisorReset(ctx, t.Thread)
		if err != nil {
			return err
		}
		n, reset, err := g.count(ctx, t.Thread, svReset, to, home)
		if err != nil {
			return err
		}
		if n >= g.Cycles {
			g.tell(ctx, t.Thread, n, reset, home)
		}
	}
	return nil
}

// Count returns the cycles on thread w since the last reset, and the
// position of that reset (0 for none).
func (g *LoopGuard) Count(ctx context.Context, w control.ThreadID) (int, uint64, error) {
	svReset, err := g.supervisorReset(ctx, w)
	if err != nil {
		return 0, 0, err
	}
	var pos uint64
	if err := g.Core.Store.DB.QueryRowContext(ctx, `SELECT coalesce(max(pos), 0) + 1 FROM events`).Scan(&pos); err != nil {
		return 0, 0, err
	}
	home, err := (&Waker{Core: g.Core, Scope: g.Scope}).homeOf(ctx, control.Event{Thread: w, Pos: pos})
	if err != nil {
		return 0, 0, err
	}
	return g.count(ctx, w, svReset, 0, home)
}

// supervisorReset replays person inputs/answers in the confined threads for
// just w. Home matching uses the position of the person's action, never the
// worker's current home. The log retains the facts across restarts; the cache
// is only an incremental projection. Own-thread terminal turns and decisions
// keep their existing reset behavior.
func (g *LoopGuard) supervisorReset(ctx context.Context, w control.ThreadID) (uint64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.resets == nil {
		g.resets = make(map[control.ThreadID]*loopResetCursor)
	}
	cursor := g.resets[w]
	if cursor == nil {
		cursor = &loopResetCursor{skip: make(map[turnRef]bool)}
		g.resets[w] = cursor
	}
	rows, err := g.Core.Store.DB.QueryContext(ctx, `SELECT e.pos, e.thread_id, t.kind, e.kind, e.data FROM events e
  JOIN threads t ON t.id = e.thread_id
  WHERE t.scope = ? AND t.kind IN (?, ?) AND e.pos > ?
  AND e.kind IN ('turn_started', 'input', 'answer', 'approval_answered', 'proposal_answered') ORDER BY e.pos`,
		g.Scope, string(control.KindSupervisor), string(control.KindConversation), int64(cursor.scanned))
	if err != nil {
		return 0, fmt.Errorf("supervisor: loop guard: %w", err)
	}
	// Release the store's single connection before resolving historical homes.
	type action struct {
		pos        uint64
		thread     control.ThreadID
		threadKind control.ThreadKind
		kind       string
		data       []byte
	}
	var actions []action
	for rows.Next() {
		var a action
		if err := rows.Scan(&a.pos, &a.thread, &a.threadKind, &a.kind, &a.data); err != nil {
			rows.Close()
			return 0, fmt.Errorf("supervisor: loop guard: %w", err)
		}
		actions = append(actions, a)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, fmt.Errorf("supervisor: loop guard: %w", err)
	}
	for _, a := range actions {
		var d struct {
			Session int64  `json:"session"`
			Turn    int64  `json:"turn"`
			Key     string `json:"key"`
			By      string `json:"by"`
			Via     string `json:"via"`
		}
		json.Unmarshal(a.data, &d) // the store checked it against the schema
		ref := turnRef{d.Session, d.Turn}
		switch a.kind {
		case "turn_started":
			if d.By == "terminal" {
				if a.threadKind == control.KindSupervisor {
					cursor.reset = max(cursor.reset, a.pos)
				}
			} else if strings.HasPrefix(d.Key, startedKeyPrefix) {
				cursor.skip[ref] = true
			}
		case "input", "answer":
			if a.kind == "input" && d.Via == "terminal" {
				// A terminal prompt may arrive during an existing turn, without a
				// terminal turn_started. Keep the legacy own-thread-only exception.
				if a.threadKind == control.KindSupervisor {
					cursor.reset = max(cursor.reset, a.pos)
				}
			} else if a.kind == "input" && cursor.skip[ref] {
				delete(cursor.skip, ref) // hataori's own: a wake or the first message
			} else {
				reset, err := g.personHomeReset(ctx, w, a.pos, a.thread, a.threadKind, conversationLoopResetAction(a.kind), false)
				if err != nil {
					return 0, err
				}
				cursor.reset = max(cursor.reset, reset)
			}
		default:
			if a.threadKind == control.KindSupervisor {
				cursor.reset = max(cursor.reset, a.pos)
			}
		}
		cursor.scanned = a.pos
	}
	// A held message writes no event. Its durable boundary is after the last
	// existing event. Include lifecycle changes at that position, but not a
	// home transfer whose accepted input follows it (#1852). Delivery later as
	// a wake must not move that boundary. It resets the workers whose home was
	// the thread it was held in, own or conversation (#3013); a boundary kept
	// before the thread was recorded (thread 0) was held in the own thread.
	// Another thread may hold at the last position read, as a hold writes no
	// event, so that position is read again: applying a boundary twice is a
	// no-op. A boundary at 0, before any event, resets nothing.
	rows, err = g.Core.Store.DB.QueryContext(ctx, `SELECT h.pos, h.thread, coalesce(t.kind, '') FROM supervisor_held_resets h
  LEFT JOIN threads t ON t.id = h.thread
  WHERE h.scope = ? AND h.pos >= ? AND h.pos > 0 ORDER BY h.pos, h.thread`, g.Scope, int64(cursor.heldScanned))
	if err != nil {
		return 0, fmt.Errorf("supervisor: loop guard: %w", err)
	}
	type heldReset struct {
		pos    uint64
		thread control.ThreadID
		kind   control.ThreadKind
	}
	var held []heldReset
	for rows.Next() {
		var h heldReset
		if err := rows.Scan(&h.pos, &h.thread, &h.kind); err != nil {
			rows.Close()
			return 0, err
		}
		held = append(held, h)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, err
	}
	var own control.ThreadID
	for _, h := range held {
		if h.thread == 0 {
			if own == 0 {
				if own, _, err = g.Core.SupervisorThread(ctx, g.Scope); err != nil {
					return 0, err
				}
			}
			h.thread, h.kind = own, control.KindSupervisor
		}
		if h.thread != 0 && (h.kind == control.KindSupervisor || h.kind == control.KindConversation) {
			atHeld, err := g.personHomeReset(ctx, w, h.pos, h.thread, h.kind, conversationLoopResetInput, true)
			if err != nil {
				return 0, err
			}
			cursor.reset = max(cursor.reset, atHeld)
		}
		cursor.heldScanned = h.pos
	}
	return cursor.reset, nil
}

// personHomeReset projects one durable action onto the queried worker using
// the shared person-reset reducer. The complete replay remains in events and
// thread_homes (and held boundaries in supervisor_held_resets), so the
// projection needs no separate normalized-fact history.
func (g *LoopGuard) personHomeReset(ctx context.Context, w control.ThreadID, pos uint64, thread control.ThreadID, kind control.ThreadKind, action conversationLoopResetAction, held bool) (uint64, error) {
	lifecycleBefore := pos
	if held {
		lifecycleBefore++
	}
	home, err := (&Waker{Core: g.Core, Scope: g.Scope}).homeAt(ctx, control.Event{Thread: w, Pos: pos}, lifecycleBefore)
	if err != nil {
		return 0, err
	}
	if home == 0 && kind == control.KindSupervisor {
		// homeOf's zero is an authoritative own-reader fallback, while zero in
		// the reducer means unknown. Supply the explicit own-thread identity.
		home = thread
	}
	next, err := reduceConversationLoopReset(conversationLoopResetState{Scope: g.Scope}, conversationLoopResetFact{
		Position: pos, Scope: g.Scope, Thread: thread, Kind: kind, Action: action, Source: conversationLoopResetPerson,
		Workers: []conversationLoopResetWorker{{Worker: w, Scope: g.Scope, Home: home}},
	})
	if err != nil {
		return 0, err
	}
	return next.Resets[w], nil
}

// count returns the cycles on thread w since the last reset, of w or of
// its event-time supervisor home (svReset), and the position of that reset. A
// wake covering the events up to accepted counts as well, its turn
// started or not; 0 names none. Only the specified immutable home reader
// contributes cycles.
func (g *LoopGuard) count(ctx context.Context, w control.ThreadID, svReset, accepted uint64, readerHome control.ThreadID) (int, uint64, error) {
	db := g.Core.Store.DB
	from := ID(g.Scope)
	// The last thing a person did in w: the index on (thread, pos) is read
	// backwards, to the first that matches.
	var inW int64
	err := db.QueryRowContext(ctx, `SELECT pos FROM events WHERE thread_id = ?
		AND ((kind IN ('input', 'answer') AND coalesce(json_extract(data, '$.from'), '') != ?)
			OR (kind = 'turn_started' AND json_extract(data, '$.by') = 'terminal'))
		ORDER BY pos DESC LIMIT 1`, int64(w), from).Scan(&inW)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, 0, fmt.Errorf("supervisor: loop guard: %w", err)
	}
	reset := max(uint64(inW), svReset)

	// The ends of w's turns that the supervisor started since the reset:
	// started, not only ended, after it, so that a person's message
	// delivered into such a turn takes that turn out of the count (#454).
	// One pass over w's turn events since the reset, on its (thread, pos)
	// index.
	ends, err := supervisorEnds(ctx, db, w, reset, from)
	if err != nil || len(ends) == 0 {
		return 0, reset, err
	}
	// A full wake covers only its immutable reader's ends, even when a
	// closed conversation falls back to the own thread. Another home's
	// higher position must not consume this worker's cycle allowance.
	rows, err := db.QueryContext(ctx, `SELECT e.thread_id, t.kind, json_extract(e.data, '$.key') FROM events e
		JOIN threads t ON t.id = e.thread_id WHERE e.kind = 'turn_started' AND e.pos > ?
		AND t.scope = ? AND t.kind IN (?, ?)
		AND substr(json_extract(e.data, '$.key'), 1, ?) = ?`, int64(ends[0]), g.Scope,
		string(control.KindSupervisor), string(control.KindConversation), len(WakeKeyPrefix), WakeKeyPrefix)
	if err != nil {
		return 0, 0, fmt.Errorf("supervisor: loop guard: %w", err)
	}
	type coverage struct {
		home control.ThreadID
		to   uint64
	}
	var wakes []coverage
	for rows.Next() {
		var thread control.ThreadID
		var kind, key string
		if err := rows.Scan(&thread, &kind, &key); err != nil {
			rows.Close()
			return 0, 0, fmt.Errorf("supervisor: loop guard: %w", err)
		}
		to, recipient, ok := ParseWakeKey(key)
		if !ok || (recipient != 0 && recipient != thread) || WakeReminders(key) != nil {
			continue
		}
		if only := WakeOnly(key); only != nil && !slices.Contains(only, w) {
			continue
		}
		var home control.ThreadID
		if _, origin, suffixed := strings.Cut(key, "~"); suffixed {
			n, err := strconv.ParseInt(origin, 10, 64)
			if err != nil || n <= 0 {
				continue
			}
			home = control.ThreadID(n)
		}
		if kind == string(control.KindConversation) && home != thread {
			continue // only home-reader wakes extend the existing guard
		}
		wakes = append(wakes, coverage{home, to})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return 0, 0, fmt.Errorf("supervisor: loop guard: %w", err)
	}
	if accepted > 0 {
		wakes = append(wakes, coverage{readerHome, accepted})
	}
	sort.Slice(wakes, func(i, j int) bool { return wakes[i].to < wakes[j].to })
	told := map[coverage]bool{}
	resolver := &Waker{Core: g.Core, Scope: g.Scope}
	for _, p := range ends {
		home, err := resolver.homeOf(ctx, control.Event{Thread: w, Pos: p})
		if err != nil {
			return 0, 0, err
		}
		for _, wake := range wakes {
			if home == readerHome && wake.to >= p && wake.home == home {
				told[wake] = true
				break
			}
		}
	}
	return len(told), reset, nil
}

// supervisorEnds returns the positions of the turn ends of w after reset
// whose turns the caller from started, and started after reset too.
func supervisorEnds(ctx context.Context, db *sql.DB, w control.ThreadID, reset uint64, from string) ([]uint64, error) {
	rows, err := db.QueryContext(ctx, `SELECT pos, kind, json_extract(data, '$.session'), json_extract(data, '$.turn'),
		coalesce(json_extract(data, '$.from'), ''), coalesce(json_extract(data, '$.outcome'), ''),
		coalesce(json_extract(data, '$.background'), 0) FROM events
		WHERE thread_id = ? AND pos > ? AND kind IN ('turn_started', 'turn_ended') ORDER BY pos`, int64(w), int64(reset))
	if err != nil {
		return nil, fmt.Errorf("supervisor: loop guard: %w", err)
	}
	defer rows.Close()
	started := map[turnRef]bool{}
	var out []uint64
	for rows.Next() {
		var (
			pos               int64
			kind, by, outcome string
			session, turn     sql.NullInt64
			background        int64
		)
		if err := rows.Scan(&pos, &kind, &session, &turn, &by, &outcome, &background); err != nil {
			return nil, fmt.Errorf("supervisor: loop guard: %w", err)
		}
		if !session.Valid || !turn.Valid {
			continue // the schema has both; a row without them matches nothing
		}
		ref := turnRef{session.Int64, turn.Int64}
		switch {
		case kind == "turn_started":
			started[ref] = true
		case outcome == "completion" && background > 0:
			// It waits for its background tasks and wakes nobody (#672),
			// so it is no cycle.
		case by == from && started[ref]:
			out = append(out, uint64(pos))
		}
	}
	return out, rows.Err()
}

// LoopNotice is the line that tells a person thread w no longer wakes the
// supervisor. home is w's effective supervisor home at the stop: the
// conversation it was started from, or 0 when that is the supervisor's own
// thread. The notice names both threads where a person's message lets w wake
// the supervisor again: w itself, whatever its home, and that home.
func LoopNotice(w control.ThreadID, cycles int, home control.ThreadID) string {
	where := fmt.Sprintf("A person's message in thread #%d, or here, lets it wake the supervisor again.", w)
	if home != 0 {
		where = fmt.Sprintf("A person's message in thread #%d, or in its conversation thread #%d, lets it wake the supervisor again.", w, home)
	}
	return fmt.Sprintf("Thread #%d went back and forth with the supervisor %d times with no person's message in between, so from now on it does not wake the supervisor. %s",
		w, cycles, where)
}

// tell puts the notice for w in the scope's supervisor thread, once for
// that stop: the key names w and the reset before it, and the notice names
// w's effective home.
func (g *LoopGuard) tell(ctx context.Context, w control.ThreadID, n int, reset uint64, home control.ThreadID) {
	key := fmt.Sprintf("%s%d-%d", LoopKeyPrefix, w, reset)
	g.mu.Lock()
	done := g.told[key]
	g.mu.Unlock()
	if done {
		return // by this run; the notice's key keeps it once across runs
	}
	sv, _, err := g.Core.SupervisorThread(ctx, g.Scope)
	if err == nil && sv != 0 && g.Tell != nil {
		err = g.Tell(ctx, sv, key, LoopNotice(w, n, home))
	}
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			g.Log.Error("supervisor loop guard: telling a person", "scope", g.Scope, "thread", int64(w), "err", err)
		}
		return
	}
	g.mu.Lock()
	if g.told == nil {
		g.told = map[string]bool{}
	}
	g.told[key] = true
	g.mu.Unlock()
	g.Log.Info("supervisor loop guard: a thread no longer wakes the supervisor", "scope", g.Scope, "thread", int64(w), "cycles", n)
}
