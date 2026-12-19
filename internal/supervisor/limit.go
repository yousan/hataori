package supervisor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// LimitWait is how long the supervisor is not woken after one of its turns
// failed for its agent's usage limit, when the agent did not report when
// the used-up window resets.
const LimitWait = time.Hour

// LimitKeyPrefix starts the key of the notice that a supervisor's turn met
// its agent's usage limit (Tell); the rest is the position of its end.
const LimitKeyPrefix = "hataori-limit-"

// limitFailure reports whether e is a turn end that failed for the agent's
// usage limit.
func limitFailure(e control.Event) bool {
	if e.Kind != TurnEnded {
		return false
	}
	var d struct {
		Outcome string `json:"outcome"`
		Reason  string `json:"reason"`
	}
	json.Unmarshal(e.Data, &d) // the store checked the event against its schema
	return d.Outcome == "failure" && d.Reason == "limit"
}

// LimitStopped is the notice posted once in the supervisor's thread when
// one of its turns met its agent's usage limit: no turn of it starts before
// until, the window's reported reset when known, and what comes meanwhile
// waits for it.
func LimitStopped(until time.Time, known bool) string {
	when := "until " + dueTime(until) + ", when its usage window resets"
	if !known {
		when = fmt.Sprintf("for %s, until %s: it did not say when its usage window resets", span(LimitWait), dueTime(until))
	}
	return "The supervisor's agent reached its usage limit. It is not woken " + when +
		". The events of this channel, and messages written here, wait until then and are given to it in its first wake."
}

// LimitPassed is the notice of a stop that ended before the waker read the
// turn end that made it, as one read after a restart: until is its end.
func LimitPassed(until time.Time, known bool) string {
	when := "its usage window reset at " + dueTime(until)
	if !known {
		when = fmt.Sprintf("the wait of %s after it, as it did not say when its usage window resets, ended at %s", span(LimitWait), dueTime(until))
	}
	return "The supervisor's agent reached its usage limit, and " + when +
		", before hataori read the failure. It is woken again with what waited."
}

// LimitHeld is the notice of a stop that the supervisor's fallback holds:
// the reset at until, or the wait when the agent did not report one, does
// not wake it by itself; only a usage report that shows the fallback
// available, or the main's used-up windows reopened, does. passed tells
// that until is already past.
func LimitHeld(until time.Time, known, passed bool) string {
	when := "Its usage window is expected to reset at " + dueTime(until) + ", but that time alone does not wake it"
	if passed {
		when = "Its usage window was expected to reset at " + dueTime(until) + ", but that time alone does not wake it"
	}
	if !known {
		when = "It did not say when its usage window resets, and no wait alone wakes it"
	}
	return "The supervisor's agent reached its usage limit. " + when +
		": its next wake waits for a usage report that shows its fallback agent available, or its main agent's usage window reopened." +
		" The events of this channel, and messages written here, wait until then and are given to it in its first wake."
}

// HeldMessage is a message a person wrote in one of the supervisor's
// threads while its agent's usage limit stopped it.
type HeldMessage struct {
	ID        int64
	Thread    control.ThreadID
	Principal string
	Text      string
	At        time.Time
	// Outside is the message's outside sources: the wake that carries it is
	// marked with them (#1909).
	Outside []control.OutsideText
}

// heldOutside returns the outside sources of held, each once, in order.
func heldOutside(held []HeldMessage) []control.OutsideText {
	var out []control.OutsideText
	for _, m := range held {
		for _, source := range m.Outside {
			if !slices.Contains(out, source) {
				out = append(out, source)
			}
		}
	}
	return out
}

// withHeld adds the messages held during a stop to digest, a wake's text:
// its first line counts them, and they follow its body, each quoted.
func withHeld(digest string, held []HeldMessage, loc *time.Location) string {
	if len(held) == 0 {
		return digest
	}
	what := "1 message written to you waited for your usage limit to reset"
	if len(held) > 1 {
		what = fmt.Sprintf("%d messages written to you waited for your usage limit to reset", len(held))
	}
	first, rest, _ := strings.Cut(digest, "\n")
	if first == "hataori: ." {
		first = "hataori: " + what + "."
	} else {
		first = strings.TrimSuffix(first, ".") + ", and " + what + "."
	}
	var b strings.Builder
	b.WriteString(first + "\n" + rest)
	b.WriteString("\nWritten in your threads while your agent's usage limit stopped you:\n")
	for _, m := range held {
		fmt.Fprintf(&b, "\nThread %d, by %s at %s:\n", m.Thread, m.Principal, dueTime(m.At.In(loc)))
		for _, line := range strings.Split(m.Text, "\n") {
			b.WriteString(strings.TrimRight("> "+line, " ") + "\n")
		}
	}
	return b.String()
}

// heldStopped describes a refused delivery without quoting the held input or
// the plugin's reason, which could contain the input it refused.
func heldStopped(held []HeldMessage, loc *time.Location) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d held message(s) were not given to the supervisor because a plugin stopped the wake carrying them. They are kept and will not be given automatically. You may write them again.\n", len(held))
	for _, m := range held {
		fmt.Fprintf(&b, "\nBy %s at %s.", m.Principal, dueTime(m.At.In(loc)))
	}
	return b.String()
}

// stopped reports whether the supervisor's usage limit stops its wakes.
func (r *waking) stopped() bool { return !r.stop.IsZero() }

// stopStep waits, a step at a time, for the end of the stop, and reports
// whether it has not come yet by the wall clock.
func (r *waking) stopStep() bool {
	left := r.stop.Sub(r.w.clock().Now())

	if left <= 0 {
		return false
	}
	r.stopAt = r.w.clock().After(min(left, holdStep))
	return true
}

// limited handles e, a turn end of one of the supervisor's threads: one
// that failed for its agent's usage limit stops the wakes until the
// window's reported reset, or for LimitWait, and posts a notice once; one
// that completed ends a stop. A turn end the stored stop is past already,
// as one read again after a restart, changes nothing.
func (r *waking) limited(ctx context.Context, e control.Event) error {
	db := r.w.Core.Store.DB
	if r.w.MainAgent != "" {
		var d struct {
			Session int64 `json:"session"`
		}
		if err := json.Unmarshal(e.Data, &d); err != nil {
			return err
		}
		var name string
		var kind control.ThreadKind
		if err := db.QueryRowContext(ctx, `SELECT s.agent,t.kind FROM sessions s JOIN threads t ON t.id=s.thread_id WHERE s.id=?`, d.Session).Scan(&name, &kind); err != nil {
			return err
		}
		// A fallback completion cannot clear the primary's evidence; its
		// own limit cannot replace that evidence either.
		if kind == control.KindSupervisor && name != r.w.MainAgent {
			return nil
		}
	}
	var (
		pos, until   int64
		known, alive int
		thread       int64
	)
	err := db.QueryRowContext(ctx, `SELECT pos, until, known, active, thread FROM supervisor_stops WHERE scope = ?`, r.w.Scope).
		Scan(&pos, &until, &known, &alive, &thread)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("supervisor: the usage limit's stop: %w", err)
	}
	stored := err == nil
	if stored && uint64(pos) > e.Pos {
		return nil
	}
	if !limitFailure(e) {
		var d struct {
			Outcome string `json:"outcome"`
		}
		json.Unmarshal(e.Data, &d) // the store checked the event against its schema
		if d.Outcome == "completion" && stored && alive == 1 {
			// It works again, as after a person's turn at its terminal.
			return r.endStop(ctx)
		}
		return nil
	}
	if stored && uint64(pos) == e.Pos {
		if alive == 0 {
			return nil
		}
		held, err := r.heldForFallback(ctx)
		if err != nil {
			return err
		}
		return r.tellStop(ctx, e.Pos, control.ThreadID(thread), time.UnixMilli(until), known == 1, held)
	}
	// From when the turn failed, which the waker may read much later, as
	// after a restart: a reset or a wait that passed since ends the stop at
	// once.
	now := r.w.clock().Now()
	at := e.Time
	if at.IsZero() || at.After(now) {
		at = now
	}
	end, ok, err := r.resets(ctx, e, at)
	if err != nil {
		return err
	}
	if !ok {
		end = at.Add(LimitWait)
	}
	err = r.w.Core.Store.Update(ctx, func(tx *store.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO supervisor_stops (scope, thread, pos, until, known, active) VALUES (?, ?, ?, ?, ?, 1)
			ON CONFLICT (scope) DO UPDATE SET thread = excluded.thread, pos = excluded.pos, until = excluded.until, known = excluded.known, active = 1`,
			r.w.Scope, int64(e.Thread), int64(e.Pos), end.UnixMilli(), map[bool]int{true: 1}[ok])
		return err
	})
	if err != nil {
		return fmt.Errorf("supervisor: storing the usage limit's stop: %w", err)
	}
	r.w.Log.Info("the supervisor's agent reached its usage limit; it is not woken until its window resets",
		"scope", r.w.Scope, "thread", int64(e.Thread), "until", end, "reported", ok)
	holdForFallback, err := r.heldForFallback(ctx)
	if err != nil {
		return err
	}
	if !end.After(now) && !holdForFallback {
		// Its one notice says so, before the stop ends: a restart in between
		// finds the stop active and its notice posted.
		if err := r.tell(ctx, e.Pos, e.Thread, LimitPassed(end.In(now.Location()), ok)); err != nil {
			return err
		}
		return r.endStop(ctx)
	}
	return r.tellStop(ctx, e.Pos, e.Thread, end, ok, holdForFallback)
}

// heldForFallback reports whether the configured fallback holds the current
// stop: then only observed availability or reopening ends it, not its end
// by the clock (#2213).
func (r *waking) heldForFallback(ctx context.Context) (bool, error) {
	if r.w.FallbackStop == nil {
		return false, nil
	}
	return r.w.FallbackStop(ctx)
}

// tellStop starts waiting for the end of the stop at until, made by the turn
// end at pos of thread, and posts its notice there, once. held tells that
// the fallback holds the stop, so that its notice promises no wake at until.
func (r *waking) tellStop(ctx context.Context, pos uint64, thread control.ThreadID, until time.Time, known, held bool) error {
	r.stop = until
	r.told.pos, r.told.thread, r.told.until, r.told.known = pos, thread, until, known
	r.stopAt = nil
	if !r.stopStep() {
		r.stopAt = r.w.clock().After(0)
	}
	return r.tell(ctx, pos, thread, stopText(until, known, held, r.w.clock().Now()))
}

// stopText is the notice of the stop that ends at until, as of now: the
// supervisor's own thread and every conversation told of it (tellHeld) get
// the same promise. held tells that the fallback holds the stop, so that it
// promises no wake at until.
func stopText(until time.Time, known, held bool, now time.Time) string {
	passed := !until.After(now)
	until = until.In(now.Location())
	switch {
	case held:
		return LimitHeld(until, known, passed)
	case passed:
		// As after a restart between storing a stop that had already ended
		// and posting its notice.
		return LimitPassed(until, known)
	default:
		return LimitStopped(until, known)
	}
}

// tellHeld posts the stop's notice once in each other thread of the scope a
// person wrote in during it, as a conversation while the stop came from the
// own thread (#2019): its message is answered there only after the stop.
// The thread whose turn met the limit has its notice already; the others'
// keys name them, since a chat front end keeps one key per channel, which
// several of the scope's threads share. A restart tells none again. Their
// notice has the text of the own thread's, so a stop the fallback holds
// promises no wake at its end there either (#2213).
func (r *waking) tellHeld(ctx context.Context) error {
	if r.w.target != 0 || r.told.pos == 0 || r.w.Tell == nil {
		return nil
	}
	now := r.w.clock().Now()
	held, err := r.heldForFallback(ctx)
	if err != nil {
		return err
	}
	if !held && !r.told.until.After(now) {
		return nil // its end is due: the wake gives the messages
	}
	rows, err := r.w.Core.Store.DB.QueryContext(ctx, `SELECT DISTINCT thread FROM supervisor_held
		WHERE scope = ? AND wake IS NULL AND stopped IS NULL ORDER BY thread`, r.w.Scope)
	if err != nil {
		return fmt.Errorf("supervisor: the threads of the messages held for the usage limit: %w", err)
	}
	var threads []control.ThreadID
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("supervisor: the threads of the messages held for the usage limit: %w", err)
		}
		threads = append(threads, control.ThreadID(id))
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return fmt.Errorf("supervisor: the threads of the messages held for the usage limit: %w", err)
	}
	text := stopText(r.told.until, r.told.known, held, now)
	for _, id := range threads {
		if id == r.told.thread {
			continue
		}
		key := LimitKeyPrefix + strconv.FormatUint(r.told.pos, 10) + "-" + strconv.FormatInt(int64(id), 10)
		if err := r.w.Tell(ctx, id, key, text); err != nil {
			return err
		}
	}
	return nil
}

// tell posts text, the notice of the stop made by the turn end at pos, in
// thread, once.
func (r *waking) tell(ctx context.Context, pos uint64, thread control.ThreadID, text string) error {
	if r.w.Tell == nil {
		r.w.Log.Warn(text, "scope", r.w.Scope, "thread", int64(thread))
		return nil
	}
	return r.w.Tell(ctx, thread, LimitKeyPrefix+strconv.FormatUint(pos, 10), text)
}

// resets returns when the used-up usage window of the agent of e's session
// resets, the latest if several are, as the agent last reported it; ok is
// false when it reported none that is used up and resets after now.
func (r *waking) resets(ctx context.Context, e control.Event, now time.Time) (time.Time, bool, error) {
	var d struct {
		Session int64 `json:"session"`
	}
	json.Unmarshal(e.Data, &d) // the store checked the event against its schema
	var agent string
	err := r.w.Core.Store.DB.QueryRowContext(ctx, `SELECT agent FROM sessions WHERE id = ?`, d.Session).Scan(&agent)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, fmt.Errorf("supervisor: the agent of the supervisor's session: %w", err)
	}
	limits, err := r.api.Limits(ctx)
	if err != nil {
		return time.Time{}, false, err
	}
	var end time.Time
	for _, l := range limits {
		if l.Agent != agent {
			continue
		}
		for _, w := range l.Windows {
			if w.Used >= 100 && w.Resets != nil && w.Resets.After(now) && w.Resets.After(end) {
				end = *w.Resets
			}
		}
	}
	return end, !end.IsZero(), nil
}

// endStop ends the stop: the supervisor may be woken again, with what waited.
func (r *waking) endStop(ctx context.Context) error {
	if r.w.target != 0 {
		// Only the scope's own reader owns the stop and its notice. A home
		// must observe that owner's transition, never clear a newer stop.
		return r.attempt(ctx)
	}
	err := r.w.Core.Store.Update(ctx, func(tx *store.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE supervisor_stops SET active = 0 WHERE scope = ?`, r.w.Scope)
		return err
	})
	if err != nil {
		return fmt.Errorf("supervisor: ending the usage limit's stop: %w", err)
	}
	r.stop, r.stopAt = time.Time{}, nil
	r.told.pos = 0
	r.w.Log.Info("the supervisor's usage limit no longer stops its wakes", "scope", r.w.Scope)
	// Read only now: a message the core kept before the stop ended is
	// counted, and one after it was given to the thread.
	if err := r.countHeld(ctx); err != nil {
		return err
	}
	if r.quiet != nil || r.later != nil || r.retry != nil {
		return nil // the wake comes when they end
	}
	return r.attempt(ctx)
}

// loadStop reads the stop that a stored turn end made, if it still holds:
// a restart neither wakes the supervisor before its end nor posts its
// notice again.
func (r *waking) loadStop(ctx context.Context) error {
	var (
		pos, until, thread int64
		known              int
	)
	err := r.w.Core.Store.DB.QueryRowContext(ctx, `SELECT pos, until, known, thread FROM supervisor_stops WHERE scope = ? AND active = 1`, r.w.Scope).
		Scan(&pos, &until, &known, &thread)
	if errors.Is(err, sql.ErrNoRows) {
		r.stop, r.stopAt = time.Time{}, nil
		if r.w.target != 0 {
			pending, err := r.w.Core.SupervisorLimitStopped(ctx, r.w.Scope, r.w.target)
			if err != nil {
				return err
			}
			if pending {
				// The scope reader has not stored its stop yet (or stored
				// it after our first read). Retain a timer as well as the
				// barrier, so a refused wake cannot wait forever.
				r.stop = r.w.clock().Now().Add(time.Second)
				r.stopAt = r.w.clock().After(time.Second)
			}
		}
		return r.countHeld(ctx)
	}
	if err != nil {
		return fmt.Errorf("supervisor: the usage limit's stop: %w", err)
	}
	if r.w.target == 0 {
		held, err := r.heldForFallback(ctx)
		if err != nil {
			return err
		}
		if err := r.tellStop(ctx, uint64(pos), control.ThreadID(thread), time.UnixMilli(until), known == 1, held); err != nil {
			return err
		}
		// As the steps towards its end do (run): what a person wrote before
		// a restart is told of too.
		if err := r.tellHeld(ctx); err != nil {
			return err
		}
	} else {
		r.stop = time.UnixMilli(until)
		// Refresh even before the deadline: the owner may have observed a
		// successful turn, or a later failure with a different reset.
		r.stopAt = r.w.clock().After(max(time.Second, min(r.stop.Sub(r.w.clock().Now()), holdStep)))
	}
	return r.countHeld(ctx)
}

// ownsHeld is the condition, with its arguments, on the held messages this
// reader gives: a conversation's reader those written in the conversation
// after its agent started (the row's home, set when it was held), while it
// is open, so that the answer comes back where it was asked (#2019); the own
// thread's reader all others, as those of the own thread, of a conversation
// closed since, or written in one that had no agent yet, as the call that
// started it during the stop (#2034): the first wake names it, and its next
// message starts its agent. While the own reader makes a wake for the
// fallback agent during the stop (fallback), it gives all of them: the
// conversations' own agents are stopped, and a message is carried once.
func (r *waking) ownsHeld() (string, []any) {
	const open = `state NOT IN ('closed', 'removed', 'failed')`
	if r.w.target != 0 {
		return `thread = ? AND home = 1 AND EXISTS (SELECT 1 FROM threads WHERE id = ? AND ` + open + `)`,
			[]any{int64(r.w.target), int64(r.w.target)}
	}
	if r.fallback {
		return `? = ?`, []any{r.w.Scope, r.w.Scope}
	}
	return `NOT (home = 1 AND thread IN (SELECT id FROM threads WHERE scope = ? AND kind = 'conversation' AND ` + open + `))`,
		[]any{r.w.Scope}
}

// carriedHeld is the condition, with its arguments, on the held messages
// that a wake of this reader carries: its keys end with the conversation's
// number, the own reader's have none (WakeKey, prepare).
func (r *waking) carriedHeld() (string, []any) {
	if r.w.target != 0 {
		return `instr(wake, '~') > 0 AND substr(wake, instr(wake, '~') + 1) = ?`, []any{strconv.FormatInt(int64(r.w.target), 10)}
	}
	return `instr(wake, '~') = 0`, nil
}

// errHeldTaken is returned in the transaction that stores a wake when one of
// its held messages was given to another reader's wake since it was made.
var errHeldTaken = errors.New("a held message of the wake was taken by another wake")

// countHeld reads how many messages written during a stop no stored wake
// carries yet, of those this reader gives.
func (r *waking) countHeld(ctx context.Context) error {
	owns, args := r.ownsHeld()
	err := r.w.Core.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM supervisor_held WHERE scope = ? AND wake IS NULL AND stopped IS NULL AND `+owns,
		append([]any{r.w.Scope}, args...)...).Scan(&r.people)
	if err != nil {
		return fmt.Errorf("supervisor: the messages held for the usage limit: %w", err)
	}
	return nil
}

// heldMessages returns the messages written during a stop that no stored
// wake carries yet, of those this reader gives, in order.
func (r *waking) heldMessages(ctx context.Context) ([]HeldMessage, error) {
	owns, args := r.ownsHeld()
	rows, err := r.w.Core.Store.DB.QueryContext(ctx, `SELECT id, thread, principal, text, at, outside FROM supervisor_held
		WHERE scope = ? AND wake IS NULL AND stopped IS NULL AND `+owns+` ORDER BY id`, append([]any{r.w.Scope}, args...)...)
	if err != nil {
		return nil, fmt.Errorf("supervisor: the messages held for the usage limit: %w", err)
	}
	defer rows.Close()
	var out []HeldMessage
	for rows.Next() {
		var (
			m       HeldMessage
			thread  int64
			at      int64
			outside string
		)
		if err := rows.Scan(&m.ID, &thread, &m.Principal, &m.Text, &at, &outside); err != nil {
			return nil, fmt.Errorf("supervisor: the messages held for the usage limit: %w", err)
		}
		if err := json.Unmarshal([]byte(outside), &m.Outside); err != nil {
			return nil, fmt.Errorf("supervisor: the outside sources of a message held for the usage limit: %w", err)
		}
		m.Thread, m.At = control.ThreadID(thread), time.UnixMilli(at)
		out = append(out, m)
	}
	return out, rows.Err()
}

// carriedOutside reads the outside sources of the held messages and the
// marks of the reminders the stored wake key carries, for a wake stored by
// an earlier run: it is sent marked as it was made.
func (r *waking) carriedOutside(ctx context.Context, key string) ([]control.OutsideText, error) {
	rows, err := r.w.Core.Store.DB.QueryContext(ctx, `SELECT outside FROM supervisor_held WHERE scope = ? AND wake = ? ORDER BY id`, r.w.Scope, key)
	if err != nil {
		return nil, fmt.Errorf("supervisor: the messages held for the usage limit: %w", err)
	}
	defer rows.Close()
	var held []HeldMessage
	for rows.Next() {
		var (
			m       HeldMessage
			outside string
		)
		if err := rows.Scan(&outside); err != nil {
			return nil, fmt.Errorf("supervisor: the messages held for the usage limit: %w", err)
		}
		if err := json.Unmarshal([]byte(outside), &m.Outside); err != nil {
			return nil, fmt.Errorf("supervisor: the outside sources of a message held for the usage limit: %w", err)
		}
		held = append(held, m)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("supervisor: the messages held for the usage limit: %w", err)
	}
	reminders, err := r.carriedReminderOutside(ctx, key)
	if err != nil {
		return nil, err
	}
	out := heldOutside(held)
	for _, source := range reminders {
		if !slices.Contains(out, source) {
			out = append(out, source)
		}
	}
	return out, nil
}

// carriesHeld marks the held messages a wake about to be stored carries.
// One that another reader's wake took since, as when its conversation closed
// or opened in between, has the wake made again (errHeldTaken).
func (r *waking) carriesHeld(ctx context.Context, key string, held []HeldMessage) func(*store.Tx) error {
	return func(tx *store.Tx) error {
		for _, m := range held {
			res, err := tx.ExecContext(ctx, `UPDATE supervisor_held SET wake = ? WHERE id = ? AND wake IS NULL AND stopped IS NULL`, key, m.ID)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n != 1 {
				return errors.Join(err, errHeldTaken)
			}
		}
		return nil
	}
}

// clearsHeld forgets the held messages this reader's stored wake carried,
// once it was accepted; dropsHeld gives them back to its next wake, when it
// was not. Another reader's wake keeps its own.
func (r *waking) clearsHeld(ctx context.Context) func(*store.Tx) error {
	return func(tx *store.Tx) error {
		carried, args := r.carriedHeld()
		_, err := tx.ExecContext(ctx, `DELETE FROM supervisor_held WHERE scope = ? AND wake IS NOT NULL AND `+carried, append([]any{r.w.Scope}, args...)...)
		return err
	}
}

func (r *waking) dropsHeld(ctx context.Context) func(*store.Tx) error {
	return func(tx *store.Tx) error {
		carried, args := r.carriedHeld()
		_, err := tx.ExecContext(ctx, `UPDATE supervisor_held SET wake = NULL WHERE scope = ? AND wake IS NOT NULL AND `+carried, append([]any{r.w.Scope}, args...)...)
		return err
	}
}

// renamesHeld moves only the carried rows along with a retargeted stored wake.
func (r *waking) renamesHeld(ctx context.Context, from, to string) func(*store.Tx) error {
	return func(tx *store.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE supervisor_held SET wake = ? WHERE scope = ? AND wake = ?`, to, r.w.Scope, from)
		return err
	}
}

// stopsHeld posts a durable disposition before advancing the refused wake.
// A restart before the advance repeats Tell with the same keys; it never
// treats the retained payload as delivered or offers it to another wake.
func (r *waking) stopsHeld(ctx context.Context, key string) error {
	rows, err := r.w.Core.Store.DB.QueryContext(ctx, `SELECT id, thread, principal, at FROM supervisor_held
		WHERE scope = ? AND wake = ? ORDER BY thread, id`, r.w.Scope, key)
	if err != nil {
		return err
	}
	var held []HeldMessage
	for rows.Next() {
		var m HeldMessage
		var at int64
		if err := rows.Scan(&m.ID, &m.Thread, &m.Principal, &at); err != nil {
			rows.Close()
			return err
		}
		m.At = time.UnixMilli(at)
		held = append(held, m)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for i := 0; i < len(held); {
		j := i + 1
		for j < len(held) && held[j].Thread == held[i].Thread {
			j++
		}
		if r.w.Tell == nil {
			return errors.New("supervisor: cannot report plugin-stopped held messages")
		}
		notice := "hataori-held-stopped-" + strconv.FormatInt(int64(held[i].Thread), 10) + "-" + strconv.FormatInt(held[i].ID, 10) + "-" + strconv.FormatInt(held[j-1].ID, 10)
		if err := r.w.Tell(ctx, held[i].Thread, notice, heldStopped(held[i:j], r.w.clock().Now().Location())); err != nil {
			return err
		}
		i = j
	}
	if err := r.hook("held told"); err != nil {
		return err
	}
	return r.deliveredHeld(ctx, func(tx *store.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE supervisor_held SET stopped = ?, wake = NULL WHERE scope = ? AND wake = ?`, key, r.w.Scope, key)
		return err
	})
}
