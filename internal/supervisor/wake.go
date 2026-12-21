package supervisor

import (
	"cmp"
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
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// WakeKeyPrefix starts the key of every Send that wakes a supervisor; the
// rest is the position of the last event the wake covers, a "-", and the
// supervisor's thread it is sent to (WakeKey). A reader of the supervisor's
// events tells a wake from a person's input by it, in turn_started's key.
const WakeKeyPrefix = "hataori-wake-"

// WakeKey is the key of the wake that covers the events up to to, sent to
// the supervisor's thread sv. The core takes a send's key once per scope,
// so the thread is part of it: a wake that a supervisor's thread took
// without reading it, as when its resume failed, goes to the thread that
// replaces it under a key of its own (#443).
//
// A wake that went past a gate's hold gave only some threads' turn ends
// (#677): its key has one more part, those threads, so that a reader of
// the log does not take it for a wake that covers the others'.
func WakeKey(sv control.ThreadID, to uint64, only ...control.ThreadID) string {
	key := WakeKeyPrefix + strconv.FormatUint(to, 10) + "-" + strconv.FormatInt(int64(sv), 10)
	for i, id := range only {
		sep := "."
		if i == 0 {
			sep = "-"
		}
		key += sep + strconv.FormatInt(int64(id), 10)
	}
	return key
}

// WakeOnly returns the threads that a wake's key says are all it gave; nil
// for a wake that covers every turn end up to its position.
func WakeOnly(key string) []control.ThreadID {
	key, _, _ = strings.Cut(key, "~")
	rest, _ := strings.CutPrefix(key, WakeKeyPrefix)
	parts := strings.SplitN(rest, "-", 3)
	if len(parts) < 3 {
		return nil
	}
	var out []control.ThreadID
	for _, p := range strings.Split(parts[2], ".") {
		n, err := strconv.ParseInt(p, 10, 64)
		if err != nil || n <= 0 {
			return nil
		}
		out = append(out, control.ThreadID(n))
	}
	return out
}

// ParseWakeKey returns the position a wake's key covers and the thread it
// names; a key from before WakeKey named no thread, and has 0.
func ParseWakeKey(key string) (to uint64, sv control.ThreadID, ok bool) {
	key, _, _ = strings.Cut(key, "~")
	rest, found := strings.CutPrefix(key, WakeKeyPrefix)
	if !found {
		return 0, 0, false
	}
	pos, thread, two := strings.Cut(rest, "-")
	to, err := strconv.ParseUint(pos, 10, 64)
	if err != nil {
		return 0, 0, false
	}
	if two {
		var three bool
		if thread, _, three = strings.Cut(thread, "-"); three && WakeOnly(key) == nil && WakeReminders(key) == nil {
			return 0, 0, false
		}
		n, err := strconv.ParseInt(thread, 10, 64)
		if err != nil || n <= 0 {
			return 0, 0, false
		}
		sv = control.ThreadID(n)
	}
	return to, sv, true
}

// keyFor is the key a stored wake is sent with to sv: its own, unless it
// names another thread, which a replacement then takes under its own key.
// A key from before WakeKey names no thread: sentTo tells which thread
// took it, if one did.
func keyFor(stored string, sv control.ThreadID, sentTo func(key string) (control.ThreadID, bool, error)) (string, error) {
	to, thread, ok := ParseWakeKey(stored)
	if !ok || thread == sv {
		return stored, nil
	}
	if thread == 0 {
		took, taken, err := sentTo(stored)
		if err != nil || !taken || took == sv {
			return stored, err
		}
	}
	if reminders := WakeReminders(stored); reminders != nil {
		return readerKey(ReminderKey(sv, to, reminders...), stored), nil
	}
	return readerKey(WakeKey(sv, to, WakeOnly(stored)...), stored), nil
}

// TurnEnded is the event kind that wakes a supervisor.
const TurnEnded control.EventKind = "turn_ended"

// The event kinds of a person's decision of a supervisor's request, in a
// supervisor's thread of the scope: of an interrupt request, and of a
// proposal. Each wakes the supervisor too, folded into the next wake as a
// turn end is (design, section 7.1, "Autonomy").
const (
	ApprovalAnswered control.EventKind = "approval_answered"
	ProposalAnswered control.EventKind = "proposal_answered"
)

// Ended is a thread's latest turn end since its supervisor was last woken.
type Ended struct {
	Thread control.ThreadID
	Event  control.Event // its last turn_ended event
	// Stale marks a turn end that ended with background tasks running,
	// after which the thread started no turn for BackgroundWait: it wakes
	// the supervisor once, saying the background work has not come back.
	Stale bool
	// Asked marks a thread the supervisor started for a person, not woken
	// for yet (#677).
	Asked bool
	// Failure is the state event of a thread the supervisor started that
	// failed to start (#681); Event is then the turn end before it that was
	// not given yet, or nothing. Person is who asked for it, when a person
	// did and it was not woken for yet.
	Failure *control.Event
	Person  string
}

// BackgroundWait is how long after a turn end with background tasks
// running the waker waits for the thread's next turn before it wakes the
// supervisor for it (#672).
const BackgroundWait = session.BackgroundWait

// Waiting reports whether e, a worker's turn end, waits for the thread's
// background tasks: it completed with some still running. It wakes nobody;
// the thread's next turn end does, or BackgroundWait without one. A turn
// end that is blocked on a question, or failed, wakes as any.
func Waiting(e control.Event) bool {
	var d struct {
		Outcome    string `json:"outcome"`
		Background int    `json:"background"`
	}
	json.Unmarshal(e.Data, &d) // the store checked the event against its schema
	return e.Kind == TurnEnded && d.Outcome == "completion" && d.Background > 0
}

// Gate decides whether a wake happens. The waker's Gates are where the
// loop guard (#274) and the budget (Budget, #273) plug in.
type Gate interface {
	// Admit is given the threads of a wake, by number, before its message
	// is made, and returns those that may wake the supervisor. The events
	// of the others are dropped as read. When it returns none, nothing is
	// sent.
	//
	// With a time, it holds the wake until then: nothing is dropped, the
	// turn ends wait, those that come meanwhile are folded in, and the
	// wake is made again at that time. The threads it returns with the
	// time, if any, go past the hold, in a wake of their own.
	//
	// It is asked only when the supervisor's thread is idle or asleep, but
	// the thread may still start a turn before the wake is sent; the wake
	// is then made again later, and Admit asked again about the same
	// threads. A count of wakes therefore counts the supervisor's
	// turn_started events whose key starts with WakeKeyPrefix, not calls.
	Admit(ctx context.Context, scope string, threads []Ended) ([]Ended, time.Time, error)
}

// Woken is a Gate that is also told of each wake once the supervisor's
// thread accepted it, with the position it covers (the to of its key) and
// the threads the gates admitted to it. The wake's turn may not have
// started yet: a wake that starts the agent of an asleep thread starts its
// turn once the agent is ready. A wake that an earlier run of the waker
// stored, and this one sent again, is not told: its threads are not
// stored.
type Woken interface {
	Woken(ctx context.Context, scope string, to uint64, threads []Ended) error
}

// Clock is the waker's time: the real clock, or a test's.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

type realClock struct{}

func (realClock) Now() time.Time                         { return time.Now() }
func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// RealClock is the clock a Waker and a Budget use when none is given.
var RealClock Clock = realClock{}

// Waker wakes one scope's supervisor (design, section 7.1). It never polls:
// it reads the scope's events from its stored position, and a turn_ended
// of a thread of the scope other than the supervisor's own opens a quiet
// period. The turn ends until it is over, and those while the supervisor's
// turn runs, are folded into one message, a digest, which it gives the
// supervisor's thread with Send and Refuse. A Send refused as busy keeps
// them for after the supervisor's turn.
//
// A wake is stored before it is sent, and its position once it was
// accepted. A daemon that died in between sends the stored wake again
// under the same key, which the core ignores if it was accepted, so the
// supervisor is woken once for each event, across restarts.
//
// It is a client of the control API inside the daemon, as the owner, and
// keeps its position in the store.
type Waker struct {
	// Optional own-thread fallback hooks. Conversation wakers never use them.
	FallbackReady func(context.Context) (bool, error)
	FallbackStop  func(context.Context) (bool, error)
	After         func(context.Context) error
	MainAgent     string

	Core       *core.Core
	Scope      string
	Owner      control.Principal // whose Send wakes it: the instance's owner
	Quiet      time.Duration     // the quiet period
	OutputMax  int               // the cap, in bytes, of each thread's last output
	ThreadsMax int               // the most threads a digest shows
	// WakeEvery, when positive, holds routine turn ends (holdRoutine):
	// they wake the supervisor at most once per WakeEvery, or go with the
	// next wake that something else starts. 0 wakes for each as for any.
	WakeEvery time.Duration
	// Gates are asked in order about each wake: the loop guard (#274)
	// comes before the budget, so that threads it drops spend nothing.
	Gates []Gate
	Clock Clock // nil for the real clock
	Log   *slog.Logger
	// Budget, when set, is the scope's budget: each wake ends with what of
	// it is used (#794). It holds wakes as one of the Gates.
	Budget *Budget
	// Files, when set, are the user's files of the scope (design, section
	// 7.1, "Two layers"): each wake names those that changed since the
	// session was last given or told them, and after each turn of one of
	// the supervisor's threads a line there, through Tell, names those that
	// it wrote, and so does one in the supervisor's own thread.
	Files Files
	// Tell posts a line in the chat thread of id, one of the supervisor's
	// threads, once per key, also across restarts: the chat front end's
	// notice.
	Tell func(ctx context.Context, id control.ThreadID, key, text string) error
	// Hook, when a test sets it, is called at the steps of a wake:
	// "stored", once it is stored and before it is sent, and "sent", once
	// it was accepted and before its position is stored; and "files told",
	// once the lines naming the files that a supervisor's turn wrote were
	// posted, before that is recorded; and "homes caught up", once the
	// conversation reader manager has read its initial event snapshot.
	// An error stops the waker there, as
	// a daemon killed at that moment.
	Hook func(step string) error
	// Before, when set, is called right before each wake is sent to the
	// supervisor's thread, as for the files copied into its docs/.
	Before func(ctx context.Context, thread control.ThreadID)
	// Reminders, when set, are the scope's reminders (#649): one that is due
	// goes into the next wake, or wakes by itself, and each wake ends with
	// those still open.
	Reminders *Reminders
	// Sleep, when set, puts the supervisor's thread to sleep now, if it is
	// idle with nothing running and no person at its terminal, and reports
	// whether it did (runner.Runner.SleepUnlessAsked), and whether a
	// question its agent left open was all that kept it awake. With it,
	// each own-thread wake is given to
	// a conversation of its own (core.Core.AsFresh, #676): an idle thread
	// is put to sleep first, and the wake starts its agent in a new
	// conversation, which ends with the wake's turn; a person's next
	// message resumes the thread's conversation as before. One that is not
	// put to sleep holds the wake for a while, unless a non-blocking question
	// keeps it awake: that wake goes into the thread's conversation (toSleep).
	// Without it, a wake goes into the thread's conversation.
	Sleep func(ctx context.Context, thread control.ThreadID) (slept, asked bool, err error)

	// inputHeld, set by tests, stands for core.Core.InputHeld.
	inputHeld func(control.ThreadID) bool

	target  control.ThreadID // zero: the own thread; otherwise this conversation
	read    atomic.Uint64
	retired bool // set when Run drains a closed conversation reader
}

// held reports whether an input to the supervisor's thread sv waits to be
// tried again after a wake's conversation refused it (#1411).
func (w *Waker) held(sv control.ThreadID) bool {
	if w.inputHeld != nil {
		return w.inputHeld(sv)
	}
	return w.Core.InputHeld(sv)
}

// Read returns the position of the last event the waker read.
func (w *Waker) Read() uint64 { return w.read.Load() }

// errHook wraps an error of the Hook, which ends Run.
type errHook struct{ error }

// Run wakes the supervisor until ctx ends. A failure to read events or
// the store is logged, and reading starts again from the stored position.
func (w *Waker) Run(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if w.target == 0 {
		done := make(chan struct{})
		defer func() { cancel(); <-done }()
		go func() {
			defer close(done)
			for ctx.Err() == nil {
				if err := w.homes(ctx); err != nil && ctx.Err() == nil {
					w.Log.Error("supervisor conversation wakers; retrying", "scope", w.Scope, "err", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
				}
			}
		}()
	}
	for ctx.Err() == nil {
		err := w.run(ctx)
		if errors.Is(err, errReaderRetired) {
			w.retired = true
			return
		}
		var h errHook
		if errors.As(err, &h) {
			w.Log.Warn("supervisor waker stopped by its hook", "scope", w.Scope, "err", h.error)
			return
		}
		if err != nil && ctx.Err() == nil {
			w.Log.Error("supervisor waker", "scope", w.Scope, "err", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

// wake is a digest being sent: it covers the events up to to.
type wake struct {
	fallback  bool // an accepted home input was dropped before it started a turn
	to        uint64
	key, text string
	threads   []Ended               // what the gates admitted; nil for a wake stored by an earlier run
	reminders []Reminder            // due, given by it
	held      []HeldMessage         // the messages written during a usage limit's stop it carries
	outside   []control.OutsideText // the outside sources of the held messages it carries, marking its conversation
	files     []Change              // the user's files it names, told of once it is accepted
	stale     []control.ThreadID    // the stale turn ends offered to the gates for it
	// left are the threads whose turn ends wait for the next wake, as this
	// one gives marked reminders alone (#3012); nil for a wake stored by an
	// earlier run.
	left []control.ThreadID
}

// waking is one run of the waker, from the stored position.
type waking struct {
	w   *Waker
	api control.API
	// plain sends into the supervisor's thread's own conversation, not one
	// of the wake's own: for a wake an open non-blocking question keeps from
	// putting the thread to sleep (own).
	plain   control.API
	own     bool                                    // the wake goes into the thread's own conversation (toSleep)
	pos     uint64                                  // stored: the events up to here are handled
	read    uint64                                  // the last event read
	ended   map[control.ThreadID]control.Event      // folded: each thread's last turn end, or its failed start
	before  map[control.ThreadID]control.Event      // the turn end a failed start in ended came after, not given yet
	decided []control.Event                         // folded: the decisions of its requests, in order
	sending *wake                                   // stored, not known to be accepted
	sv      control.ThreadID                        // the supervisor's thread, as last looked up
	kinds   map[control.ThreadID]control.ThreadKind // of each thread, as asked
	quiet   <-chan time.Time                        // the quiet period, while it runs
	retry   <-chan time.Time                        // a send to try again after an error
	later   <-chan time.Time                        // a step towards the end of a gate's hold
	until   time.Time                               // the end of a gate's hold; zero for none
	held    bool                                    // waits for the supervisor's thread to change, or for a held input
	// waiting holds each worker thread whose last turn end waits for its
	// background tasks (Waiting), until the thread starts a turn or
	// BackgroundWait has passed; then stale holds it, folded like a turn
	// end, until a wake offered it. Both are read again from the event log
	// at each run (loadWaiting), so a restart neither loses nor repeats
	// the wake.
	waiting  map[control.ThreadID]control.Event
	stale    map[control.ThreadID]control.Event
	asks     map[control.ThreadID]bool // the threads with a turn end that are marked (#677)
	bg       <-chan time.Time          // a step towards the first waiting thread's BackgroundWait
	caught   bool                      // the stored events were read: waits are timed from now on
	retiring bool                      // check closure after its pending work drains
	flush    *time.Timer               // bounded idle cursor checkpoints, not one write per event
	// due is whether a reminder is due and no stored wake carries it;
	// remindAt is a step towards the next one (remind).
	due      bool
	remindAt <-chan time.Time
	// stop is the end of the stop that the supervisor's agent's usage limit
	// made, zero for none: no wake is sent before it, and what comes waits
	// (#1422). stopAt is a step towards it; people counts the messages
	// written in the supervisor's threads during it that no wake carries
	// yet.
	stop   time.Time
	stopAt <-chan time.Time
	people int
	// told is the notice of the stop, for the threads a person wrote in
	// during it (tellHeld); zero for the own reader before tellStop, and
	// always for a conversation's.
	told struct {
		pos    uint64
		thread control.ThreadID
		until  time.Time
		known  bool
	}
	// routine marks the turn ends in ended that are held for WakeEvery
	// (holdRoutine), with the time of the thread's first held one; every is a step towards when they wake the supervisor
	// by themselves, and everyDone the last such time that came. woke is
	// when the last wake was given.
	routine   map[control.ThreadID]time.Time
	every     <-chan time.Time
	everyDone time.Time
	woke      time.Time

	// fallback is set while the own reader makes a wake for the fallback
	// agent during the stop: it then gives the messages of every conversation.
	fallback bool
}

func (w *Waker) clock() Clock {
	if w.Clock == nil {
		return realClock{}
	}
	return w.Clock
}

func (w *Waker) run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	caller := control.Caller{Principal: w.Owner, Scopes: []string{w.Scope}, May: control.OpRead | control.OpSend, NoAnswer: true}
	r := &waking{w: w, ended: map[control.ThreadID]control.Event{}, before: map[control.ThreadID]control.Event{}, kinds: map[control.ThreadID]control.ThreadKind{},
		waiting: map[control.ThreadID]control.Event{}, stale: map[control.ThreadID]control.Event{}, asks: map[control.ThreadID]bool{},
		routine: map[control.ThreadID]time.Time{}, api: w.Core.As(caller)}
	if w.Sleep != nil && w.target == 0 {
		r.api = w.Core.AsFresh(caller)
	}
	if w.Sleep != nil {
		r.plain = w.Core.As(caller)
	}
	if err := r.load(ctx); err != nil {
		return err
	}
	r.read = r.pos
	r.retiring = w.target != 0
	w.read.Store(r.read)
	sv, _, err := r.destination(ctx)
	if err != nil {
		return err
	}
	r.sv = sv
	if err := r.loadStop(ctx); err != nil {
		return err
	}
	if w.Files != nil && w.target == 0 { // what the last run did not finish
		if err := r.tellFiles(ctx); err != nil {
			return err
		}
	}
	if err := r.loadWaiting(ctx); err != nil {
		return err
	}
	var reminders <-chan struct{}
	if w.Reminders != nil {
		var end func()
		reminders, end = w.Reminders.subscribe()
		defer end()
	}
	if err := r.remind(ctx); err != nil {
		return err
	}
	evs, err := r.api.Events(ctx, control.Filter{Scope: w.Scope}, r.pos)
	if err != nil {
		return err
	}
	defer func() {
		cancel()
		for range evs { // let the subscription end
		}
	}()
	if r.sending != nil { // a wake the last run did not finish
		if err := r.attempt(ctx); err != nil {
			return err
		}
	}
	defer func() {
		if r.flush != nil {
			r.flush.Stop()
		}
	}()
	for {
		var err error
		var flush <-chan time.Time
		if r.flush != nil {
			flush = r.flush.C
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case e, ok := <-evs:
			if !ok {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return errors.New("supervisor: the events ended")
			}
			if err = r.event(ctx, e); err == nil {
				err = r.handedOver(ctx, e)
			}
		case <-flush:
			r.flush = nil
			if r.caught && r.empty() && r.sending == nil && len(r.waiting) == 0 && r.read > r.pos {
				err = r.advance(ctx, r.read)
			}
		case <-r.quiet:
			r.quiet = nil
			err = r.attempt(ctx)
		case <-r.retry:
			r.retry = nil
			err = r.attempt(ctx)
		case <-r.later:
			r.later = nil
			if r.hold() {
				continue
			}
			r.until = time.Time{}
			err = r.attempt(ctx)
		case <-r.stopAt:
			r.stopAt = nil
			if r.w.target == 0 && r.w.FallbackStop != nil {
				eligible, err := r.w.FallbackStop(ctx)
				if err != nil {
					return err
				}
				if eligible {
					r.stopAt = r.w.clock().After(holdStep)
					err = r.attempt(ctx)
					break
				}
			}
			if r.w.target == 0 && r.stopStep() {
				// Each thread a person wrote in since is told why nothing
				// answers there.
				if err := r.tellHeld(ctx); err != nil {
					return err
				}
				continue
			}
			err = r.endStop(ctx)
		case <-r.bg:
			r.bg = nil
			r.background()
		case <-r.every:
			r.every = nil
			err = r.routineStep(ctx)
		case <-r.remindAt:
			err = r.reminded(ctx)
		case <-reminders:
			err = r.reminded(ctx)
		}
		if err != nil {
			return err
		}
		if err := r.checkpoint(ctx); err != nil {
			return err
		}
		r.armEvery()
	}
}

// event folds one event of the scope.
func (r *waking) event(ctx context.Context, e control.Event) error {
	if r.w.target != 0 && e.Thread == r.w.target && e.Kind == "state" {
		var d struct{ To control.State }
		if json.Unmarshal(e.Data, &d) == nil {
			r.retiring = terminalHome(d.To)
		}
	}
	if e.Pos > r.read {
		r.read = e.Pos
		r.w.read.Store(e.Pos)
	}
	if e.Kind == control.CaughtUp {
		// What waits for background tasks waits from now on, by the clock:
		// a turn end read before this may have its next turn further on.
		r.caught = true
		r.background()
		if r.due {
			if err := r.reminded(ctx); err != nil {
				return err
			}
		}
		// Messages held for a usage limit whose stop ended, and that no
		// stored wake carries, as after a restart between the two: no event
		// is left to make their wake, so it is made now (#1422).
		if r.people > 0 && !r.stopped() && r.sending == nil && r.quiet == nil && r.later == nil && r.retry == nil {
			return r.attempt(ctx)
		}
		// Nothing waits: the events read so far need not be read again.
		if r.empty() && r.sending == nil && len(r.waiting) == 0 && r.read > r.pos {
			return r.advance(ctx, r.read)
		}
		return nil
	}
	if e.Thread == 0 {
		return nil
	}
	if err := r.handedHeld(ctx, e); err != nil {
		return err
	}
	if e.Pos <= r.pos && (e.Kind == TurnEnded || e.Kind == ApprovalAnswered || e.Kind == ProposalAnswered || failedStart(e)) {
		// Covered by a wake already: one stored by the last run, sent again
		// and accepted before the subscription reached it.
		return nil
	}
	if e.Kind == TurnEnded || failedStart(e) {
		kind, err := r.kind(ctx, e.Thread)
		if err != nil {
			return err
		}
		if !kind.Confined() {
			home, err := r.w.homeOf(ctx, e)
			if err != nil || home != r.w.target {
				return err
			}
		}
	}
	if e.Kind == ApprovalAnswered || e.Kind == ProposalAnswered {
		// A person decided one of the supervisor's requests, in the thread
		// that made it: it wakes that one, the own thread or a conversation
		// (#878).
		if home, ok, err := r.decidedIn(ctx, e); err != nil || !ok || home != r.w.target {
			return err
		}
		r.decided = append(r.decided, e)
		if r.quiet == nil && r.sending == nil && r.later == nil {
			r.quiet = r.w.clock().After(r.w.Quiet)
		}
		return nil
	}
	if e.Kind == TurnEnded || e.Kind == "state" && reopened(e) {
		// The supervisor's thread may be new since it was looked up, or an
		// older one a person reopened (core's ReopenThread).
		sv, _, err := r.destination(ctx)
		if err != nil {
			return err
		}
		r.sv = sv
	}
	if r.w.Files != nil && r.w.target == 0 && (e.Kind == TurnEnded || closed(e)) {
		if err := r.turned(ctx, e); err != nil {
			return err
		}
	}
	if e.Kind == TurnEnded {
		kind, err := r.kind(ctx, e.Thread)
		if err != nil {
			return err
		}
		if kind == control.KindSupervisor || kind == control.KindConversation {
			if r.w.target == 0 {
				if err := r.limited(ctx, e); err != nil {
					return err
				}
			} else {
				stopped := r.stopped()
				if err := r.loadStop(ctx); err != nil {
					return err
				}
				if stopped && !r.stopped() && (!r.empty() || r.sending != nil) && r.quiet == nil && r.later == nil && r.retry == nil {
					// The owner may have released before this reader saw the
					// event. Replace the cleared stop timer with normal admission;
					// the quiet period already elapsed while the stop held it.
					r.quiet = r.w.clock().After(0)
				}
			}
		}
	}
	if e.Thread == r.sv && e.Kind == "state" {
		if err := r.notStarted(ctx, e); err != nil {
			return err
		}
	}
	if e.Thread == r.sv || e.Thread == r.w.target {
		// Its own turns never wake it, but end what holds a wake.
		if r.held && r.quiet == nil && r.free() && (e.Kind == TurnEnded || e.Kind == "state") {
			return r.attempt(ctx)
		}
		return nil
	}
	if failedStart(e) {
		return r.failed(ctx, e)
	}
	if e.Kind == "turn_started" || closed(e) {
		// The thread's background work came back, or it went on, or the
		// thread was closed: the turn end it waited from wakes nobody, and
		// its next one wakes as any.
		delete(r.waiting, e.Thread)
		delete(r.stale, e.Thread)
		return nil
	}
	if e.Kind != TurnEnded {
		return nil
	}
	// A supervisor's thread of the scope other than the current one, as
	// one a person closed and the daemon replaced, or a conversation,
	// wakes nothing either.
	kind, err := r.kind(ctx, e.Thread)
	if err != nil {
		return err
	}
	own := kind.Confined()
	if !own {
		// Given already, by a wake that went past a hold: the waker's
		// position is still before it.
		if to, err := r.wokenTo(ctx, e.Thread); err != nil || e.Pos <= to {
			return err
		}
		asked, err := r.asked(ctx)
		if err != nil {
			return err
		}
		r.asks[e.Thread] = asked[e.Thread]
	}
	if !own && Waiting(e) {
		// Not the end of anything yet (#672).
		r.waiting[e.Thread] = e
		if r.caught {
			r.background()
		}
		return nil
	}
	_, had := r.ended[e.Thread]
	if !Fold(r.ended, e, own) {
		return nil
	}
	if held, err := r.holdRoutine(ctx, e, had); err != nil || held {
		return err
	}
	// While a gate holds the wake, what comes waits for the hold's end,
	// unless a person waits for it.
	if r.quiet == nil && r.sending == nil && (r.later == nil || r.asks[e.Thread]) {
		r.quiet = r.w.clock().After(r.w.Quiet)
	}
	return nil
}

// free reports whether a wake may be made now for something folded: no
// gate holds it, or a marked thread's turn end is there.
func (r *waking) free() bool {
	if r.later == nil {
		return true
	}
	for id, asked := range r.asks {
		_, ended := r.ended[id]
		_, stale := r.stale[id]
		if asked && (ended || stale) {
			return true
		}
	}
	return false
}

// kind returns the kind of thread id, which never changes, as asked once.
func (r *waking) kind(ctx context.Context, id control.ThreadID) (control.ThreadKind, error) {
	kind, ok := r.kinds[id]
	if !ok {
		var err error
		if kind, err = r.w.Core.Kind(ctx, id); err != nil {
			return "", err
		}
		r.kinds[id] = kind
	}
	return kind, nil
}

// empty reports whether nothing is folded.
func (r *waking) empty() bool {
	return len(r.ended) == 0 && len(r.decided) == 0 && len(r.stale) == 0 && !r.due && r.people == 0
}

// handedHeld lets the own reader take over the held messages of a
// conversation that closed, removed or failed (ownsHeld), at e, its change of
// state: its reader no longer gives them, and when the stop ended before,
// no other event may come to make their wake (#2019).
func (r *waking) handedHeld(ctx context.Context, e control.Event) error {
	if r.w.target != 0 || e.Kind != "state" || r.stopped() {
		return nil // a stop's end counts them (endStop)
	}
	var d struct{ To control.State }
	json.Unmarshal(e.Data, &d) // the store checked the event against its schema
	if !terminalHome(d.To) {
		return nil
	}
	kind, err := r.kind(ctx, e.Thread)
	if err != nil || kind != control.KindConversation {
		return err
	}
	before := r.people
	if err := r.countHeld(ctx); err != nil {
		return err
	}
	if r.people > before && r.quiet == nil && r.sending == nil && r.later == nil && r.retry == nil {
		r.quiet = r.w.clock().After(r.w.Quiet)
	}
	return nil
}

// closed reports whether e is a thread's change of state to closed.
func closed(e control.Event) bool {
	if e.Kind != "state" {
		return false
	}
	var d struct {
		To string `json:"to"`
	}
	json.Unmarshal(e.Data, &d) // the store checked the event against its schema
	return d.To == string(control.Closed)
}

// failedStart reports whether e is a session's failure to start: its
// thread runs no turn, and no turn end will tell the supervisor.
func failedStart(e control.Event) bool {
	if e.Kind != "state" {
		return false
	}
	var d struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	json.Unmarshal(e.Data, &d) // the store checked the event against its schema
	return d.From == string(control.Creating) && d.To == string(control.Failed)
}

// stands reports whether e, a failed start, is of a thread that the
// supervisor started or gave accepted input, and how that thread is still:
// a session that could not resume was replaced in the same step, and a person
// may have started the thread again, or closed it.
func (r *waking) stands(ctx context.Context, e control.Event) (bool, error) {
	var stands bool
	err := r.w.Core.Store.DB.QueryRowContext(ctx, `SELECT state = ?
		AND (EXISTS (SELECT 1 FROM events WHERE thread_id = threads.id AND kind = 'thread_created' AND json_extract(data, '$.from') = ?)
			OR EXISTS (SELECT 1 FROM thread_homes WHERE thread = threads.id AND after < ?))
		AND NOT EXISTS (SELECT 1 FROM events WHERE thread_id = threads.id AND kind = 'state' AND pos > ?)
		FROM threads WHERE id = ?`, string(control.Failed), ID(r.w.Scope), int64(e.Pos), int64(e.Pos), int64(e.Thread)).Scan(&stands)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("supervisor: a thread that failed: %w", err)
	}
	return stands, nil
}

// failed folds e, a failed start that stands. It is given at once, with no
// quiet period, and no hourly limit holds it. A turn end of the thread that
// was not given yet goes with it.
func (r *waking) failed(ctx context.Context, e control.Event) error {
	kind, err := r.kind(ctx, e.Thread)
	if err != nil || kind.Confined() {
		return err
	}
	if to, err := r.wokenTo(ctx, e.Thread); err != nil || e.Pos <= to {
		return err
	}
	if stands, err := r.stands(ctx, e); err != nil || !stands {
		return err
	}
	switch last, ok := r.ended[e.Thread]; {
	case !ok:
		delete(r.before, e.Thread)
	case last.Kind == TurnEnded:
		r.before[e.Thread] = last
	}
	r.ended[e.Thread], r.asks[e.Thread] = e, true
	delete(r.routine, e.Thread)
	switch {
	case r.quiet != nil || r.sending != nil:
		return nil // into the wake being folded, or the one after it
	case !r.caught:
		r.quiet = r.w.clock().After(r.w.Quiet) // with what else the log still has
		return nil
	}
	return r.attempt(ctx)
}

// staleLine is the digest's line for a stale turn end.
const staleLine = "Its background work has not come back: no turn started in the hour since this turn end."

// staleIn reports whether text, a digest, gives thread id's turn end as
// stale: the paragraph of the thread has the stale line.
func staleIn(text string, id control.ThreadID) bool {
	at := "\nThread " + strconv.FormatInt(int64(id), 10)
	for i := 0; ; {
		j := strings.Index(text[i:], at)
		if j < 0 {
			return false
		}
		start := i + j + len(at)
		if start < len(text) && (text[start] == ':' || text[start] == '\n') {
			para := text[start:]
			if end := strings.Index(para, "\n\n"); end >= 0 {
				para = para[:end]
			}
			return strings.Contains(para, staleLine)
		}
		i = start
	}
}

// background moves each waiting thread whose BackgroundWait has passed to
// stale, opening the quiet period as a turn end does, and sets the timer
// for the next one. A timer does not count the time the host slept, so it
// waits a step at a time, by the wall clock.
func (r *waking) background() {
	now := r.w.clock().Now()
	var next time.Time
	for id, e := range r.waiting {
		due := e.Time.Add(BackgroundWait)
		if due.After(now) {
			if next.IsZero() || due.Before(next) {
				next = due
			}
			continue
		}
		delete(r.waiting, id)
		r.stale[id] = e
		if r.quiet == nil && r.sending == nil && (r.later == nil || r.asks[id]) {
			r.quiet = r.w.clock().After(r.w.Quiet)
		}
	}
	r.bg = nil
	if !next.IsZero() {
		r.bg = r.w.clock().After(min(next.Sub(now), holdStep))
	}
}

// loadWaiting reads from the event log the worker threads of the scope
// whose last turn end waits for background tasks, with no turn started
// since and not closed, from after where the waker began (since) up to
// its stored position: those after it come again with the events. One
// whose BackgroundWait has passed was told if a wake given to a
// supervisor thread of the scope since then, or the wake stored to be
// sent, gives it as stale; any other is stale now.
func (r *waking) loadWaiting(ctx context.Context) error {
	db := r.w.Core.Store.DB
	rows, err := db.QueryContext(ctx, `SELECT e.pos, e.thread_id, e.time, e.data FROM events e JOIN threads t ON t.id = e.thread_id
		WHERE t.scope = ? AND t.kind = ? AND t.state != ? AND e.kind = 'turn_ended' AND e.pos <= ?
		AND e.pos > max((SELECT max(since, dropped) FROM supervisor_wakes WHERE scope = ?),
			coalesce((SELECT since FROM supervisor_conversation_wakes WHERE scope = ? AND thread = ?), 0))
		AND e.pos = (SELECT max(pos) FROM events WHERE thread_id = e.thread_id AND kind = 'turn_ended')
		AND NOT EXISTS (SELECT 1 FROM events s WHERE s.thread_id = e.thread_id AND s.kind = 'turn_started' AND s.pos > e.pos)`,
		r.w.Scope, string(control.KindOrdinary), string(control.Closed), int64(r.pos), r.w.Scope, r.w.Scope, int64(r.w.target))
	if err != nil {
		return fmt.Errorf("supervisor: threads waiting on background tasks: %w", err)
	}
	var found []control.Event
	for rows.Next() {
		var (
			e    = control.Event{Kind: TurnEnded, Scope: r.w.Scope}
			ms   int64
			data []byte
		)
		if err := rows.Scan(&e.Pos, &e.Thread, &ms, &data); err != nil {
			rows.Close()
			return fmt.Errorf("supervisor: threads waiting on background tasks: %w", err)
		}
		e.Time, e.Data = time.UnixMilli(ms), json.RawMessage(data)
		if Waiting(e) {
			found = append(found, e)
		}
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("supervisor: threads waiting on background tasks: %w", err)
	}
	asked, err := r.asked(ctx)
	if err != nil {
		return err
	}
	now := r.w.clock().Now()
	for _, e := range found {
		home, err := r.w.homeOf(ctx, e)
		if err != nil {
			return err
		}
		if home != r.w.target {
			continue
		}
		r.asks[e.Thread] = asked[e.Thread]
		if due := e.Time.Add(BackgroundWait); due.After(now) {
			r.waiting[e.Thread] = e
			continue
		}
		told, err := r.toldStale(ctx, e)
		if err != nil {
			return err
		}
		if !told {
			r.stale[e.Thread] = e
		}
	}
	if len(r.stale) > 0 && r.quiet == nil {
		r.quiet = r.w.clock().After(r.w.Quiet)
	}
	return nil
}

// toldStale reports whether a wake after e, given to a supervisor's own
// thread of the scope or stored to be sent, gives e's thread as stale.
func (r *waking) toldStale(ctx context.Context, e control.Event) (bool, error) {
	if r.sending != nil && staleIn(r.sending.text, e.Thread) {
		return true, nil
	}
	rows, err := r.w.Core.Store.DB.QueryContext(ctx, `SELECT json_extract(data, '$.text'),
		(SELECT json_extract(s.data, '$.key') FROM events s WHERE s.thread_id = events.thread_id AND s.kind = 'turn_started'
		AND json_extract(s.data, '$.session') = json_extract(events.data, '$.session')
		AND json_extract(s.data, '$.turn') = json_extract(events.data, '$.turn') LIMIT 1)
		FROM events WHERE kind = 'input' AND pos > ?
		AND thread_id IN (SELECT id FROM threads WHERE scope = ? AND (kind = 'supervisor' OR kind = 'conversation' AND id = ?))
		AND substr(json_extract(data, '$.text'), 1, 9) = 'hataori: '`, int64(e.Pos), r.w.Scope, int64(r.w.target))
	if err != nil {
		return false, fmt.Errorf("supervisor: threads waiting on background tasks: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var text, key sql.NullString
		if err := rows.Scan(&text, &key); err != nil {
			return false, fmt.Errorf("supervisor: threads waiting on background tasks: %w", err)
		}
		if sameReader(key.String, r.w.target) && staleIn(text.String, e.Thread) {
			return true, nil
		}
	}
	return false, rows.Err()
}

// attempt sends the stored wake, or makes one of what is folded and sends
// it, unless the supervisor's thread cannot take it now.
func (r *waking) attempt(ctx context.Context) error {
	r.fallback = false
	defer func() { r.fallback = false }()
	if r.w.target != 0 {
		if err := r.loadStop(ctx); err != nil {
			return err
		}
	}
	if r.w.target == 0 && r.w.FallbackReady != nil && r.sending != nil {
		// A launch can wait after the accepted transaction. Retry that
		// exact first input before any availability or readiness decision;
		// a replay must not select again or lose its carried messages.
		if _, taken, err := r.w.Core.SentTo(ctx, r.w.Scope, r.sending.key); err != nil {
			return err
		} else if taken {
			if err := r.w.Core.RecoverFresh(ctx, r.w.Scope, r.sending.key); err != nil {
				r.w.Log.Warn("starting an accepted fresh wake; trying again", "scope", r.w.Scope, "err", ErrText(err))
				r.retry = r.w.clock().After(holdStep)
				return nil
			}
			if r.w.After != nil {
				if err := r.w.After(ctx); err != nil {
					return err
				}
			}
			return r.next(ctx)
		}
	}
	if r.w.target == 0 && r.w.FallbackReady != nil {
		ready, err := r.w.FallbackReady(ctx)
		if err != nil {
			return err
		}
		if !ready {
			r.retry = r.w.clock().After(holdStep)
			return nil
		}
		// A wake on the fallback agent during the stop gives every held
		// message (ownsHeld): the conversations' own agents are stopped.
		r.fallback = r.stopped()
		if err := r.countHeld(ctx); err != nil {
			return err
		}
	} else if r.stopped() {
		return nil // all of it waits for the stop's end (endStop)
	}
	if r.sending == nil && !r.wakes() {
		r.held = false
		return nil
	}
	if r.w.target != 0 && r.sending != nil {
		// The home may have closed after taking the wake, before its cursor
		// was committed. A fallback must not give that accepted wake again.
		if delivered, waiting, err := r.accepted(ctx); err != nil {
			return err
		} else if delivered {
			return r.next(ctx)
		} else if waiting {
			r.held = true
			return nil
		}
	}
	// Unlisted scopes have no own-thread fallback: a wake goes only to its
	// live conversation home (#877). One with no such home is dropped.
	if r.w.Core.Scopes[r.w.Scope].Unlisted {
		if _, live, err := r.home(ctx); err != nil {
			return err
		} else if !live {
			return r.dropWithoutHome(ctx)
		}
	}
	sv, ready, err := r.ready(ctx)
	if err != nil || !ready {
		return err
	}
	if r.sending == nil && r.w.Files != nil {
		// Made only once the supervisor's last turn end was read, so that the
		// line that names what that turn wrote comes before the wake
		// (turned).
		var last uint64
		err := r.w.Core.Store.DB.QueryRowContext(ctx, `SELECT coalesce(max(pos), 0) FROM events WHERE thread_id = ? AND kind = ?`,
			int64(sv), string(TurnEnded)).Scan(&last)
		if err != nil {
			return fmt.Errorf("supervisor: the supervisor's last turn end: %w", err)
		}
		if last > r.read {
			r.held = true
			return nil
		}
	}
	if r.sending == nil {
		w, ok, err := r.prepare(ctx)
		if err != nil || !ok {
			return err
		}
		// Only for a wake the gates let through, and before it is stored: one
		// that has to wait is made again, with what came since.
		if ok, err := r.toSleep(ctx, sv); err != nil || !ok {
			return err
		}
		// Making it read every thread: the supervisor's may have started a
		// turn since, which could also have asked a question by now.
		if again, ready, err := r.ready(ctx); err != nil || !ready || again != sv {
			r.held = true
			return err
		}
		carries, err := r.carries(ctx, w.key, w.threads)
		if err != nil {
			return err
		}
		r.sending = w
		if err := r.store(ctx, carries, r.carriesReminders(ctx, w.key, w.reminders), r.carriesHeld(ctx, w.key, w.held)); errors.Is(err, errReminder) || errors.Is(err, errHeldTaken) {
			r.sending = nil // made again, without it
			return r.attempt(ctx)
		} else if err != nil {
			return err
		}
		if err := r.hook("stored"); err != nil {
			return err
		}
	}
	if ok, err := r.toSleep(ctx, sv); err != nil || !ok {
		return err // one stored by an earlier run
	}
	key, err := keyFor(r.sending.key, sv, func(key string) (control.ThreadID, bool, error) {
		return r.w.Core.SentTo(ctx, r.w.Scope, key)
	})
	if err != nil {
		return err
	}
	if key != r.sending.key {
		// Stored for a thread that is no longer the supervisor's.
		from := r.sending.key
		renames := r.renames(ctx, from, key)
		r.sending.key = key
		if err := r.store(ctx, renames, r.renamesReminders(ctx, from, key), r.renamesHeld(ctx, from, key)); err != nil {
			return err
		}
	}
	if held, err := r.holdStoredQuietBudget(ctx); err != nil || held {
		return err
	}
	// A Send of a key the thread took already is a repeat the core ignores:
	// after a launch it refused, that would read as the wake given.
	if refused, err := r.refusedTake(ctx, sv); err != nil || refused {
		if err != nil {
			return err
		}
		return r.refused(ctx, sv, nil)
	}
	if r.w.Before != nil {
		r.w.Before(ctx, sv)
	}
	api := r.api
	if sv != r.w.target && r.w.Sleep != nil {
		switch {
		case r.own:
			api = r.plain
		case r.w.target != 0: // the own thread's r.api is fresh already
			api = r.w.Core.AsFresh(control.Caller{Principal: r.w.Owner, Scopes: []string{r.w.Scope}, May: control.OpRead | control.OpSend, NoAnswer: true})
		}
	}
	// The held messages' outside sources mark the conversation the wake
	// goes to before its agent reads the text (#1909).
	err = api.Send(ctx, sv, r.sending.key, control.Input{Text: r.sending.text, Outside: r.sending.outside}, control.Refuse)
	switch {
	case err == nil:
		if r.w.target == 0 && r.w.After != nil {
			if err := r.w.After(ctx); err != nil {
				return err
			}
			var active int
			err := r.w.Core.Store.DB.QueryRowContext(ctx, `SELECT active FROM supervisor_stops WHERE scope=?`, r.w.Scope).Scan(&active)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if active == 0 {
				r.stop, r.stopAt = time.Time{}, nil
			}
		}
		if err := r.hook("sent"); err != nil {
			return err
		}
		r.w.Log.Info("supervisor woken", "scope", r.w.Scope, "thread", int64(sv), "to", r.sending.to)
		if len(r.sending.files) > 0 {
			if err := r.w.Files.Told(ctx, r.w.Scope, r.sending.files); err != nil {
				return err
			}
		}
		for _, g := range r.w.Gates {
			if t, ok := g.(Woken); ok && r.sending.threads != nil {
				if err := t.Woken(ctx, r.w.Scope, r.sending.to, r.sending.threads); err != nil {
					r.w.Log.Error("supervisor waker: a gate on a wake", "scope", r.w.Scope, "err", err)
				}
			}
		}
		if r.w.target != 0 {
			if delivered, waiting, err := r.accepted(ctx); err != nil {
				return err
			} else if !delivered {
				if !waiting {
					return r.attempt(ctx)
				} // the accepted input was dropped; fall back now
				r.held = true
				return nil
			}
		}
		return r.next(ctx)
	case errors.Is(err, core.ErrBusy):
		// Not accepted: a repeated key is ignored before a running turn is
		// refused. The next wake is made again, with what came since.
		r.sending, r.held = nil, true
		if err := r.store(ctx, r.drops(ctx), r.dropsReminders(ctx), r.dropsHeld(ctx)); err != nil {
			return err
		}
		if r.w.Reminders != nil {
			// What it carried may be another reader's now, as its
			// conversation was closed or reopened meanwhile (#878).
			r.w.Reminders.notify()
		}
		if err := r.countHeld(ctx); err != nil {
			return err
		}
		return r.remind(ctx) // what it carried is due again
	case stoppedByPlugin(err):
		// A plugin's handler stopped this wake (design, section 7.3): the
		// same text would be stopped again, so it is dropped, and the turn
		// ends it named wake no one. A handler that failed is not this
		// case: the wake is tried again until the plugin is back.
		r.w.Log.Warn("supervisor wake stopped by a plugin", "scope", r.w.Scope, "thread", int64(sv), "err", ErrText(err))
		if err := r.stopsHeld(ctx, r.sending.key); err != nil {
			return err
		}
		if !r.empty() && r.quiet == nil && r.free() {
			r.quiet = r.w.clock().After(r.w.Quiet)
		}
		return nil
	default:
		if refused, rerr := r.refusedTake(ctx, sv); rerr != nil {
			return rerr
		} else if refused {
			return r.refused(ctx, sv, err)
		}
		r.w.Log.Warn("waking the supervisor; trying again", "scope", r.w.Scope, "thread", int64(sv), "err", ErrText(err))
		r.retry = r.w.clock().After(max(r.w.Quiet, time.Second))
		return nil
	}
}

// refusedTake reports whether the supervisor's own thread sv took the
// stored wake's key while the launch it made was refused (#2234): the key
// started no turn there, and no launch or input waits with it. A session
// that came up (idle) holds its first input until the runner hands it
// over, so that is a launch made, not refused. The core keeps a refused
// key taken, so a Send of it again is ignored as a repeat. A
// conversation's reader is not asked: its wake falls back (accepted).
func (r *waking) refusedTake(ctx context.Context, sv control.ThreadID) (bool, error) {
	if r.w.target != 0 {
		return false, nil
	}
	took, taken, err := r.w.Core.SentTo(ctx, r.w.Scope, r.sending.key)
	if err != nil || !taken || took != sv {
		return false, err
	}
	var started, waiting bool
	err = r.w.Core.Store.DB.QueryRowContext(ctx, `SELECT
		EXISTS (SELECT 1 FROM events WHERE thread_id = ? AND kind = 'turn_started' AND json_extract(data, '$.key') = ?),
		EXISTS (SELECT 1 FROM waiting_inputs WHERE thread_id = ? AND json_extract(input, '$.key') = ?)
		OR EXISTS (SELECT 1 FROM sessions WHERE thread_id = ? AND state IN ('creating', 'idle')
			AND CASE WHEN json_valid(first_input) THEN json_extract(first_input, '$.key') END = ?)`,
		int64(sv), r.sending.key, int64(sv), r.sending.key, int64(sv), r.sending.key).Scan(&started, &waiting)
	if err != nil {
		return false, fmt.Errorf("supervisor: the wake's launch: %w", err)
	}
	return !started && !waiting, nil
}

// refused drops the stored wake whose launch the supervisor's thread sv
// refused (refusedTake), as a busy one is: it is not given, and what it
// carried goes into the next wake, made under a key of its own once
// something new comes. Not at once: the refusal's own state events would
// make it again and again.
func (r *waking) refused(ctx context.Context, sv control.ThreadID, err error) error {
	args := []any{"scope", r.w.Scope, "thread", int64(sv), "to", r.sending.to}
	if err != nil {
		args = append(args, "err", ErrText(err))
	}
	r.w.Log.Error("supervisor not woken: its thread refused the wake's launch; the wake waits for the next one", args...)
	r.sending, r.held = nil, false
	if err := r.store(ctx, r.drops(ctx), r.dropsReminders(ctx), r.dropsHeld(ctx)); err != nil {
		return err
	}
	if err := r.countHeld(ctx); err != nil {
		return err
	}
	return r.remind(ctx)
}

// next stores the wake that was sent as given (delivered), and opens the
// quiet period of what came meanwhile.
func (r *waking) next(ctx context.Context) error {
	if err := r.delivered(ctx); err != nil {
		return err
	}
	if !r.empty() && r.quiet == nil && r.free() {
		r.quiet = r.w.clock().After(r.w.Quiet)
	}
	return nil
}

func (r *waking) hook(step string) error {
	if r.w.Hook == nil {
		return nil
	}
	if err := r.w.Hook(step); err != nil {
		return errHook{err}
	}
	return nil
}

// toSleep puts the supervisor's thread sv, idle, to sleep before a wake is
// given, since a conversation of its own starts only from asleep (Sleep),
// and reports whether the wake may go on. One that is not put to sleep
// holds the wake, until the thread changes or holdStep has passed, and it
// is made then, with what came since. A wake the thread took already, which
// the Send only ignores, puts nothing to sleep.
//
// An idle thread with a question open asked it without blocking: the agent
// went on past it, and nothing but a new turn withdraws it, so it would
// refuse every sleep for as long as no one answers. When that question is
// all that keeps it awake (asked), the wake goes into the conversation the
// question is in: a wake's conversation, which a fresh caller's Send may
// continue, or the thread's own (own), as a person's message would. The
// waker's caller (NoAnswer) keeps it from being taken as the answer. A person at
// its terminal, a background task or input not yet reported still holds
// the wake.
func (r *waking) toSleep(ctx context.Context, sv control.ThreadID) (bool, error) {
	r.own = false
	if r.w.Sleep == nil || sv == r.w.target {
		return true, nil
	}
	now, state, err := r.destination(ctx)
	if err != nil || now != sv || state != control.Idle {
		return err == nil, err
	}
	if r.sending != nil {
		if took, ok, err := r.w.Core.SentTo(ctx, r.w.Scope, r.sending.key); err != nil || ok && took == sv {
			return err == nil, err
		}
	}
	slept, asked, err := r.w.Sleep(ctx, sv)
	if err != nil {
		return false, err
	}
	if !slept {
		if asked {
			// A wake's conversation the question kept awake takes the wake
			// as a fresh caller's input (core.Core.AsFresh); the thread's
			// own conversation takes it as a person's message would.
			var aside bool
			err := r.w.Core.Store.DB.QueryRowContext(ctx, `SELECT coalesce((SELECT set_aside IS NOT NULL FROM sessions WHERE thread_id = ? ORDER BY id DESC LIMIT 1), 0)`,
				int64(sv)).Scan(&aside)
			if err != nil {
				return false, fmt.Errorf("supervisor: the supervisor's conversation: %w", err)
			}
			r.w.Log.Info("the supervisor's thread keeps a non-blocking question open; the wake goes into its conversation", "scope", r.w.Scope, "thread", int64(sv), "wake's", aside)
			r.own = !aside
			return true, nil
		}
		r.w.Log.Info("the supervisor's thread was not put to sleep for a wake; trying again", "scope", r.w.Scope, "thread", int64(sv))
		r.held = true
		r.retry = r.w.clock().After(holdStep)
	}
	return slept, nil
}

// ready looks up the supervisor's thread and reports whether it may be
// woken now: idle or asleep, with no input held for it
// (core.Core.InputHeld). Running, it is not sent to, so that a wake
// never goes in while its turn may ask a question; should the turn start
// and ask one before the Send, the waker's caller (NoAnswer) has the Send
// refused as busy instead of taken as the answer. None yet, starting, waiting, failed or closed, it is not sent
// to either. In each case the wake waits for the thread's next turn end
// or change of state.
func (r *waking) ready(ctx context.Context) (control.ThreadID, bool, error) {
	sv, state, err := r.destination(ctx)
	if err != nil {
		return 0, false, err
	}
	r.sv = sv
	if state != control.Idle && state != control.Asleep {
		r.held = true
		return sv, false, nil
	}
	if r.w.held(sv) {
		// A message refused while a wake's conversation ran is tried again
		// by its client within seconds: it goes first, and the wake is made
		// after its turn, or once it is no longer held (#1411).
		if !r.held {
			r.w.Log.Info("supervisor wake held: an input refused by a wake's conversation waits", "scope", r.w.Scope, "thread", sv)
		}
		r.held = true
		r.retry = r.w.clock().After(heldStep)
		return sv, false, nil
	}
	return sv, true, nil
}

// heldStep is how often a wake held behind a held input looks again.
const heldStep = 2 * time.Second

// prepare makes the wake of what is folded. Without a thread the gate
// admits and without a decision, the events are handled and nothing is
// sent. The decisions name no worker's turn end, so a gate drops none of
// them, but a gate's hold holds them too.
func (r *waking) prepare(ctx context.Context) (*wake, bool, error) {
	rows, err := askedRows(ctx, r.w.Core, r.w.Scope)
	if err != nil {
		return nil, false, err
	}
	fails := map[control.ThreadID]*control.Event{}
	for id, e := range r.ended {
		if e.Kind != "state" {
			continue
		}
		stands, err := r.stands(ctx, e)
		if err != nil {
			return nil, false, err
		}
		if stands {
			fails[id] = &e
			continue
		}
		// It went on since: what is left is the turn end before it.
		delete(r.ended, id)
		if b, ok := r.before[id]; ok {
			r.ended[id] = b
		}
		r.asks[id] = slices.ContainsFunc(rows, func(a askedRow) bool { return a.thread == id })
	}
	var threads []Ended
	for id, e := range r.ended {
		if _, ok := r.stale[id]; ok {
			continue
		}
		if fails[id] != nil {
			e = r.before[id] // or none
		}
		threads = append(threads, Ended{Thread: id, Event: e, Failure: fails[id]})
	}
	var stale []control.ThreadID
	for id, e := range r.stale {
		threads = append(threads, Ended{Thread: id, Event: e, Stale: true, Failure: fails[id]})
		stale = append(stale, id)
	}
	for i, t := range threads {
		for _, a := range rows {
			if a.thread == t.Thread {
				threads[i].Asked, threads[i].Person = true, a.person
			}
		}
	}
	// By number, those that failed first, then those a person waits for:
	// ThreadsMax cuts off the others.
	rank := func(t Ended) int {
		switch {
		case t.Failure != nil:
			return 0
		case t.Asked:
			return 1
		}
		return 2
	}
	sort.Slice(threads, func(i, j int) bool {
		if a, b := rank(threads[i]), rank(threads[j]); a != b {
			return a < b
		}
		return threads[i].Thread < threads[j].Thread
	})
	decided := slices.Clone(r.decided)
	// The reminders, as they are now: those due go into this wake, the
	// others are listed at its end.
	if err := r.remind(ctx); err != nil {
		return nil, false, err
	}
	var due, open, others []Reminder
	now := r.w.clock().Now()
	if r.w.Reminders != nil {
		if open, others, err = r.w.Reminders.open(ctx, r.w.target); err != nil {
			return nil, false, err
		}
		i := sort.Search(len(open), func(i int) bool { return open[i].Due.After(now) })
		due, open = open[:i], open[i:]
	}
	// What people wrote during a usage limit's stop: not a gate's to drop,
	// but a gate's hold holds it, as the decisions.
	held, err := r.heldMessages(ctx)
	if err != nil {
		return nil, false, err
	}
	past := false // only what goes past a hold
	for _, g := range r.w.Gates {
		if len(threads) == 0 && len(decided) == 0 && len(due) == 0 && len(held) == 0 {
			break
		}
		var until time.Time
		var err error
		if threads, until, err = g.Admit(ctx, r.w.Scope, threads); err != nil {
			return nil, false, err
		}
		if !until.IsZero() {
			// Held: the turn ends wait for it, with what comes meanwhile.
			// The earliest hold is rechecked: a gate may have let some
			// through a longer hold that a later gate holds a shorter while.
			if r.later == nil || until.Before(r.until) {
				r.until = until
				r.hold()
			}
			if len(threads) == 0 {
				return nil, false, nil
			}
			past, decided, held = true, nil, nil
			due, open = nil, slices.Concat(due, open)
		}
	}
	if past && len(threads) == 0 {
		return nil, false, nil // a later gate dropped them; the held ones wait
	}
	var only []control.ThreadID
	if past {
		// Each is shown: what is over ThreadsMax waits for the next one.
		threads = threads[:min(len(threads), r.w.ThreadsMax)]
		stale = nil
		for _, t := range threads {
			only = append(only, t.Thread)
			if t.Stale {
				stale = append(stale, t.Thread)
			}
		}
	}
	// A marked reminder that was due when the last wake was given was kept
	// out of it (below). Unless a gate holds, it is given now, in a wake of
	// its own, and what came since waits for the next one: turn ends that
	// keep coming would otherwise keep it out of every wake (#3012). That
	// wake covers no event: the position stays where it is. A key of it
	// that is taken already, as by one whose launch was refused, is not
	// made again: the next wake is an ordinary one, and moves the position.
	alone, left := false, []control.ThreadID(nil)
	if clean, marked := markedReminders(due); !past && !r.woke.IsZero() &&
		slices.ContainsFunc(marked, func(d Reminder) bool { return !d.Due.After(r.woke) }) {
		var numbers []int64
		for _, d := range marked {
			numbers = append(numbers, d.Number)
		}
		key := ReminderKey(r.sv, r.pos, numbers...)
		if r.w.target != 0 {
			key += "~" + strconv.FormatInt(int64(r.w.target), 10)
		}
		_, taken, err := r.w.Core.SentTo(ctx, r.w.Scope, key)
		if err != nil {
			return nil, false, err
		}
		if !taken {
			alone = true
			for _, t := range threads {
				left = append(left, t.Thread)
			}
			threads, decided, held, stale = nil, nil, nil, nil
			due, open = marked, slices.Concat(clean, open)
		}
	}
	// The reminders a marked turn set are given in a wake of their own,
	// carrying their marks (design §7.1, "Text by others", rule 4): with
	// anything else to give, they stay open, due, for the next wake, and
	// this one lists them as open, by number and time.
	due, marked := markedReminders(due)
	if len(threads) == 0 && len(decided) == 0 && len(due) == 0 && len(held) == 0 {
		due = marked
	} else {
		open = slices.Concat(marked, open) // due before the others
	}
	if len(threads) == 0 && len(decided) == 0 && len(due) == 0 && len(held) == 0 {
		r.offered(stale) // dropped by a gate, as read
		return nil, false, r.advance(ctx, r.read)
	}
	// Each thread's output after what a digest gave this session of the
	// supervisor, up to the events this wake covers (#673).
	given, err := r.given(ctx)
	if err != nil {
		return nil, false, err
	}
	ends := make(map[control.ThreadID]uint64, len(threads))
	for _, t := range threads {
		ends[t.Thread] = t.Event.Pos
		if t.Event.Pos == 0 && t.Failure != nil {
			ends[t.Thread] = t.Failure.Pos
		}
	}
	text, err := DigestOf(threads, decided, func(id control.ThreadID) (control.ThreadDetail, error) {
		d, err := r.api.Thread(ctx, id, 0, 0)
		if err != nil {
			return d, err
		}
		d.Recent, err = r.output(ctx, id, given[id], r.read, r.w.OutputMax+utf8.UTFMax, ends[id])
		return d, err
	}, func(id control.ThreadID) bool {
		_, ok := given[id]
		return ok
	}, due, now, r.w.OutputMax, r.w.ThreadsMax)
	if err != nil {
		return nil, false, err
	}
	text = withHeld(text, held, now.Location())
	w := &wake{to: r.read, key: WakeKey(r.sv, r.read, only...), text: text, threads: threads, stale: stale, reminders: due, held: held,
		outside: heldOutside(held)}
	if alone {
		w.to, w.left = r.pos, left
	}
	if len(threads) == 0 && len(decided) == 0 && len(held) == 0 {
		w.outside = remindersOutside(due) // a clean one's carry none
		var numbers []int64
		for _, d := range due {
			numbers = append(numbers, d.Number)
		}
		w.key = ReminderKey(r.sv, w.to, numbers...)
	}
	if r.w.Files != nil {
		changes, err := r.w.Files.Changed(ctx, r.w.Scope, r.sv)
		if err != nil {
			return nil, false, err
		}
		if len(changes) > 0 {
			w.text += "\n" + fileChangesText(changes) + "\n"
			w.files = changes
		}
	}
	w.text += r.w.workContext(ctx, r.sv)
	w.text += OpenReminders(open, others)
	if r.w.Budget != nil {
		u, err := r.w.Budget.Used(ctx)
		if err != nil {
			return nil, false, err
		}
		// The budget is the scope's: so are the reminders it counts.
		w.text += r.w.Budget.Limits.Line(u, slices.Concat(open, others))
	}
	limits, err := r.api.Limits(ctx)
	if err != nil {
		return nil, false, err
	}
	if len(limits) > 0 {
		used, err := agentsUsed(ctx, r.w.Core, r.w.Scope, now.Add(-usedWithin))
		if err != nil {
			return nil, false, err
		}
		w.text += UsageWindows(limits, used, now)
	}
	if r.w.target != 0 {
		w.key += "~" + strconv.FormatInt(int64(r.w.target), 10)
	}
	return w, true, nil
}

// delivered stores the wake that was sent as given, and clears the marks
// it carries. A wake past a hold handled its own threads' turn
// ends only: the position stays before what a gate holds.
func (r *waking) delivered(ctx context.Context) error {
	return r.deliveredHeld(ctx, r.clearsHeld(ctx))
}

// deliveredHeld keeps the wake's existing advancement semantics while giving
// held human messages their successful or plugin-stopped disposition.
func (r *waking) deliveredHeld(ctx context.Context, held func(*store.Tx) error) error {
	w := r.sending
	clear, given := r.clears(ctx, w.key, w.to), r.clearsReminders(ctx, w.key)
	r.offered(w.stale)
	r.sending, r.held = nil, false
	r.woke = r.w.clock().Now()
	// A wake that gave marked reminders alone left the turn ends that
	// would have gone with it (prepare): the routine ones are held no
	// longer, and go with the next wake (holdRoutine).
	for _, id := range w.left {
		delete(r.routine, id)
	}
	only := WakeOnly(w.key)
	if only == nil {
		if err := r.advance(ctx, w.to, clear, given, held); err != nil {
			return err
		}
		if err := r.countHeld(ctx); err != nil {
			return err
		}
		return r.remind(ctx)
	}
	for _, id := range only {
		if e, ok := r.ended[id]; ok && e.Pos <= w.to {
			delete(r.ended, id)
			delete(r.routine, id)
		}
		if e, ok := r.before[id]; ok && e.Pos <= w.to {
			delete(r.before, id)
		}
	}
	upTo := func(tx *store.Tx) error {
		for _, id := range only {
			if r.w.target != 0 {
				if _, err := tx.ExecContext(ctx, `INSERT INTO supervisor_conversation_given (scope, home, thread, upto) VALUES (?, ?, ?, ?)
					ON CONFLICT (scope, home, thread) DO UPDATE SET upto = max(upto, excluded.upto)`, r.w.Scope, int64(r.w.target), int64(id), int64(w.to)); err != nil {
					return err
				}
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO supervisor_given (scope, thread, upto) VALUES (?, ?, ?)
				ON CONFLICT (scope, thread) DO UPDATE SET upto = max(upto, excluded.upto)`, r.w.Scope, int64(id), int64(w.to)); err != nil {
				return err
			}
		}
		return nil
	}
	if err := r.store(ctx, clear, given, upTo, held); err != nil {
		return err
	}
	if err := r.countHeld(ctx); err != nil {
		return err
	}
	return r.remind(ctx)
}

// turned names the user's files that a turn of one of the supervisor's
// threads wrote, at e, which ended it. What its session wrote after its last
// turn's end, as a call that an interrupted turn left running does, is named
// when the thread is closed, unless a turn's end came before.
func (r *waking) turned(ctx context.Context, e control.Event) error {
	kind, err := r.kind(ctx, e.Thread)
	if err != nil || !kind.Confined() {
		return err
	}
	if err := r.w.Files.Ended(ctx, r.w.Scope, e.Thread, e.Pos); err != nil {
		return err
	}
	return r.tellFiles(ctx)
}

// tellFiles posts the lines that name what the supervisor's turns that
// ended wrote, each line once: its key is the position of the turn's end and
// the names, so a daemon that died before it recorded them as posted posts
// nothing more, unless it found out since that the turn wrote another. A line
// not posted is an error, and it is tried again. Without a thread of the
// supervisor's own, only the turn's has one.
func (r *waking) tellFiles(ctx context.Context) error {
	turns, err := r.w.Files.Untold(ctx, r.w.Scope)
	if err != nil {
		return err
	}
	tell := func(id control.ThreadID, key, text string) error {
		if r.w.Tell == nil {
			r.w.Log.Info(text, "scope", r.w.Scope, "thread", int64(id))
			return nil
		}
		if err := r.w.Tell(ctx, id, key, text); err != nil {
			return fmt.Errorf("supervisor: the line naming the files a turn changed: %w", err)
		}
		return nil
	}
	for _, t := range turns {
		key := fmt.Sprintf("%s%d-%s", FilesKeyPrefix, t.Pos, strings.Join(t.Names, "+"))
		if err := tell(t.Thread, key, FilesNotice(t.Names)); err != nil {
			return err
		}
		if r.sv != 0 && r.sv != t.Thread {
			if err := tell(r.sv, key+filesOwnKey, FilesNoticeOf(t.Thread, t.Names)); err != nil {
				return err
			}
		}
		if err := r.hook("files told"); err != nil {
			return err
		}
		if err := r.w.Files.Named(ctx, r.w.Scope, t); err != nil {
			return err
		}
	}
	return nil
}

// given returns, for each worker thread that a wake given to the current
// session of the supervisor's thread named, the last position such a wake
// covered: its output up to there was given. It is read from the event
// log, the wakes' inputs and the keys of the turns they started, so a
// restart neither repeats nor leaves out output.
//
// Only a wake made for the session counts: one that covers the session's
// start, the thread's first event or the event that replaced the session
// before it. A new session, of a new thread or one that replaced a session
// that could not resume, has none: the wake it was first given, made for
// the session before (the old session's wake, or one stored for the
// thread a person closed), gave it no output it had not seen.
func (r *waking) given(ctx context.Context) (map[control.ThreadID]uint64, error) {
	db := r.w.Core.Store.DB
	var session sql.NullInt64
	if err := db.QueryRowContext(ctx, `SELECT max(id) FROM sessions WHERE thread_id = ?`, int64(r.sv)).Scan(&session); err != nil {
		return nil, fmt.Errorf("supervisor: the output given: %w", err)
	}
	out := map[control.ThreadID]uint64{}
	if !session.Valid {
		return out, nil
	}
	var start int64
	if err := db.QueryRowContext(ctx, `SELECT coalesce(
		(SELECT max(pos) FROM events WHERE thread_id = ? AND kind = 'session_replaced' AND json_extract(data, '$.new_session') = ?),
		(SELECT min(pos) FROM events WHERE thread_id = ?), 0)`, int64(r.sv), session.Int64, int64(r.sv)).Scan(&start); err != nil {
		return nil, fmt.Errorf("supervisor: the output given: %w", err)
	}
	// The session's wakes, by the turn each started: what it covers. The
	// session is the supervisor's, whatever conversation each wake ran in
	// (#676); but what a wake gave a conversation of its own whose turn
	// failed was kept nowhere, and is given again.
	covers := map[int64]uint64{}
	rows, err := db.QueryContext(ctx, `SELECT json_extract(data, '$.turn'), json_extract(data, '$.key') FROM events
		WHERE thread_id = ? AND kind = 'turn_started' AND pos >= ? AND json_extract(data, '$.session') = ?
		AND substr(json_extract(data, '$.key'), 1, ?) = ?
		AND json_extract(data, '$.turn') NOT IN (SELECT id FROM turns WHERE session_id = ? AND aside = 1 AND status = 'failure')`,
		int64(r.sv), start, session.Int64, len(WakeKeyPrefix), WakeKeyPrefix, session.Int64)
	if err != nil {
		return nil, fmt.Errorf("supervisor: the output given: %w", err)
	}
	for rows.Next() {
		var (
			turn int64
			key  sql.NullString
		)
		if err := rows.Scan(&turn, &key); err != nil {
			rows.Close()
			return nil, fmt.Errorf("supervisor: the output given: %w", err)
		}
		if !sameReader(key.String, r.w.target) {
			continue
		}
		if to, _, ok := ParseWakeKey(key.String); ok && to >= uint64(start) {
			covers[turn] = to
		}
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("supervisor: the output given: %w", err)
	}
	if len(covers) == 0 {
		return out, nil
	}
	// Their inputs, the digests: the threads each gave a paragraph to.
	rows, err = db.QueryContext(ctx, `SELECT json_extract(data, '$.turn'), json_extract(data, '$.text') FROM events
		WHERE thread_id = ? AND kind = 'input' AND pos >= ? AND json_extract(data, '$.session') = ?
		AND substr(json_extract(data, '$.text'), 1, 9) = 'hataori: '`, int64(r.sv), start, session.Int64)
	if err != nil {
		return nil, fmt.Errorf("supervisor: the output given: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			turn int64
			text sql.NullString
		)
		if err := rows.Scan(&turn, &text); err != nil {
			return nil, fmt.Errorf("supervisor: the output given: %w", err)
		}
		to, ok := covers[turn]
		if !ok {
			continue // not a wake's input
		}
		for _, id := range Named(text.String) {
			out[id] = max(out[id], to)
		}
	}
	return out, rows.Err()
}

// Named returns the threads a digest gives a paragraph to, in order: each
// paragraph starts, after a blank line, with "Thread N" and a colon or the
// end of the line. A title is one line in a digest (Digest).
func Named(digest string) []control.ThreadID {
	var out []control.ThreadID
	lines := strings.Split(digest, "\n")
	for i := 1; i < len(lines); i++ {
		rest, ok := strings.CutPrefix(lines[i], "Thread ")
		if !ok || lines[i-1] != "" {
			continue
		}
		if i+1 < len(lines) && strings.HasPrefix(lines[i+1], failedLine) {
			continue // it gives none of the thread's output
		}
		n, _, _ := strings.Cut(rest, ":")
		if id, err := strconv.ParseInt(n, 10, 64); err == nil && id > 0 {
			out = append(out, control.ThreadID(id))
		}
	}
	return out
}

// outputSep goes between two text events of a thread's output, as in the
// control API's recent output (ThreadDetail.Recent).
const outputSep = "\n\n"

// output returns thread id's text output after position from and up to
// to, its text events oldest first with outputSep between them, cut to its
// last max bytes at the start of a character. A completion that falls back
// after its home closed carries the output from before closure too. Each
// text belongs to its next completion's reader, so an accepted interrupt
// can move a running turn's output without moving earlier completed turns.
// Text beyond the folded completion keeps its own event-position attribution.
func (r *waking) output(ctx context.Context, id control.ThreadID, from, to uint64, max int, ended uint64) (string, error) {
	rows, err := r.w.Core.Store.DB.QueryContext(ctx, `WITH output AS (
		SELECT e.*, coalesce((SELECT min(done.pos) FROM events done
			WHERE done.thread_id = e.thread_id AND done.kind = 'turn_ended' AND done.pos > e.pos AND done.pos <= ?), e.pos) AS anchor
		FROM events e WHERE e.thread_id = ? AND e.kind = 'text' AND e.pos > ? AND e.pos <= ?)
		SELECT json_extract(data, '$.text') FROM output
		WHERE coalesce((SELECT CASE WHEN origin.kind = 'conversation' AND coalesce((SELECT CASE WHEN s.kind = 'session_replaced' THEN 'creating' ELSE json_extract(s.data, '$.to') END
				FROM events s WHERE s.thread_id = origin.id AND s.kind IN ('state', 'session_replaced') AND s.pos < output.anchor ORDER BY s.pos DESC LIMIT 1), '') NOT IN ('closed', 'removed', 'failed') THEN h.home ELSE 0 END
			FROM thread_homes h JOIN threads origin ON origin.id = h.home
			WHERE h.thread = output.thread_id AND h.after < output.anchor ORDER BY h.after DESC LIMIT 1), 0) = ?
		ORDER BY pos DESC`, int64(ended), int64(id), int64(from), int64(to), int64(r.w.target))
	if err != nil {
		return "", fmt.Errorf("supervisor: a thread's output: %w", err)
	}
	defer rows.Close()
	var parts []string
	n := 0
	for n < max && rows.Next() {
		var text sql.NullString
		if err := rows.Scan(&text); err != nil {
			return "", fmt.Errorf("supervisor: a thread's output: %w", err)
		}
		parts = append(parts, text.String)
		n += len(text.String) + len(outputSep)
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("supervisor: a thread's output: %w", err)
	}
	slices.Reverse(parts)
	out := strings.Join(parts, outputSep)
	if len(out) > max {
		i := len(out) - max
		for i < len(out) && !utf8.RuneStart(out[i]) {
			i++
		}
		out = out[i:]
	}
	return out, nil
}

// WakeFailedKeyPrefix starts the key of the line that tells a person a
// wake's conversation could not be started; the rest is the position of
// the state event.
const WakeFailedKeyPrefix = "hataori-wake-failed-"

// WakeFailed is the line that tells a person that a wake's conversation
// could not be started, for reason: the digest it was given is not read.
func WakeFailed(reason string) string {
	text := "A wake could not start its agent, so it was not read."
	if reason != "" {
		text += " Reason: " + reason + "."
	}
	return text
}

// notStarted tells a person, once, of a wake whose conversation could not
// be started: the thread's session goes asleep from creating (its own
// conversation is there to resume), and the wake's digest is lost to the
// supervisor, though not to the thread's log.
func (r *waking) notStarted(ctx context.Context, e control.Event) error {
	var d struct {
		From   string `json:"from"`
		To     string `json:"to"`
		Reason string `json:"reason"`
	}
	json.Unmarshal(e.Data, &d) // the store checked the event against its schema
	if d.From != string(control.Creating) || d.To != string(control.Asleep) {
		return nil
	}
	if r.w.Tell == nil {
		r.w.Log.Warn(WakeFailed(d.Reason), "scope", r.w.Scope, "thread", int64(e.Thread))
		return nil
	}
	return r.w.Tell(ctx, e.Thread, WakeFailedKeyPrefix+strconv.FormatUint(e.Pos, 10), WakeFailed(d.Reason))
}

// offered forgets the stale turn ends a wake offered to the gates: they
// woke the supervisor, or a gate dropped them.
func (r *waking) offered(ids []control.ThreadID) {
	for _, id := range ids {
		delete(r.stale, id)
	}
}

// holdStep is the longest a gate's hold waits on one timer: a timer does
// not count the time the host slept, the wall clock does.
const holdStep = time.Minute

// hold waits, a step at a time, for the end of the gate's hold, and
// reports whether it has not come yet by the wall clock.
func (r *waking) hold() bool {
	left := r.until.Sub(r.w.clock().Now())
	if left <= 0 {
		return false
	}
	r.later = r.w.clock().After(min(left, holdStep))
	return true
}

// Decides reports whether e is a person's decision of one of the
// supervisor's requests that wakes it: an approval_answered or a
// proposal_answered of one of the supervisor's threads of the scope (sv),
// its own thread or a conversation, which made the request.
func Decides(e control.Event, sv bool) bool {
	return sv && e.Thread != 0 && (e.Kind == ApprovalAnswered || e.Kind == ProposalAnswered)
}

// Fold folds e into ended, each thread's last turn end, and reports
// whether it did: only a turn_ended, of a thread that is not a
// supervisor's (own).
func Fold(ended map[control.ThreadID]control.Event, e control.Event, own bool) bool {
	if e.Kind != TurnEnded || e.Thread == 0 || own {
		return false
	}
	ended[e.Thread] = e
	return true
}

// DigestOf is the digest of threads, in their order, each read with
// thread: the first threadsMax of them, and every one that failed, each with its output cut to
// outputMax bytes, and a line counting the others; then the decisions of
// its requests, in their order; then the reminders due at now. The output
// is the thread's last, or, where since holds for the thread, what came since the last digest that
// gave it (Line.Since); since may be nil.
func DigestOf(threads []Ended, decided []control.Event, thread func(control.ThreadID) (control.ThreadDetail, error),
	since func(control.ThreadID) bool, due []Reminder, now time.Time, outputMax, threadsMax int) (string, error) {
	var lines []Line
	for i, t := range threads {
		if i >= threadsMax && t.Failure == nil {
			break // those that failed come first
		}
		d, err := thread(t.Thread)
		if err != nil {
			return "", err
		}
		l := Line{Thread: t.Thread, Title: d.Title}
		if t.Event.Kind == TurnEnded {
			l = LineOf(t.Event, d, outputMax)
		}
		if t.Failure != nil {
			l.Failed = failureOf(*t.Failure, outputMax)
		}
		l.Person = t.Person
		l.Stale = t.Stale
		l.Since = since != nil && since(t.Thread)
		lines = append(lines, l)
	}
	var ds []Decision
	for _, e := range decided {
		d := DecisionOf(e)
		if d.Proposal && d.Action == "start" && d.Outcome == "run" {
			t, err := thread(d.Target)
			d.Failed = err == nil && t.State == control.Failed
		}
		ds = append(ds, d)
	}
	return Digest(lines, len(threads)-len(lines), len(due), ds...) + DueReminders(due, now), nil
}

// advance stores to as handled, and forgets the turn ends and the
// decisions up to it.
func (r *waking) advance(ctx context.Context, to uint64, also ...func(*store.Tx) error) error {
	for id, e := range r.ended {
		if e.Pos <= to {
			delete(r.ended, id)
			delete(r.routine, id)
		}
	}
	for id, e := range r.before {
		if e.Pos <= to {
			delete(r.before, id)
		}
	}
	r.decided = slices.DeleteFunc(r.decided, func(e control.Event) bool { return e.Pos <= to })
	r.pos = max(r.pos, to)
	return r.store(ctx, also...)
}

// load reads the stored position and wake. A scope seen for the first time
// starts after the events already stored: what happened before its
// supervisor was named does not wake it.
func (r *waking) load(ctx context.Context) error {
	db := r.w.Core.Store.DB
	var (
		to         sql.NullInt64
		key, text  sql.NullString
		files      sql.NullString
		pos        int64
		scope      = r.w.Scope
		selectWake = `SELECT pos, send_to, send_key, send_text, send_files FROM supervisor_wakes WHERE scope = ?`
	)
	args := []any{scope}
	if r.w.target != 0 {
		if err := r.w.Core.Store.Update(ctx, func(tx *store.Tx) error {
			_, err := tx.ExecContext(ctx, `INSERT INTO supervisor_conversation_wakes (scope, thread, pos, since)
				SELECT scope, ?, max(since, coalesce((SELECT min(pos) FROM events WHERE thread_id = ? AND kind = 'thread_created'), 0)),
				max(since, coalesce((SELECT min(pos) FROM events WHERE thread_id = ? AND kind = 'thread_created'), 0))
				FROM supervisor_wakes WHERE scope = ? ON CONFLICT DO NOTHING`, int64(r.w.target), int64(r.w.target), int64(r.w.target), scope)
			return err
		}); err != nil {
			return err
		}
		selectWake = `SELECT pos, send_to, send_key, send_text, send_files FROM supervisor_conversation_wakes WHERE scope = ? AND thread = ?`
		args = append(args, int64(r.w.target))
	}
	err := db.QueryRowContext(ctx, selectWake, args...).Scan(&pos, &to, &key, &text, &files)
	if errors.Is(err, sql.ErrNoRows) && r.w.target == 0 {
		if err = Begin(ctx, r.w.Core, scope); err == nil {
			err = db.QueryRowContext(ctx, selectWake, scope).Scan(&pos, &to, &key, &text, &files)
		}
	}
	if err != nil {
		return fmt.Errorf("supervisor: the waker's position: %w", err)
	}
	r.pos = uint64(pos)
	if to.Valid {
		r.sending = &wake{to: uint64(to.Int64), key: key.String, text: text.String}
		if _, destination, ok := ParseWakeKey(key.String); ok && r.w.target != 0 && destination != 0 && destination != r.w.target {
			// A persisted retarget to own must survive a crash even if the home
			// reopens before the send. Its old accepted home key stays consumed.
			r.sending.fallback = true
		}
		if files.Valid && r.w.Files != nil {
			if err := json.Unmarshal([]byte(files.String), &r.sending.files); err != nil {
				return fmt.Errorf("supervisor: the wake being sent: %w", err)
			}
		}
		// The held messages it carries are stored with its key.
		var err error
		if r.sending.outside, err = r.carriedOutside(ctx, r.sending.key); err != nil {
			return err
		}
	}
	return nil
}

// Begin stores where the waker of scope starts reading, the first time it
// is asked: after the events already stored, so that what happened before
// the scope named its supervisor wakes nothing. A scope with a position
// keeps it. The daemon calls it for each such scope before it reconnects
// or recovers anything, so that every event it writes can wake the
// supervisor (#445).
func Begin(ctx context.Context, c *core.Core, scope string) error {
	err := c.Store.Update(ctx, func(tx *store.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO supervisor_wakes (scope, pos, since)
			SELECT ?, coalesce(max(pos), 0), coalesce(max(pos), 0) FROM events WHERE true ON CONFLICT (scope) DO NOTHING`, scope)
		return err
	})
	if err != nil {
		return fmt.Errorf("supervisor: the waker's position: %w", err)
	}
	return nil
}

// store writes the position and the wake being sent.
func (r *waking) store(ctx context.Context, also ...func(*store.Tx) error) error {
	var to, key, text, files any
	if s := r.sending; s != nil {
		to, key, text = int64(s.to), s.key, s.text
		if s.files != nil {
			b, _ := json.Marshal(s.files)
			files = string(b)
		}
	}
	err := r.w.Core.Store.Update(ctx, func(tx *store.Tx) error {
		query := `UPDATE supervisor_wakes SET pos = ?, send_to = ?, send_key = ?, send_text = ?, send_files = ? WHERE scope = ?`
		args := []any{int64(r.pos), to, key, text, files, r.w.Scope}
		if r.w.target != 0 {
			query = `UPDATE supervisor_conversation_wakes SET retired = 0, pos = ?, send_to = ?, send_key = ?, send_text = ?, send_files = ? WHERE scope = ? AND thread = ?`
			args = append(args, int64(r.w.target))
		}
		_, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return err
		}
		for _, f := range also {
			if err := f(tx); err != nil {
				return err
			}
		}
		// A cleared mark is needed only while its owning reader can replay it.
		if _, err := tx.ExecContext(ctx, `DELETE FROM supervisor_asked WHERE scope = ? AND woken <= CASE WHEN woken_home = 0
			THEN (SELECT pos FROM supervisor_wakes WHERE scope = supervisor_asked.scope)
			ELSE (SELECT pos FROM supervisor_conversation_wakes WHERE scope = supervisor_asked.scope AND thread = woken_home) END`, r.w.Scope); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM supervisor_given WHERE scope = ? AND upto <= (SELECT pos FROM supervisor_wakes WHERE scope = ?)`, r.w.Scope, r.w.Scope); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM supervisor_conversation_given WHERE scope = ? AND upto <=
			(SELECT pos FROM supervisor_conversation_wakes WHERE scope = supervisor_conversation_given.scope AND thread = home)`, r.w.Scope)
		return err
	})
	if err != nil {
		return fmt.Errorf("supervisor: storing the waker's position: %w", err)
	}
	return nil
}

// Line is one thread of a digest.
type Line struct {
	Thread     control.ThreadID
	Title      string
	Outcome    string // as turn_ended says: completion, blocked or failure
	Reason     string // for a failure
	Background int
	Last       string // the end of its output, at most the cap
	Cut        int    // the cap, when Last was cut to it; 0 when not
	// Stale: the thread started no turn for BackgroundWait after this
	// turn end, whose background tasks have not come back (#672).
	Stale bool
	// Failed: its session could not start (#681), after the turn end the
	// line has, or with none (Outcome is empty). Person asked for the
	// thread, and waits.
	Failed *Failure
	Person string
	// Since: Last is the output since the last digest that gave the
	// thread's output to this session of the supervisor, not its last
	// output (#673).
	Since bool
	// Open are the thread's requests still open as the digest is made,
	// after a turn that completed: a non-blocking question ends its turn
	// completed, and the worker still waits for its answer (#1987).
	Open []Open
}

// Open is a request a thread waits on after its turn completed.
type Open struct {
	Approval bool
	Text     string // what it asks, at most the cap
	Cut      int    // the cap, when Text was cut to it; 0 when not
}

// Failure is why a thread's session could not start.
type Failure struct {
	Reason string // on one line, at most reasonMax bytes
	Shown  string // what the state event has for a person to read
	Cut    int    // the cap, when Shown was cut to it; 0 when not
}

// reasonMax is the most of a failure's reason that a digest has, in bytes:
// an error's text, which may be another program's.
const reasonMax = 500

// failureOf is the failure of e, a failed start, what it showed cut to max
// bytes.
func failureOf(e control.Event, max int) *Failure {
	var d struct {
		Reason string `json:"reason"`
		Detail string `json:"detail"`
	}
	json.Unmarshal(e.Data, &d) // the store checked the event against its schema
	var f Failure
	f.Reason, _ = tail(strings.Join(strings.Fields(noteLines.Replace(d.Reason)), " "), reasonMax)
	f.Shown, f.Cut = tail(strings.TrimRight(noteLines.Replace(d.Detail), "\n"), max)
	return &f
}

// tail cuts s to its last max bytes, at the start of a character, and
// returns max when it did, else 0.
func tail(s string, max int) (string, int) {
	if len(s) <= max {
		return s, 0
	}
	cut := len(s) - max
	for cut < len(s) && !utf8.RuneStart(s[cut]) {
		cut++
	}
	return s[cut:], max
}

// failedLine starts the second line of the paragraph of a thread that
// failed, with no turn end to give.
const failedLine = "Failed: "

// failed writes the lines of a thread that failed to start.
func (l Line) failed(b *strings.Builder) {
	if l.Outcome != "" {
		b.WriteString("Then it failed: it could not start again")
	} else {
		b.WriteString(failedLine + "it could not start")
	}
	if l.Failed.Reason != "" {
		fmt.Fprintf(b, " (%s)", l.Failed.Reason)
	}
	b.WriteString(", so no turn ran.\n")
	if l.Failed.Shown != "" {
		if l.Failed.Cut > 0 {
			fmt.Fprintf(b, "What it showed, cut to its last %d bytes:\n", l.Failed.Cut)
		} else {
			b.WriteString("What it showed:\n")
		}
		for _, line := range strings.Split(l.Failed.Shown, "\n") {
			b.WriteString(strings.TrimRight("> "+line, " ") + "\n")
		}
	}
	if l.Person != "" {
		fmt.Fprintf(b, "Asked for by %s, who waits for an answer: tell @%s what failed, and what you do instead.\n", l.Person, l.Person)
	}
}

// waits writes, after "completed", that the thread waits for an answer to
// its open requests; nothing when it has none.
func (l Line) waits(b *strings.Builder) {
	switch {
	case len(l.Open) > 1:
		fmt.Fprintf(b, ", but it waits for answers to %d open requests", len(l.Open))
	case len(l.Open) == 1 && l.Open[0].Approval:
		b.WriteString(", but it waits for an answer to an open request for approval")
	case len(l.Open) == 1:
		b.WriteString(", but it waits for an answer to an open question")
	}
}

// write writes the lines of an open request: what it asks, quoted as a
// thread's output is.
func (o Open) write(b *strings.Builder) {
	what := "Open question"
	if o.Approval {
		what = "Open request for approval"
	}
	switch {
	case o.Text == "":
		fmt.Fprintf(b, "%s: no text.\n", what)
		return
	case o.Cut > 0:
		fmt.Fprintf(b, "%s, cut to its last %d bytes:\n", what, o.Cut)
	default:
		fmt.Fprintf(b, "%s:\n", what)
	}
	for _, line := range strings.Split(o.Text, "\n") {
		b.WriteString(strings.TrimRight("> "+line, " ") + "\n")
	}
}

// LineOf is the digest line of a thread whose last turn end is e, from
// the thread as read: its last output is cut to max bytes, at a character.
func LineOf(e control.Event, d control.ThreadDetail, max int) Line {
	var end struct {
		Outcome    string `json:"outcome"`
		Reason     string `json:"reason"`
		Background int    `json:"background"`
	}
	json.Unmarshal(e.Data, &end) // the store checked the event against its schema
	l := Line{Thread: e.Thread, Title: d.Title, Outcome: end.Outcome, Reason: end.Reason, Background: end.Background}
	l.Last, l.Cut = tail(strings.TrimRight(d.Recent, "\n"), max)
	if l.Outcome == "completion" {
		for _, r := range d.Requests {
			o := Open{Approval: r.Kind == control.Approval}
			o.Text, o.Cut = tail(strings.TrimRight(noteLines.Replace(r.Text), "\n"), max)
			l.Open = append(l.Open, o)
		}
	}
	return l
}

// Decision is a person's decision of one of the supervisor's requests: an
// interrupt request, or a proposal.
type Decision struct {
	Proposal bool             // a proposal's; else an interrupt request's
	Number   int64            // the proposal's number
	Action   string           // the proposal's: send or start
	Target   control.ThreadID // the thread it was for; a start's once it ran
	Outcome  string           // as its event says
	Reason   string           // why an approved proposal could not run
	By       string           // the person who decided it
	Failed   bool             // the thread an approved start made has failed (#681)
}

// DecisionOf is the decision of e, an approval_answered or a
// proposal_answered event.
func DecisionOf(e control.Event) Decision {
	var d struct {
		Number    int64            `json:"number"`
		Action    string           `json:"action"`
		Target    control.ThreadID `json:"target"`
		Outcome   string           `json:"outcome"`
		Reason    string           `json:"reason"`
		Principal string           `json:"principal"`
	}
	json.Unmarshal(e.Data, &d) // the store checked the event against its schema
	return Decision{Proposal: e.Kind == ProposalAnswered, Number: d.Number, Action: d.Action, Target: d.Target,
		Outcome: d.Outcome, Reason: d.Reason, By: cmp.Or(d.Principal, "someone")}
}

// line is the decision as one line of a digest.
func (d Decision) line() string {
	if !d.Proposal {
		what := fmt.Sprintf("Your request to interrupt thread %d", d.Target)
		switch d.Outcome {
		case "interrupted":
			return fmt.Sprintf("%s: approved by %s; its turn was interrupted, and it got your reason.", what, d.By)
		case "ended":
			return fmt.Sprintf("%s: approved by %s, but its turn had already ended; nothing was interrupted.", what, d.By)
		case "not_interrupted":
			return fmt.Sprintf("%s: approved by %s, but its window did not take the interrupt; your reason was accepted and waits for the turn to end.", what, d.By)
		case "refused":
			return fmt.Sprintf("%s: refused by %s; nothing was interrupted.", what, d.By)
		}
		return fmt.Sprintf("%s: %s, by %s.", what, d.Outcome, d.By)
	}
	what := fmt.Sprintf("Your proposal %d, to start a thread", d.Number)
	not := "not started"
	if d.Action == "send" {
		what, not = fmt.Sprintf("Your proposal %d, to send to thread %d", d.Number, d.Target), "not sent"
	}
	switch d.Outcome {
	case "run":
		if d.Action == "send" {
			return fmt.Sprintf("%s: approved by %s, and sent.", what, d.By)
		}
		if d.Failed {
			return fmt.Sprintf("%s: approved by %s, but thread %d, which it made, has failed.", what, d.By, d.Target)
		}
		return fmt.Sprintf("%s: approved by %s; it started thread %d.", what, d.By, d.Target)
	case "refused":
		return fmt.Sprintf("%s: refused by %s; %s.", what, d.By, not)
	case "busy":
		return fmt.Sprintf("%s: approved by %s, but %s: the thread was running a turn or waiting on a question.", what, d.By, not)
	case "ended":
		return fmt.Sprintf("%s: approved by %s, but %s: the question it answered was no longer open.", what, d.By, not)
	case "closed":
		return fmt.Sprintf("%s: approved by %s, but %s: the thread is closed.", what, d.By, not)
	case "failed":
		return fmt.Sprintf("%s: approved by %s, but %s: %s.", what, d.By, not, cmp.Or(d.Reason, "it failed"))
	}
	return fmt.Sprintf("%s: %s, by %s.", what, d.Outcome, d.By)
}

// oneLine puts a title on one line.
var oneLine = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")

// Digest is the message that wakes a supervisor: one paragraph per thread,
// by number, and a line counting more threads that it does not show; then
// one line per decision of its requests. Its first line counts them, and
// the due reminders (DueReminders).
func Digest(lines []Line, more, due int, decided ...Decision) string {
	var b strings.Builder
	n, failed := more, 0
	for _, l := range lines {
		if l.Failed != nil {
			failed++
		}
		if l.Failed == nil || l.Outcome != "" {
			n++
		}
	}
	var asked string
	switch len(decided) {
	case 0:
	case 1:
		asked = "1 of your requests was decided"
	default:
		asked = fmt.Sprintf("%d of your requests were decided", len(decided))
	}
	var what []string
	switch {
	case failed == 1:
		what = append(what, "a thread you started failed")
	case failed > 1:
		what = append(what, fmt.Sprintf("%d threads you started failed", failed))
	}
	switch {
	case n == 1:
		what = append(what, "a turn ended in 1 thread of this channel")
	case n > 1:
		what = append(what, fmt.Sprintf("turns ended in %d threads of this channel", n))
	}
	if asked != "" {
		what = append(what, asked)
	}
	switch {
	case due == 1:
		what = append(what, "1 reminder of yours came due")
	case due > 1:
		what = append(what, fmt.Sprintf("%d reminders of yours came due", due))
	}
	first := strings.Join(what, ", and ")
	if n := len(what); n > 2 {
		first = strings.Join(what[:n-1], ", ") + ", and " + what[n-1]
	}
	fmt.Fprintf(&b, "hataori: %s.\n", first)
	for _, l := range lines {
		fmt.Fprintf(&b, "\nThread %d", l.Thread)
		if l.Title != "" {
			// One line: a title's own line breaks would read as the
			// digest's lines (Named, staleIn).
			fmt.Fprintf(&b, ": %s", oneLine.Replace(l.Title))
		}
		b.WriteString("\n")
		if l.Failed != nil && l.Outcome == "" {
			l.failed(&b)
			continue
		}
		b.WriteString("Ended: ")
		switch l.Outcome {
		case "completion":
			b.WriteString("completed")
			l.waits(&b)
		case "blocked":
			b.WriteString("blocked on a question")
		case "failure":
			b.WriteString("failed")
			if l.Reason != "" {
				fmt.Fprintf(&b, " (%s)", l.Reason)
			}
		default:
			b.WriteString(l.Outcome)
		}
		fmt.Fprintf(&b, ". Background tasks: %d.\n", l.Background)
		if l.Stale {
			b.WriteString(staleLine + "\n")
		}
		switch {
		case l.Since && l.Last == "":
			b.WriteString("No output since the last digest.\n")
		case l.Since && l.Cut > 0:
			fmt.Fprintf(&b, "Output since the last digest, cut to its last %d bytes:\n", l.Cut)
		case l.Since:
			b.WriteString("Output since the last digest:\n")
		case l.Last == "":
			b.WriteString("Last output: none.\n")
		case l.Cut > 0:
			fmt.Fprintf(&b, "Last output, cut to its last %d bytes:\n", l.Cut)
		default:
			b.WriteString("Last output:\n")
		}
		if l.Last != "" {
			for _, line := range strings.Split(l.Last, "\n") {
				b.WriteString(strings.TrimRight("> "+line, " ") + "\n")
			}
		}
		for _, o := range l.Open {
			o.write(&b)
		}
		if l.Failed != nil {
			l.failed(&b)
		}
	}
	switch {
	case more == 1:
		b.WriteString("\nAnd 1 more thread; list_threads and read_thread show it.\n")
	case more > 1:
		fmt.Fprintf(&b, "\nAnd %d more threads; list_threads and read_thread show them.\n", more)
	}
	if len(decided) > 0 {
		b.WriteString("\nDecided by a person:\n")
		for _, d := range decided {
			b.WriteString(d.line() + "\n")
		}
	}
	return b.String()
}

// reopened reports whether e, a state event, is a reopen's.
func reopened(e control.Event) bool {
	var d struct{ Reason string }
	return json.Unmarshal(e.Data, &d) == nil && d.Reason == "reopen"
}
