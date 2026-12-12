package core

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/handoff"
	"github.com/yousan/hataori/internal/store"
)

// fallbackFixture is a switch fixture whose scope "s" moves its worker
// threads to the agent fallback, and a mover for it whose Facts gives a
// branch, a head commit and a pull request.
func fallbackFixture(t *testing.T, fallback string) (*fixture, *WorkerFallbacks, *[]FallbackThread) {
	t.Helper()
	f := switchFixture(t)
	s := f.core.Scopes["s"]
	if fallback != "" {
		s.Fallback = &ScopeFallback{Agent: fallback}
	}
	f.core.Scopes["s"] = s
	var (
		mu    sync.Mutex
		asked []FallbackThread
	)
	w := &WorkerFallbacks{Core: f.core, Log: f.core.Log, Retry: 10 * time.Millisecond,
		Facts: func(_ context.Context, th FallbackThread) handoff.Facts {
			mu.Lock()
			defer mu.Unlock()
			asked = append(asked, th)
			return handoff.Facts{Branch: "issue-7", Head: "0123abcd", PullRequest: "#42", PRState: "open"}
		}}
	return f, w, &asked
}

// limited starts a thread with the order, which completes one turn with a
// final reply, and then fails a second turn, for the input, with the
// usage limit. Its inputs are reported. It returns the thread and its
// session.
func (f *fixture) limited(t *testing.T, key, order, input string) (control.ThreadID, int64) {
	t.Helper()
	return f.limitedBy(t, f.owner, key, order, input)
}

// limitedBy is limited for a thread that api starts and sends to.
func (f *fixture) limitedBy(t *testing.T, api control.API, key, order, input string) (control.ThreadID, int64) {
	t.Helper()
	ctx := context.Background()
	id, err := api.Start(ctx, control.StartRequest{Key: key, Scope: "s", Thread: key, Input: control.Input{Text: order}})
	if err != nil {
		t.Fatal(err)
	}
	sid, _, err := f.core.current(ctx, f.core.Store.DB, id)
	if err != nil {
		t.Fatal(err)
	}
	f.agentEvent(t, sid, 1, agent.Event{Kind: agent.SessionReady})
	// The order's input event, as the runner writes it (fixture.running).
	if err := api.Send(ctx, id, key+"-first", control.Input{Text: order}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnStarted})
	f.agentEvent(t, sid, 3, agent.Event{Kind: agent.Text, Text: "first part done", Final: true})
	f.agentEvent(t, sid, 4, agent.Event{Kind: agent.TurnEnded})
	f.reported(t, sid)
	f.limitBy(t, api, id, sid, 5, key+"-2", input)
	return id, sid
}

// limit sends input to thread id, whose session sid is idle, and fails the
// turn it starts with the usage limit, from agent event seq on.
func (f *fixture) limit(t *testing.T, id control.ThreadID, sid int64, seq uint64, key, input string) {
	t.Helper()
	f.limitBy(t, f.owner, id, sid, seq, key, input)
}

// limitBy is limit for a send of api.
func (f *fixture) limitBy(t *testing.T, api control.API, id control.ThreadID, sid int64, seq uint64, key, input string) {
	t.Helper()
	if err := api.Send(context.Background(), id, key, control.Input{Text: input}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	f.agentEvent(t, sid, seq, agent.Event{Kind: agent.TurnStarted})
	f.agentEvent(t, sid, seq+1, agent.Event{Kind: agent.TurnEnded, Status: agent.Failed, Reason: agent.Limit})
	f.reported(t, sid)
}

// sessionsOf counts the thread's sessions.
func (f *fixture) sessionsOf(t *testing.T, id control.ThreadID) int {
	t.Helper()
	var n int
	if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM sessions WHERE thread_id = ?`, int64(id)).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// runFallbacks runs w until the test ends.
func runFallbacks(t *testing.T, w *WorkerFallbacks) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); w.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
}

// waitMoved waits until thread id has n session_replaced events.
func (f *fixture) waitMoved(t *testing.T, id control.ThreadID, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for len(f.eventsOf(t, id, "session_replaced")) < n {
		if time.Now().After(deadline) {
			t.Fatalf("thread %d did not move; log:\n%s", id, f.log)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// checkMoved checks that thread id moved from session old to a new session
// on agent other, in its workspace, whose first input is the handoff with
// the order, the failed input, the branch, its head commit and the pull
// request, and that the move is recorded for the thread.
func (f *fixture) checkMoved(t *testing.T, id control.ThreadID, old int64, order, input string) int64 {
	t.Helper()
	ev := f.eventsOf(t, id, "session_replaced")
	if len(ev) != 1 {
		t.Fatalf("session_replaced events: %v", ev)
	}
	sid := int64(ev[0]["new_session"].(float64))
	if ev[0]["session"] != float64(old) || ev[0]["reason"] != ReasonAgentSwitched || ev[0]["agent"] != "other" {
		t.Fatalf("session_replaced: %v", ev[0])
	}
	th, ag, _, fi := f.sessionOf(t, sid)
	if th != id || ag != "other" {
		t.Fatalf("new session: thread %d agent %q", th, ag)
	}
	ws := f.workspaceOf(t, id)
	if !strings.Contains(fi, `"dir":"`+ws+`"`) {
		t.Fatalf("new session's first input is not in the workspace %q: %s", ws, fi)
	}
	for _, want := range []string{"Original order:\\n" + order, "Last input, not answered:\\n" + input,
		"Branch: issue-7", "Head commit: 0123abcd", "Pull request: #42 (open)", "first part done"} {
		if !strings.Contains(fi, want) {
			t.Fatalf("new session's first input lacks %q: %s", want, fi)
		}
	}
	moved, ok, err := WorkerFallbackMove(context.Background(), f.core.Store.DB, "s", id)
	if err != nil || !ok || moved != sid {
		t.Fatalf("WorkerFallbackMove = %d, %v, %v; want %d", moved, ok, err, sid)
	}
	return sid
}

// A worker turn that fails with the usage limit moves the thread to the
// scope's fallback agent, in a new session in the same workspace whose first
// input is the handoff; a later limit failure on the fallback moves nothing
// and records nothing again.
func TestWorkerFallbackMovesAThreadOnALimitFailure(t *testing.T) {
	f, w, asked := fallbackFixture(t, "other")
	runFallbacks(t, w)
	id, old := f.limited(t, "t", "fix the parser", "now add the tests")
	f.waitMoved(t, id, 1)
	sid := f.checkMoved(t, id, old, "fix the parser", "now add the tests")
	if len(*asked) == 0 || (*asked)[0] != (FallbackThread{ID: id, Scope: "s", Machine: store.LocalMachine, Dir: f.workspaceOf(t, id), Repo: (*asked)[0].Repo}) {
		t.Fatalf("Facts asked about %+v", *asked)
	}

	// The fallback's session runs, and its own turn fails for the limit.
	f.agentEvent(t, sid, 1, agent.Event{Kind: agent.SessionReady})
	f.limit(t, id, sid, 2, "t-3", "and again")
	before := f.rows(t)
	busy := map[control.ThreadID]bool{}
	if err := w.consider(context.Background(), id, time.Time{}, busy); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond) // the running mover's retries too
	if after := f.rows(t); after != before || len(busy) != 0 || f.sessionsOf(t, id) != 2 {
		t.Fatalf("a limit failure on the fallback changed:\n%s\nto:\n%s", before, after)
	}
}

// A thread whose turn failed for the limit before the mover ran, as before
// a restart, moves when it starts; a thread that is not idle yet is tried
// again until it is.
func TestWorkerFallbackMovesOnStartAndWhenIdle(t *testing.T) {
	f, w, _ := fallbackFixture(t, "other")
	id, old := f.limited(t, "t", "fix the parser", "now add the tests")
	// Input no turn has reported keeps the thread busy.
	if _, err := f.core.Store.DB.Exec(`INSERT INTO pending_inputs (session_id, data) VALUES (?, '{}')`, old); err != nil {
		t.Fatal(err)
	}
	runFallbacks(t, w)
	time.Sleep(50 * time.Millisecond)
	if n := len(f.eventsOf(t, id, "session_replaced")); n != 0 {
		t.Fatalf("a busy thread moved")
	}
	f.reported(t, old)
	f.waitMoved(t, id, 1)
	f.checkMoved(t, id, old, "fix the parser", "now add the tests")
}

// A thread whose turn failed for the limit long before the mover started,
// as before the fallback was configured, does not move when it starts.
func TestWorkerFallbackLeavesAnOldLimitFailure(t *testing.T) {
	f, w, asked := fallbackFixture(t, "other")
	id, _ := f.limited(t, "t", "fix the parser", "now add the tests")
	old := time.Now().Add(-workerFallbackCatchUp - time.Hour).UnixMilli()
	if _, err := f.core.Store.DB.Exec(`UPDATE events SET time = ? WHERE thread_id = ?`, old, int64(id)); err != nil {
		t.Fatal(err)
	}
	before := f.rows(t)
	runFallbacks(t, w)
	time.Sleep(100 * time.Millisecond)
	if after := f.rows(t); after != before || len(*asked) != 0 {
		t.Fatalf("an old limit failure moved the thread:\n%s\nto:\n%s", before, after)
	}
}

// No move: a thread that already runs on the fallback's agent, a scope
// with no fallback, and a turn that failed for another reason.
func TestWorkerFallbackDoesNotMove(t *testing.T) {
	for name, c := range map[string]struct {
		fallback string
		reason   agent.Reason
	}{
		"already on the fallback's agent": {"fake", agent.Limit},
		"no fallback":                     {"", agent.Limit},
		"not the limit":                   {"other", agent.Login},
	} {
		t.Run(name, func(t *testing.T) {
			f, w, asked := fallbackFixture(t, c.fallback)
			id, sid := f.limited(t, "t", "fix the parser", "first try")
			if err := f.owner.Send(context.Background(), id, "t-3", control.Input{Text: "again"}, control.Refuse); err != nil {
				t.Fatal(err)
			}
			f.agentEvent(t, sid, 7, agent.Event{Kind: agent.TurnStarted})
			f.agentEvent(t, sid, 8, agent.Event{Kind: agent.TurnEnded, Status: agent.Failed, Reason: c.reason})
			f.reported(t, sid)
			before, calls := f.rows(t), f.runner.Calls()
			busy := map[control.ThreadID]bool{}
			if err := w.consider(context.Background(), id, time.Time{}, busy); err != nil {
				t.Fatal(err)
			}
			runFallbacks(t, w)
			time.Sleep(50 * time.Millisecond)
			if after := f.rows(t); after != before || f.runner.Calls() != calls || len(busy) != 0 || len(*asked) != 0 {
				t.Fatalf("the thread moved:\n%s\nto:\n%s", before, after)
			}
			if st := f.threadState(t, id); st != control.Idle {
				t.Fatalf("thread is %s", st)
			}
		})
	}
}

// memberAPI is the API of a person of scope "s" who is not the owner.
func (f *fixture) memberAPI() control.API {
	return f.core.As(control.Caller{From: "chat:human", Scopes: []string{"s"}, May: all})
}

// A thread moves only where its starter could have started it (#2144): one
// that a person other than the owner started does not move onto an agent
// whose login is the owner's personal subscription, which that person
// may not use; one the owner started does, and so does the person's when the
// login is shared.
func TestWorkerFallbackMovesAsTheThreadsStarter(t *testing.T) {
	f, w, _ := fallbackFixture(t, "other")
	subscriptionPeople(f)
	shared := false
	f.core.Subscriptions = &Subscriptions{Probe: func(_ context.Context, l LoginAccount) bool { return shared || l.Agent == "fake" }}
	member, msid := f.limitedBy(t, f.memberAPI(), "m", "fix the parser", "now add the tests")
	owned, osid := f.limited(t, "o", "fix the lexer", "now add the tests")
	before := f.rows(t)
	// Only the owner's thread moves; the member's changes nothing.
	if err := w.consider(context.Background(), member, time.Time{}, map[control.ThreadID]bool{}); err != nil {
		t.Fatal(err)
	}
	if after := f.rows(t); after != before {
		t.Fatalf("a thread moved onto a login its starter may not use:\n%s\nto:\n%s", before, after)
	}
	if _, ok, err := WorkerFallbackMove(context.Background(), f.core.Store.DB, "s", member); err != nil || ok {
		t.Fatalf("the member's move is recorded: %v, %v", ok, err)
	}
	if err := w.consider(context.Background(), owned, time.Time{}, map[control.ThreadID]bool{}); err != nil {
		t.Fatal(err)
	}
	f.checkMoved(t, owned, osid, "fix the lexer", "now add the tests")

	// With the login shared, the member's thread moves too.
	shared = true
	if err := w.consider(context.Background(), member, time.Time{}, map[control.ThreadID]bool{}); err != nil {
		t.Fatal(err)
	}
	f.checkMoved(t, member, msid, "fix the parser", "now add the tests")
}

// A thread whose starter is no person of the instance any more, or whose
// start was a proposal with no recorded approver, does not move.
func TestWorkerFallbackDoesNotMoveWhenItsStarterIsUnknown(t *testing.T) {
	for name, edit := range map[string]string{
		"a person that left":     `UPDATE events SET data = json_set(data, '$.from', 'chat:gone') WHERE kind = 'thread_created' AND thread_id = ?`,
		"an unrecorded approver": `UPDATE events SET data = json_set(data, '$.via', 'proposal') WHERE kind = 'thread_created' AND thread_id = ?`,
	} {
		t.Run(name, func(t *testing.T) {
			f, w, asked := fallbackFixture(t, "other")
			subscriptionPeople(f)
			f.core.Subscriptions = &Subscriptions{Probe: func(context.Context, LoginAccount) bool { return true }}
			id, _ := f.limitedBy(t, f.memberAPI(), "m", "fix the parser", "now add the tests")
			if _, err := f.core.Store.DB.Exec(edit, int64(id)); err != nil {
				t.Fatal(err)
			}
			before := f.rows(t)
			if err := w.consider(context.Background(), id, time.Time{}, map[control.ThreadID]bool{}); err != nil {
				t.Fatal(err)
			}
			if after := f.rows(t); after != before || len(*asked) != 0 {
				t.Fatalf("the thread moved:\n%s\nto:\n%s", before, after)
			}
		})
	}
}
