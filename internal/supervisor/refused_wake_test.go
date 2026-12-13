package supervisor

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
)

// refusingRunner refuses Resume while refuse is set, as a runner does when
// the agent a session was made with can no longer be launched (#2233).
type refusingRunner struct {
	core.Runner
	refuse  bool
	resumed []core.FirstInput
}

func (r *refusingRunner) Resume(_ context.Context, _ int64, f core.FirstInput) error {
	r.resumed = append(r.resumed, f)
	if r.refuse {
		return errors.New("confined launch refused")
	}
	return nil
}

// refusedWake is the waker of scope c1, as the daemon runs it, whose
// supervisor's thread own sleeps, with a worker's turn end at 10 read and
// folded, on a core whose runner is run. It logs to the buffer returned.
func refusedWake(t *testing.T, run *refusingRunner) (*waking, *core.Core, *bytes.Buffer) {
	t.Helper()
	c := remindStore(t)
	beside(t, c, control.Asleep, "", "")
	exec(t, c, `INSERT INTO sessions (id, thread_id, agent, state, spec, created_at, updated_at) VALUES (1, 5, 'fake', 'asleep', '{}', 0, 0)`,
		`INSERT INTO supervisor_wakes (scope, pos) VALUES ('c1', 0)`,
		`INSERT INTO events (pos, scope, thread, thread_id, time, kind, data) VALUES (10, 'c1', '', 2, 0, 'turn_ended', '{"outcome":"completion","session":3,"turn":7}')`)
	var log bytes.Buffer
	c.Log = slog.New(slog.NewTextHandler(&log, nil))
	c.Machine = &session.Machine{Store: c.Store}
	c.Runner = run
	c.Agent = "fake"
	c.People = people.New(nil, "owner", nil)
	c.Scopes = map[string]core.Scope{"c1": {Enabled: true}}
	w := &Waker{Core: c, Scope: "c1", Owner: "owner", Log: c.Log, Clock: limitClock{at(besideNow)},
		Sleep: func(context.Context, control.ThreadID) (bool, bool, error) { return true, false, nil }}
	return wakingOf(w, 10), c, &log
}

// wakingOf is a run of w as Waker.run starts it, with a worker's turn end
// at end read and folded.
func wakingOf(w *Waker, end uint64) *waking {
	r := newWaking(w)
	r.api = w.Core.AsFresh(control.Caller{Principal: w.Owner, Scopes: []string{w.Scope}, May: control.OpRead | control.OpSend, NoAnswer: true})
	r.ended[worker] = turnEnd(end, worker)
	r.read = end
	return r
}

func woken(log *bytes.Buffer) int {
	return strings.Count(log.String(), `msg="supervisor woken"`)
}

func wakePos(t *testing.T, c *core.Core) uint64 {
	t.Helper()
	var pos uint64
	if err := c.Store.DB.QueryRow(`SELECT pos FROM supervisor_wakes WHERE scope = 'c1'`).Scan(&pos); err != nil {
		t.Fatal(err)
	}
	return pos
}

// A wake whose resume the supervisor's thread refuses is never logged as
// woken: not when it is refused, not when it is tried again, where the core
// only ignores its key as a repeat, and not after a restart (#2234).
func TestRefusedWakeIsNotWoken(t *testing.T) {
	ctx := context.Background()
	run := &refusingRunner{refuse: true}
	r, c, log := refusedWake(t, run)
	for i := range 3 {
		if err := r.attempt(ctx); err != nil {
			t.Fatal(err)
		}
		if n := woken(log); n != 0 {
			t.Fatalf("attempt %d: %d lines say the supervisor was woken; its resume was refused:\n%s", i, n, log)
		}
	}
	if len(run.resumed) != 1 {
		t.Fatalf("%d resumes, want 1", len(run.resumed))
	}
	if !strings.Contains(log.String(), `level=ERROR msg="supervisor not woken: its thread refused the wake's launch`) {
		t.Fatalf("the refused wake is not logged as an error:\n%s", log)
	}
	// A wake stored by a run that ended before it knew of the refusal.
	key := WakeKey(own, 10)
	exec(t, c, `UPDATE supervisor_wakes SET send_to = 10, send_key = '`+key+`', send_text = 'stored' WHERE scope = 'c1'`)
	again := wakingOf(r.w, 10)
	if err := again.load(ctx); err != nil {
		t.Fatal(err)
	}
	if again.sending == nil || again.sending.key != key {
		t.Fatalf("the stored wake was not loaded: %+v", again.sending)
	}
	if err := again.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	if n := woken(log); n != 0 {
		t.Fatalf("after a restart, %d lines say the supervisor was woken:\n%s", n, log)
	}
	if len(run.resumed) != 1 {
		t.Fatalf("%d resumes, want 1: the key was taken", len(run.resumed))
	}
}

// The events of a refused wake are not stored as given, and the next wake,
// made once something new comes, carries them under a key of its own.
func TestRefusedWakeIsCarriedIntoTheNext(t *testing.T) {
	ctx := context.Background()
	run := &refusingRunner{refuse: true}
	r, c, log := refusedWake(t, run)
	for range 2 {
		if err := r.attempt(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if pos := wakePos(t, c); pos != 0 {
		t.Fatalf("the refused wake's events are stored as given, up to %d", pos)
	}
	if _, ok := r.ended[worker]; !ok || r.sending != nil {
		t.Fatalf("the refused wake's turn end is not kept for the next wake: ended %v, sending %+v", r.ended, r.sending)
	}
	// Another thread's turn end comes; this time the launch is not refused.
	run.refuse = false
	exec(t, c, `INSERT INTO threads (id, scope, key, started_by, state, confined, kind, workspace, created_at, updated_at)
		VALUES (3, 'c1', 'k3', 'p', 'idle', 0, 'ordinary', '/root/3', 0, 0)`,
		`INSERT INTO events (pos, scope, thread, thread_id, time, kind, data) VALUES (20, 'c1', '', 3, 0, 'turn_ended', '{"outcome":"completion","session":4,"turn":1}')`)
	r.ended[3] = turnEnd(20, 3)
	r.read = 20
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	if len(run.resumed) != 2 {
		t.Fatalf("%d resumes, want 2", len(run.resumed))
	}
	next := run.resumed[1]
	if next.Key != WakeKey(own, 20) {
		t.Fatalf("the next wake's key is %q, want %q", next.Key, WakeKey(own, 20))
	}
	if !strings.Contains(next.Text, "2 threads") {
		t.Fatalf("the next wake does not carry the refused one's turn end:\n%s", next.Text)
	}
	if n := woken(log); n != 1 {
		t.Fatalf("%d lines say the supervisor was woken, want 1:\n%s", n, log)
	}
	if pos := wakePos(t, c); pos != 20 {
		t.Fatalf("the given wake is stored up to %d, want 20", pos)
	}
}

// A wake that is accepted and resumed is logged as woken once, also when a
// run that ended before it stored the wake as given sends it again, which
// the core ignores as a repeat.
func TestAcceptedWakeIsWokenOnce(t *testing.T) {
	ctx := context.Background()
	run := &refusingRunner{}
	r, c, log := refusedWake(t, run)
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	if n := woken(log); n != 1 || len(run.resumed) != 1 || wakePos(t, c) != 10 {
		t.Fatalf("%d lines say the supervisor was woken, %d resumes, stored up to %d; want 1, 1, 10:\n%s", n, len(run.resumed), wakePos(t, c), log)
	}

	run, log2 := &refusingRunner{}, new(bytes.Buffer)
	r, c, log = refusedWake(t, run)
	r.w.Hook = func(step string) error {
		if step == "sent" {
			return errors.New("the run ends here")
		}
		return nil
	}
	if err := r.attempt(ctx); err == nil {
		t.Fatal("the hook did not end the run")
	}
	// Its agent starts and runs the wake's turn.
	key := WakeKey(own, 10)
	for _, in := range []session.Input{
		{Kind: session.AgentEvent, Agent: agent.Event{Seq: 1, Kind: agent.SessionReady, SessionID: "session-1"}},
		{Kind: session.Send, Principal: "owner", Key: key, Text: "wake"},
		{Kind: session.AgentEvent, Agent: agent.Event{Seq: 2, Kind: agent.TurnEnded, Status: agent.Completed}},
	} {
		if err := c.Machine.Apply(ctx, 1, in); err != nil {
			t.Fatal(err)
		}
	}
	again := wakingOf(&Waker{Core: c, Scope: "c1", Owner: "owner", Log: slog.New(slog.NewTextHandler(log2, nil)), Clock: r.w.Clock, Sleep: r.w.Sleep}, 10)
	if err := again.load(ctx); err != nil {
		t.Fatal(err)
	}
	if err := again.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	if n := woken(log) + woken(log2); n != 1 || len(run.resumed) != 1 || wakePos(t, c) != 10 {
		t.Fatalf("repeated: %d lines say the supervisor was woken, %d resumes, stored up to %d; want 1, 1, 10:\n%s%s", n, len(run.resumed), wakePos(t, c), log, log2)
	}

	// The run ends once its agent came up but before the runner handed the
	// first input over: the session is idle and still holds the wake's key.
	run, log2 = &refusingRunner{}, new(bytes.Buffer)
	r, c, log = refusedWake(t, run)
	r.w.Hook = func(step string) error {
		if step == "sent" {
			return errors.New("the run ends here")
		}
		return nil
	}
	if err := r.attempt(ctx); err == nil {
		t.Fatal("the hook did not end the run")
	}
	if err := c.Machine.Apply(ctx, 1, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 1, Kind: agent.SessionReady, SessionID: "session-1"}}); err != nil {
		t.Fatal(err)
	}
	var state, first string
	if err := c.Store.DB.QueryRow(`SELECT state, first_input FROM sessions WHERE id = 1`).Scan(&state, &first); err != nil {
		t.Fatal(err)
	}
	if state != "idle" || !strings.Contains(first, key) {
		t.Fatalf("session is %s with first input %q; want idle holding %s", state, first, key)
	}
	again = wakingOf(&Waker{Core: c, Scope: "c1", Owner: "owner", Log: slog.New(slog.NewTextHandler(log2, nil)), Clock: r.w.Clock, Sleep: r.w.Sleep}, 10)
	if err := again.load(ctx); err != nil {
		t.Fatal(err)
	}
	if err := again.attempt(ctx); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(log2.String(), "level=ERROR") || woken(log2) != 1 || len(run.resumed) != 1 || wakePos(t, c) != 10 {
		t.Fatalf("launched, not yet handed over: %d lines say the supervisor was woken, %d resumes, stored up to %d; want 1, 1, 10, no error:\n%s%s", woken(log2), len(run.resumed), wakePos(t, c), log, log2)
	}
}
