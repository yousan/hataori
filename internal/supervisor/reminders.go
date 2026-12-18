package supervisor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/store"
)

// The bounds of a reminder (design, section 7.1, "A wake at a time it
// sets").
const (
	RemindMin     = 5 * time.Minute
	RemindMax     = 7 * 24 * time.Hour
	RemindNoteMax = 1024 // bytes
)

// The states of a reminder, in supervisor_reminders.
const (
	reminderOpen      = "open"      // not given yet; with a wake, being given by it
	reminderGiven     = "given"     // in a wake the supervisor's thread took
	reminderCancelled = "cancelled" // by its number
)

// Reminder is one reminder of a scope.
type Reminder struct {
	Number int64
	Due    time.Time
	Note   string

	// Listing policy only; the original note remains available for due delivery.
	listOrigin ReminderOriginProvenance
	// The marks stored with it from the turn that set it, as far as they
	// read: the wake that gives it carries them. Any origin not known to be
	// clean keeps it out of a wake with anything else (markedReminders).
	outside []control.OutsideText
}

// marked reports whether r was set by a turn not known to be clean.
func (r Reminder) marked() bool { return r.listOrigin != ReminderOriginClean }

// Reminders are one scope's reminders, kept in the store: each wakes the
// supervisor's thread that set it once, at the time it was set for, or the
// scope's own thread when that one is closed, failed or gone (#878). One set
// before reminders kept their thread is the own thread's, and so is one set
// by the own thread: a new own thread gets the open ones, so only a
// conversation's thread is kept. A scope with
// reminders names a supervisor, so it has an own thread.
type Reminders struct {
	Core  *core.Core
	Scope string
	Max   int   // the most open ones
	Clock Clock // nil for the real clock
	Log   *slog.Logger

	mu   sync.Mutex
	subs map[chan struct{}]struct{} // each reader's, told that one was set or cancelled
}

// NewReminders returns scope's reminders, at most max open ones.
func NewReminders(c *core.Core, scope string, max int, log *slog.Logger) *Reminders {
	return &Reminders{Core: c, Scope: scope, Max: max, Log: log}
}

func (m *Reminders) now() time.Time {
	if m.Clock == nil {
		return RealClock.Now()
	}
	return m.Clock.Now()
}

// subscribe returns what is told, if nothing waits in it yet, that a
// reminder was set or cancelled, and what ends that.
func (m *Reminders) subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.subs == nil {
		m.subs = map[chan struct{}]struct{}{}
	}
	m.subs[ch] = struct{}{}
	return ch, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.subs, ch)
	}
}

func (m *Reminders) notify() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for ch := range m.subs {
		select {
		case ch <- struct{}{}:
		default: // the reader is to look already
		}
	}
}

// Remind sets a reminder, or cancels an open one, as control.API.Remind
// says, for no thread: as one set before reminders kept their thread, the
// own thread's. A session's calls come through API, with its thread. One
// that a stored wake carries has come due and is being given: it cannot be
// cancelled, and counts as open until it was, since a wake that is dropped
// gives it back.
func (m *Reminders) Remind(ctx context.Context, r control.RemindRequest) (control.RemindAnswer, error) {
	return m.remindFrom(ctx, r)
}

func (m *Reminders) remindFrom(ctx context.Context, r control.RemindRequest, origin ...reminderOrigin) (control.RemindAnswer, error) {
	a, err := m.remind(ctx, r, origin...)
	if err != nil {
		m.Log.Warn("control call refused", "op", "Remind", "scope", m.Scope, "reason", err.Error())
		return control.RemindAnswer{}, err
	}
	m.notify()
	return a, nil
}

func (m *Reminders) remind(ctx context.Context, r control.RemindRequest, origin ...reminderOrigin) (control.RemindAnswer, error) {
	var from reminderOrigin
	if len(origin) != 0 {
		from = origin[0]
	}
	given := 0
	for _, is := range []bool{r.At != nil, r.Delay != 0, r.Cancel != 0} {
		if is {
			given++
		}
	}
	if given != 1 {
		return control.RemindAnswer{}, errors.New("remind: give a time or a delay to set a reminder, or the number of one to cancel, and only one of them")
	}
	if r.Cancel != 0 {
		return m.cancel(ctx, r.Cancel, from)
	}
	if strings.TrimSpace(r.Note) == "" {
		return control.RemindAnswer{}, errors.New("remind: a reminder needs a note")
	}
	if n := len(r.Note); n > RemindNoteMax {
		return control.RemindAnswer{}, fmt.Errorf("remind: the note is %d bytes; at most %d", n, RemindNoteMax)
	}
	if !utf8.ValidString(r.Note) {
		return control.RemindAnswer{}, errors.New("remind: the note is not UTF-8")
	}
	now := m.now()
	// Seconds first: a delay too large for a duration is past the bound.
	if r.At == nil && (r.Delay < int64(RemindMin/time.Second) || r.Delay > int64(RemindMax/time.Second)) {
		return control.RemindAnswer{}, fmt.Errorf("remind: %d seconds ahead: from 5 minutes to 7 days only", r.Delay)
	}
	due := now.Add(time.Duration(r.Delay) * time.Second)
	if r.At != nil {
		due = *r.At
		if due.Before(now.Add(RemindMin)) || due.After(now.Add(RemindMax)) {
			return control.RemindAnswer{}, fmt.Errorf("remind: %s is not from 5 minutes to 7 days ahead; it is %s now", dueTime(due), dueTime(now))
		}
	}
	// Kept to the millisecond, rounded up: it is never due early.
	ms := due.UnixMilli()
	if time.UnixMilli(ms).Before(due) {
		ms++
	}
	var id int64
	err := m.Core.Store.Update(ctx, func(tx *store.Tx) error {
		owner := reminderQuotaOwn
		var thread any // NULL: the own thread's, whichever thread that is then
		if from.thread != 0 {
			kind, err := reminderThreadKind(ctx, tx, m.Scope, from.thread)
			if err != nil {
				return err
			}
			if kind == control.KindConversation {
				owner, thread = reminderQuotaConversation, int64(from.thread)
			}
		}
		// Counted in the transaction that adds it: no other caller of the
		// scope counts or adds in between.
		occupancy := reminderQuotaOccupancy{OwnThread: reminderQuotaOwnThreadPresent, CountsKnown: true}
		if err := tx.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(EXISTS (SELECT 1 FROM threads t WHERE t.id = r.thread AND t.kind = ?)), 0)
			FROM supervisor_reminders r WHERE r.scope = ? AND r.state = ?`,
			string(control.KindConversation), m.Scope, reminderOpen).Scan(&occupancy.Open, &occupancy.Conversations); err != nil {
			return err
		}
		if err := checkReminderQuota(m.Max, owner, occupancy); err != nil {
			switch {
			case m.Max <= 0:
				return errors.New("remind: this channel's reminders_max is 0: no reminder is set")
			case occupancy.Open >= m.Max:
				return fmt.Errorf("remind: %d reminders are open already, and reminders_max is %d: cancel one first", occupancy.Open, m.Max)
			case owner == reminderQuotaConversation:
				return fmt.Errorf("remind: the conversations of this channel hold %d open reminders, and together at most half of reminders_max %d: cancel one first", occupancy.Conversations, m.Max)
			}
			return fmt.Errorf("remind: %w", err)
		}
		var marks []control.OutsideText
		if from.thread != 0 {
			var err error
			if marks, err = store.BoundMarks(ctx, tx, from.thread, from.key); err != nil {
				return err
			}
			if len(marks) != 0 {
				if err := store.OutsideQuota(ctx, tx, m.Scope, now, from.limit); err != nil {
					return err
				}
			}
		}
		outside, _ := json.Marshal(marks)
		res, err := tx.ExecContext(ctx, `INSERT INTO supervisor_reminders (scope, due, note, made, state, outside, thread) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			m.Scope, ms, r.Note, now.UnixMilli(), reminderOpen, string(outside), thread)
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		// What is over is kept for the budget, which counts the last hour.
		_, err = tx.ExecContext(ctx, `DELETE FROM supervisor_reminders WHERE scope = ? AND state != ? AND made < ?`,
			m.Scope, reminderOpen, now.Add(-RemindMax-24*time.Hour).UnixMilli())
		return err
	})
	if err != nil {
		return control.RemindAnswer{}, err
	}
	m.Log.Info("supervisor reminder set", "scope", m.Scope, "reminder", id, "thread", int64(from.thread), "at", time.UnixMilli(ms).Format(time.RFC3339))
	return control.RemindAnswer{Number: id, At: time.UnixMilli(ms)}, nil
}

// reminderThreadKind returns the kind of the supervisor's thread id of
// scope, which sets or cancels a reminder; any other thread is refused.
func reminderThreadKind(ctx context.Context, tx *store.Tx, scope string, id control.ThreadID) (control.ThreadKind, error) {
	var kind control.ThreadKind
	err := tx.QueryRowContext(ctx, `SELECT kind FROM threads WHERE id = ? AND scope = ?`, int64(id), scope).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) || err == nil && kind != control.KindSupervisor && kind != control.KindConversation {
		return "", fmt.Errorf("remind: thread %d is no supervisor's thread of this channel", id)
	}
	return kind, err
}

// cancel cancels reminder id. A session cancels one that its thread set
// only, and the own thread also one set before reminders kept their
// thread and one of a closed, failed or gone conversation, which wakes it;
// any other is refused as one that is not there, so that nothing of
// another thread's reminder shows. With no thread (Remind), any of the
// scope's.
func (m *Reminders) cancel(ctx context.Context, id int64, from reminderOrigin) (control.RemindAnswer, error) {
	var due int64
	err := m.Core.Store.Update(ctx, func(tx *store.Tx) error {
		var (
			owner     sql.NullInt64
			state     string
			wake      sql.NullString
			ownReader bool // the own thread's reader gives it (ownsReminder)
		)
		err := tx.QueryRowContext(ctx, `SELECT due, thread, state, wake, `+ownsReminder+` FROM supervisor_reminders r WHERE scope = ? AND id = ?`,
			0, m.Scope, id).Scan(&due, &owner, &state, &wake, &ownReader)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		found := err == nil
		if from.thread == 0 {
			// The scope's own call, as before reminders kept their thread.
			if !found || state != reminderOpen {
				return fmt.Errorf("remind: no open reminder %d in this channel", id)
			}
			if wake.Valid {
				return fmt.Errorf("remind: reminder %d has come due and is being given: it cannot be cancelled any more", id)
			}
		} else {
			kind, err := reminderThreadKind(ctx, tx, m.Scope, from.thread)
			if err != nil {
				return err
			}
			var ownThread int64
			if err := tx.QueryRowContext(ctx, `SELECT coalesce((SELECT id FROM threads WHERE scope = ? AND kind = ?
				ORDER BY state IN (?, ?), id DESC LIMIT 1), 0)`, m.Scope, string(control.KindSupervisor), string(control.Closed), string(control.Removed)).Scan(&ownThread); err != nil {
				return err
			}
			caller := reminderCancelCaller{Scope: m.Scope, Thread: from.thread, Kind: kind, CurrentOwnThread: control.ThreadID(ownThread)}
			var current *reminderCancelSnapshot
			if found {
				current = &reminderCancelSnapshot{Reminder: Reminder{Number: id}, Scope: m.Scope, OwnerThread: control.ThreadID(owner.Int64),
					LegacyScopeOwned: !owner.Valid, OwnerHandedOver: owner.Valid && ownReader, State: state, PendingWake: wake.Valid}
			}
			if _, err := assessReminderCancellation(caller, id, current); err != nil {
				mine := found && state == reminderOpen && (owner.Valid && owner.Int64 == int64(from.thread) ||
					(!owner.Valid || ownReader) && kind == control.KindSupervisor && ownThread == int64(from.thread))
				if mine && wake.Valid {
					return fmt.Errorf("remind: reminder %d has come due and is being given: it cannot be cancelled any more", id)
				}
				// Missing, given, cancelled or another thread's: all alike.
				return fmt.Errorf("remind: no open reminder %d of this thread", id)
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE supervisor_reminders SET state = ? WHERE id = ?`, reminderCancelled, id)
		return err
	})
	if err != nil {
		return control.RemindAnswer{}, err
	}
	m.Log.Info("supervisor reminder cancelled", "scope", m.Scope, "reminder", id, "thread", int64(from.thread))
	return control.RemindAnswer{Number: id, At: time.UnixMilli(due)}, nil
}

// ownsReminder is the condition, on a row r of supervisor_reminders, that
// the reader of the conversation ? gives it, or, with 0, the own thread's
// reader: its thread's while that conversation is not closed, failed or
// gone, and the own thread's otherwise. So each open reminder is one
// reader's at any time.
const ownsReminder = `(CASE WHEN EXISTS (SELECT 1 FROM threads t WHERE t.id = r.thread AND t.scope = r.scope AND t.kind = 'conversation'
		AND t.state NOT IN ('closed', 'failed', 'removed')) THEN r.thread ELSE 0 END) = ?`

// open returns the scope's open reminders that no stored wake carries, by
// when they are due: those that the reader of target gives (ownsReminder),
// and the others.
func (m *Reminders) open(ctx context.Context, target control.ThreadID) (mine, others []Reminder, err error) {
	rows, err := m.Core.Store.DB.QueryContext(ctx, `SELECT id, due, note, outside, `+ownsReminder+` FROM supervisor_reminders r
		WHERE scope = ? AND state = ? AND wake IS NULL ORDER BY due, id`, int64(target), m.Scope, reminderOpen)
	if err != nil {
		return nil, nil, fmt.Errorf("supervisor: reminders: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var r Reminder
		var ms int64
		var its bool
		var outside sql.NullString
		if err := rows.Scan(&r.Number, &ms, &r.Note, &outside, &its); err != nil {
			return nil, nil, fmt.Errorf("supervisor: reminders: %w", err)
		}
		r.Due = time.UnixMilli(ms)
		r.listOrigin = storedReminderOrigin(outside.String)
		r.outside = storedReminderMarks(outside.String)
		if its {
			mine = append(mine, r)
		} else {
			others = append(others, r)
		}
	}
	return mine, others, rows.Err()
}

// remindersSet counts the reminders set from from until to: each is one send of the
// budget, whatever became of it.
func remindersSet(ctx context.Context, c *core.Core, scope string, from, to time.Time) (int, error) {
	var n int
	err := c.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM supervisor_reminders WHERE scope = ? AND made >= ? AND made < ?`,
		scope, from.UnixMilli(), to.UnixMilli()).Scan(&n)
	return n, err
}

// API is api, the supervisor's caller, with the scope's reminders.
func (m *Reminders) API(api control.API) control.API {
	return &reminding{API: api, m: m}
}

type reminderOrigin struct {
	thread control.ThreadID
	key    *string
	limit  int
}

type reminding struct {
	control.API
	m      *Reminders
	origin reminderOrigin
}

func (a *reminding) Remind(ctx context.Context, r control.RemindRequest) (control.RemindAnswer, error) {
	return a.m.remindFrom(ctx, r, a.origin)
}

// remind reads which reminders are due, and sets the timer for the next
// one. A timer does not count the time the host slept, so it waits a step
// at a time, by the wall clock.
func (r *waking) remind(ctx context.Context) error {
	r.due, r.remindAt = false, nil
	if r.w.Reminders == nil {
		return nil
	}
	open, _, err := r.w.Reminders.open(ctx, r.w.target)
	if err != nil {
		return err
	}
	now := r.w.clock().Now()
	for _, o := range open {
		if o.Due.After(now) {
			r.remindAt = r.w.clock().After(min(o.Due.Sub(now), holdStep))
			break // the first by time
		}
		r.due = true
	}
	return nil
}

// reminded gives what is due, once remind said so: at once, unless a wake
// is being made, sent or held, which then takes it, or the stored events
// are still read.
func (r *waking) reminded(ctx context.Context) error {
	if err := r.remind(ctx); err != nil {
		return err
	}
	if !r.due || !r.caught || r.quiet != nil || r.sending != nil || r.later != nil || r.held {
		return nil
	}
	return r.attempt(ctx)
}

// markedReminders splits due into the reminders set by a clean turn and
// those set by a marked one, each in order. Text that a marked turn brings
// is given in a wake of its own (design §7.1, "Text by others", rule 4).
func markedReminders(due []Reminder) (clean, marked []Reminder) {
	for _, d := range due {
		if d.marked() {
			marked = append(marked, d)
		} else {
			clean = append(clean, d)
		}
	}
	return clean, marked
}

// remindersOutside returns the marks stored with the reminders, each once,
// in order: the wake that gives them is marked with them.
func remindersOutside(due []Reminder) []control.OutsideText {
	var out []control.OutsideText
	for _, d := range due {
		for _, source := range d.outside {
			if !slices.Contains(out, source) {
				out = append(out, source)
			}
		}
	}
	return out
}

// carriedReminderOutside reads the marks of the reminders the stored wake
// key carries, for a wake stored by an earlier run.
func (r *waking) carriedReminderOutside(ctx context.Context, key string) ([]control.OutsideText, error) {
	rows, err := r.w.Core.Store.DB.QueryContext(ctx, `SELECT outside FROM supervisor_reminders WHERE scope = ? AND wake = ? ORDER BY due, id`, r.w.Scope, key)
	if err != nil {
		return nil, fmt.Errorf("supervisor: the reminders of the wake being sent: %w", err)
	}
	defer rows.Close()
	var due []Reminder
	for rows.Next() {
		var d Reminder
		var outside sql.NullString
		if err := rows.Scan(&outside); err != nil {
			return nil, fmt.Errorf("supervisor: the reminders of the wake being sent: %w", err)
		}
		d.outside = storedReminderMarks(outside.String)
		due = append(due, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("supervisor: the reminders of the wake being sent: %w", err)
	}
	return remindersOutside(due), nil
}

// errReminder is returned in the transaction that stores a wake when one
// of its reminders was cancelled since it was made.
var errReminder = errors.New("a reminder of the wake was cancelled")

// carriesReminders returns what records, in the transaction that stores a
// wake to be sent under key, that it carries reminders: from then on they
// are not open, until the wake is dropped. One that another reader's wake
// carries now, as its conversation was closed or reopened since this wake
// was made, is refused as a cancelled one is.
func (r *waking) carriesReminders(ctx context.Context, key string, due []Reminder) func(*store.Tx) error {
	return func(tx *store.Tx) error {
		if err := r.dropsReminders(ctx)(tx); err != nil {
			return err
		}
		for _, d := range due {
			res, err := tx.ExecContext(ctx, `UPDATE supervisor_reminders SET wake = ? WHERE scope = ? AND id = ? AND state = ? AND wake IS NULL`,
				key, r.w.Scope, d.Number, reminderOpen)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n != 1 {
				return errors.Join(err, errReminder)
			}
		}
		return nil
	}
}

// dropsReminders returns what takes the reminders back from this reader's
// stored wake, as it is made again; another reader's stay with it.
func (r *waking) dropsReminders(ctx context.Context) func(*store.Tx) error {
	return func(tx *store.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE supervisor_reminders SET wake = NULL WHERE scope = ? AND state = ? AND wake IS NOT NULL AND
			CASE WHEN ? = 0 THEN instr(wake, '~') = 0 ELSE instr(wake, '~') > 0 AND substr(wake, instr(wake, '~') + 1) = CAST(? AS TEXT) END`,
			r.w.Scope, reminderOpen, int64(r.w.target), int64(r.w.target))
		return err
	}
}

// renamesReminders returns what gives the stored wake's reminders its new
// key.
func (r *waking) renamesReminders(ctx context.Context, from, to string) func(*store.Tx) error {
	return func(tx *store.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE supervisor_reminders SET wake = ? WHERE scope = ? AND wake = ?`, to, r.w.Scope, from)
		return err
	}
}

// clearsReminders returns what records the reminders that the wake under
// key carries as given, in the transaction that stores it as given.
func (r *waking) clearsReminders(ctx context.Context, key string) func(*store.Tx) error {
	return func(tx *store.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE supervisor_reminders SET state = ? WHERE scope = ? AND wake = ? AND state = ?`,
			reminderGiven, r.w.Scope, key, reminderOpen)
		return err
	}
}

// ReminderKey is the key of a wake that gives reminders alone, sent to the
// supervisor's thread sv: no turn end waited for it, so a reader of the log
// does not take it for a wake that covers one. A reminder is never given
// under two keys of one thread.
func ReminderKey(sv control.ThreadID, to uint64, numbers ...int64) string {
	key := WakeKey(sv, to) + "-"
	for i, n := range numbers {
		if i > 0 {
			key += "."
		}
		key += "r" + strconv.FormatInt(n, 10)
	}
	return key
}

// WakeReminders returns the reminders that a wake's key says are all it
// gave; nil for any other wake.
func WakeReminders(key string) []int64 {
	key, _, _ = strings.Cut(key, "~")
	rest, _ := strings.CutPrefix(key, WakeKeyPrefix)
	parts := strings.SplitN(rest, "-", 3)
	if len(parts) < 3 {
		return nil
	}
	var out []int64
	for _, p := range strings.Split(parts[2], ".") {
		num, ok := strings.CutPrefix(p, "r")
		n, err := strconv.ParseInt(num, 10, 64)
		if !ok || err != nil || n <= 0 {
			return nil
		}
		out = append(out, n)
	}
	return out
}

// dueTime is a time as a person and the supervisor read it.
func dueTime(t time.Time) string { return t.Format("2006-01-02 15:04 MST") }

// late says how late a reminder is.
func late(d time.Duration) string {
	if d < time.Minute {
		return "on time"
	}
	return span(d) + " late"
}

// span is a length of time in words, to the minute.
func span(d time.Duration) string {
	if d < time.Minute {
		return "less than a minute"
	}
	count := func(n int64, unit string) string {
		if n == 1 {
			return "1 " + unit
		}
		return fmt.Sprintf("%d %ss", n, unit)
	}
	days, hours, minutes := int64(d/(24*time.Hour)), int64(d/time.Hour)%24, int64(d/time.Minute)%60
	var parts []string
	if days > 0 {
		parts = append(parts, count(days, "day"))
	}
	if hours > 0 {
		parts = append(parts, count(hours, "hour"))
	}
	if minutes > 0 {
		parts = append(parts, count(minutes, "minute"))
	}
	return strings.Join(parts, " ")
}

// DueReminders is the part of a wake that gives the reminders due, at now:
// each with its number, its time, how late it is and its note, quoted line
// by line.
func DueReminders(due []Reminder, now time.Time) string {
	var b strings.Builder
	for _, d := range due {
		fmt.Fprintf(&b, "\nReminder %d, due %s, %s:\n", d.Number, dueTime(d.Due), late(now.Sub(d.Due)))
		for _, line := range strings.Split(strings.TrimRight(noteLines.Replace(d.Note), "\n"), "\n") {
			b.WriteString(strings.TrimRight("> "+line, " ") + "\n")
		}
	}
	return b.String()
}

// noteLines makes every line break of a note one that its quoting splits
// at.
var noteLines = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\v", "\n", "\f", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n")

// storedReminderOrigin reads the originating turn's retained marks, never the
// reader's current conversation. Both null (the writer's nil slice) and []
// (the migration default) record a known-clean origin. Any other shape or
// malformed value fails closed; a nonempty array always withholds the note.
func storedReminderOrigin(raw string) ReminderOriginProvenance {
	var marks []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &marks); err != nil {
		return ReminderOriginUnknown
	}
	if len(marks) != 0 {
		return ReminderOriginMarked
	}
	return ReminderOriginClean
}

// storedReminderMarks reads the originating turn's retained marks for its
// due delivery. A value that does not read carries no mark; its reminder is
// still not known to be clean (storedReminderOrigin), so it is still given in
// a wake of its own.
func storedReminderMarks(raw string) []control.OutsideText {
	if storedReminderOrigin(raw) == ReminderOriginClean {
		return nil
	}
	var marks []control.OutsideText
	if err := json.Unmarshal([]byte(raw), &marks); err != nil {
		return nil
	}
	return slices.DeleteFunc(marks, func(m control.OutsideText) bool { return m == control.OutsideText{} })
}

// projectOpenReminders is the list boundary. Its structured results retain no
// source notes for marked/unknown origins or reminders owned by other threads.
// The source Reminders stay intact for the separate due-delivery path.
func projectOpenReminders(open, others []Reminder) (mine, rest []ReminderListEntry) {
	for _, r := range open {
		mine = append(mine, ProjectReminderList(r, r.listOrigin))
	}
	for _, r := range others {
		rest = append(rest, ProjectReminderList(r, ReminderOriginUnknown))
	}
	return mine, rest
}

// OpenReminders is the end of a wake: the open reminders of the thread it
// wakes, one line each, with its number and time, and its note only for a
// known-clean origin; then the scope's others by number and time alone (#878).
// It returns nothing when none is open.
func OpenReminders(open, others []Reminder) string {
	mine, rest := projectOpenReminders(open, others)
	var b strings.Builder
	if len(mine) != 0 {
		b.WriteString("\nOpen reminders:\n")
	}
	for _, o := range mine {
		b.WriteString(o.String())
	}
	if len(rest) != 0 {
		b.WriteString("\nOpen reminders of other threads of this channel:\n")
	}
	for _, o := range rest {
		b.WriteString(o.String())
	}
	return b.String()
}

// RemindersNamed returns the reminders a wake gives, in order.
func RemindersNamed(wake string) []int64 {
	var out []int64
	lines := strings.Split(wake, "\n")
	for i := 1; i < len(lines); i++ {
		rest, ok := strings.CutPrefix(lines[i], "Reminder ")
		if !ok || lines[i-1] != "" {
			continue
		}
		num, _, _ := strings.Cut(rest, ",")
		if n, err := strconv.ParseInt(num, 10, 64); err == nil && n > 0 {
			out = append(out, n)
		}
	}
	return out
}
