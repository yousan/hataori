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
// anyone but the supervisor, or a turn typed at W's terminal; in a
// supervisor thread of the scope, a person's message or answer (any input
// but those hataori gives there: a wake, and the first message of the
// thread), a person's decision of one of its proposals or interrupt
// requests, or a turn typed at its terminal. A message there that the
// supervisor's usage limit held for its next wake counts as of when it was
// written, not as part of the wake that gives it.
//
// It counts from the event log, so a restart keeps the counts. A thread
// at the count does not wake the supervisor: Admit drops its turn ends.
// Other threads keep waking it. A person is told once for each stop, in
// the supervisor's thread, naming the thread: when the wake that makes
// the last cycle was accepted (Woken), or else at the first turn end
// dropped. It is the waker's first gate, in front of the budget, so that
// what it drops spends nothing.
type LoopGuard struct {
	Core   *core.Core
	Scope  string
	Cycles int // the count; 0 turns the guard off
	// Tell is the budget's: a line in a thread, once for each key.
	Tell func(ctx context.Context, thread control.ThreadID, key, text string) error
	Log  *slog.Logger

	mu sync.Mutex
	// The supervisor threads' events read so far, for their last reset:
	// it only grows, so each read goes on from scanned.
	scanned uint64
	svReset uint64
	skip    map[turnRef]bool // turns hataori started, whose first input is not yet read
	told    map[string]bool  // notice keys told by this run
}

var (
	_ Gate  = (*LoopGuard)(nil)
	_ Woken = (*LoopGuard)(nil)
)

type turnRef struct{ session, turn int64 }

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
	svReset, err := g.supervisorReset(ctx)
	if err != nil {
		return nil, time.Time{}, err
	}
	var kept []Ended
	for _, t := range threads {
		home, err := (&Waker{Core: g.Core, Scope: g.Scope}).homeOf(ctx, t.Event)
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
		g.tell(ctx, t.Thread, n, reset)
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
	svReset, err := g.supervisorReset(ctx)
	if err != nil {
		return err
	}
	for _, t := range threads {
		home, err := (&Waker{Core: g.Core, Scope: g.Scope}).homeOf(ctx, t.Event)
		if err != nil {
			return err
		}
		n, reset, err := g.count(ctx, t.Thread, svReset, to, home)
		if err != nil {
			return err
		}
		if n >= g.Cycles {
			g.tell(ctx, t.Thread, n, reset)
		}
	}
	return nil
}

// Count returns the cycles on thread w since the last reset, and the
// position of that reset (0 for none).
func (g *LoopGuard) Count(ctx context.Context, w control.ThreadID) (int, uint64, error) {
	svReset, err := g.supervisorReset(ctx)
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

// supervisorReset returns the position of the last thing a person did in
// a supervisor's own thread of the scope, reading on from the events read
// before: turns hataori started there have their first input left out. A
// message held during a usage-limit stop counts as of when it was written.
func (g *LoopGuard) supervisorReset(ctx context.Context) (uint64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.skip == nil {
		g.skip = map[turnRef]bool{}
	}
	// A message held while the agent's usage limit stopped the supervisor
	// writes no event: the core keeps its position apart, past its delivery
	// and a restart (#1852).
	var held int64
	err := g.Core.Store.DB.QueryRowContext(ctx, `SELECT pos FROM supervisor_held_resets WHERE scope = ?`, g.Scope).Scan(&held)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("supervisor: loop guard: %w", err)
	}
	rows, err := g.Core.Store.DB.QueryContext(ctx, `SELECT pos, kind, data FROM events
		WHERE thread_id IN (SELECT id FROM threads WHERE scope = ? AND kind = ?) AND pos > ?
		AND kind IN ('turn_started', 'input', 'answer', 'approval_answered', 'proposal_answered') ORDER BY pos`, g.Scope, string(control.KindSupervisor), int64(g.scanned))
	if err != nil {
		return 0, fmt.Errorf("supervisor: loop guard: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			pos  int64
			kind string
			data []byte
		)
		if err := rows.Scan(&pos, &kind, &data); err != nil {
			return 0, fmt.Errorf("supervisor: loop guard: %w", err)
		}
		var d struct {
			Session int64  `json:"session"`
			Turn    int64  `json:"turn"`
			Key     string `json:"key"`
			By      string `json:"by"`
		}
		json.Unmarshal(data, &d) // the store checked it against the schema
		ref := turnRef{d.Session, d.Turn}
		switch kind {
		case "turn_started":
			if d.By == "terminal" {
				g.svReset = uint64(pos)
			} else if strings.HasPrefix(d.Key, startedKeyPrefix) {
				g.skip[ref] = true
			}
		case "input":
			if g.skip[ref] {
				delete(g.skip, ref) // hataori's own: a wake or the first message
			} else {
				g.svReset = uint64(pos)
			}
		default: // an answer; or a person's decision of one of its requests
			g.svReset = uint64(pos)
		}
		g.scanned = uint64(pos)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("supervisor: loop guard: %w", err)
	}
	return max(g.svReset, uint64(held)), nil
}

// count returns the cycles on thread w since the last reset, of w or of
// the supervisor's threads (svReset), and the position of that reset. A
// wake covering the events up to accepted counts as well, its turn
// started or not; 0 names none. Only the specified immutable home reader
// contributes cycles; existing person-reset semantics are unchanged.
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
// supervisor.
func LoopNotice(w control.ThreadID, cycles int) string {
	return fmt.Sprintf("Thread #%d went back and forth with the supervisor %d times with no person's message in between, so from now on it does not wake the supervisor. A person's message in thread #%d, or here, lets it wake the supervisor again.",
		w, cycles, w)
}

// tell puts the notice for w in the scope's supervisor thread, once for
// that stop: the key names w and the reset before it.
func (g *LoopGuard) tell(ctx context.Context, w control.ThreadID, n int, reset uint64) {
	key := fmt.Sprintf("%s%d-%d", LoopKeyPrefix, w, reset)
	g.mu.Lock()
	done := g.told[key]
	g.mu.Unlock()
	if done {
		return // by this run; the notice's key keeps it once across runs
	}
	sv, _, err := g.Core.SupervisorThread(ctx, g.Scope)
	if err == nil && sv != 0 && g.Tell != nil {
		err = g.Tell(ctx, sv, key, LoopNotice(w, n))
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
