package supervisor

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// Routine reports whether e, a worker's turn end, needs no judgment by
// itself: it completed with no background task running, and it was not
// started by a person (a caller other than the supervisor of scope, or a
// person at the agent's terminal). Routine does not see the events around
// it: the waker also asks that the turn had no person's message in it and
// left no question open (holdRoutine).
func Routine(e control.Event, scope string) bool {
	var d struct {
		By         string `json:"by"`
		From       string `json:"from"`
		Outcome    string `json:"outcome"`
		Background int    `json:"background"`
	}
	json.Unmarshal(e.Data, &d) // the store checked the event against its schema
	if e.Kind != TurnEnded || d.Outcome != "completion" || d.Background > 0 {
		return false
	}
	switch d.By {
	case "agent":
		return true
	case "caller":
		return d.From == ID(scope)
	}
	return false // a person at the terminal, or what this reader does not know
}

// holdRoutine decides about e, a worker's turn end just folded into ended,
// whose thread had one there already (had): with WakeEvery it is held, and
// opens no quiet period, when it is routine (Routine), its thread is not
// marked for a person, no turn end that does wake was folded for the thread
// before it, and, as the event log says up to e, its turn had no person's
// input or answer and its session leaves no question open. A held one goes
// with the next wake, or wakes the supervisor itself once WakeEvery has
// passed (routineDue). It is decided from the log alone, so a daemon that
// restarts before the wake decides the same again.
func (r *waking) holdRoutine(ctx context.Context, e control.Event, had bool) (bool, error) {
	if r.routine == nil {
		r.routine = map[control.ThreadID]bool{}
	}
	if r.w.WakeEvery <= 0 || r.asks[e.Thread] || had && !r.routine[e.Thread] || !Routine(e, r.w.Scope) {
		delete(r.routine, e.Thread)
		return false, nil
	}
	var d struct {
		Session int64 `json:"session"`
		Turn    int64 `json:"turn"`
	}
	json.Unmarshal(e.Data, &d)
	var needs bool
	err := r.w.Core.Store.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM events i WHERE i.thread_id = ? AND i.pos < ?
			AND i.kind IN ('input', 'answer') AND json_extract(i.data, '$.session') = ? AND json_extract(i.data, '$.turn') = ?
			AND coalesce(json_extract(i.data, '$.from'), '') != ?)
		OR EXISTS (SELECT 1 FROM events q WHERE q.thread_id = ? AND q.pos < ? AND q.kind = 'request'
			AND json_extract(q.data, '$.session') = ?
			AND NOT EXISTS (SELECT 1 FROM events a WHERE a.thread_id = q.thread_id AND a.pos > q.pos AND a.pos < ?
				AND a.kind IN ('answer', 'request_withdrawn') AND json_extract(a.data, '$.session') = ?
				AND json_extract(a.data, '$.request') = json_extract(q.data, '$.request')))`,
		int64(e.Thread), int64(e.Pos), d.Session, d.Turn, ID(r.w.Scope),
		int64(e.Thread), int64(e.Pos), d.Session, int64(e.Pos), d.Session).Scan(&needs)
	if err != nil {
		return false, fmt.Errorf("supervisor: whether a turn end is routine: %w", err)
	}
	if needs {
		delete(r.routine, e.Thread)
		return false, nil
	}
	r.routine[e.Thread] = true
	return true, nil
}

// routineDue returns when the held routine turn ends wake the supervisor
// by themselves: WakeEvery after the first of them, or after the last wake
// if that came later; false when none is held.
func (r *waking) routineDue() (time.Time, bool) {
	var first time.Time
	held := false
	for id, e := range r.ended {
		if r.routine[id] && (!held || e.Time.Before(first)) {
			first, held = e.Time, true
		}
	}
	if !held {
		return time.Time{}, false
	}
	if r.woke.After(first) {
		first = r.woke
	}
	return first.Add(r.w.WakeEvery), true
}

// wakes reports whether what is folded wakes the supervisor now: anything
// but held routine turn ends, or those once they are due.
func (r *waking) wakes() bool {
	if len(r.decided) > 0 || len(r.stale) > 0 || r.due || r.people > 0 {
		return true
	}
	for id := range r.ended {
		if !r.routine[id] {
			return true
		}
	}
	due, ok := r.routineDue()
	return ok && !r.w.clock().Now().Before(due)
}

// armEvery sets the timer towards when the held routine turn ends are due,
// a step at a time by the wall clock, as a gate's hold: a timer does not
// count the time the host slept. It waits for the stored events to be
// read, so that a due time passed while the daemon was down makes one wake
// with all of them.
func (r *waking) armEvery() {
	if r.every != nil || !r.caught {
		return
	}
	due, ok := r.routineDue()
	if !ok || !due.After(r.everyDone) {
		return
	}
	r.every = r.w.clock().After(min(max(due.Sub(r.w.clock().Now()), 0), holdStep))
}

// routineStep is the timer of armEvery: once the held routine turn ends are
// due, it makes their wake, unless a quiet period, a wake being sent, a
// retry or a gate's hold makes one anyway.
func (r *waking) routineStep(ctx context.Context) error {
	due, ok := r.routineDue()
	if !ok || r.w.clock().Now().Before(due) {
		return nil // armEvery takes the next step
	}
	r.everyDone = due
	if r.quiet != nil || r.sending != nil || r.retry != nil || !r.free() {
		return nil
	}
	return r.attempt(ctx)
}
