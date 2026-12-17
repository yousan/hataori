package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
)

// switchFixture is a fixture with two agents, fake and other.
func switchFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, fakeOwner{})
	f.core.Agents = map[string]AgentDefaults{"fake": {}, "other": {}}
	return f
}

func (f *fixture) switchAgent(id control.ThreadID, key, agentName, text string) (int64, error) {
	return f.core.SwitchAgent(context.Background(), control.Caller{Principal: "owner", Scopes: []string{"s", "off"}, May: all},
		SwitchRequest{Thread: id, Agent: agentName, Key: key, Input: control.Input{Text: text}})
}

// reported removes the inputs of session sid that the fake agent's turns
// reported, as the runner does when a turn reports one.
func (f *fixture) reported(t *testing.T, sid int64) {
	t.Helper()
	if _, err := f.core.Store.DB.Exec(`DELETE FROM pending_inputs WHERE session_id = ?`, sid); err != nil {
		t.Fatal(err)
	}
	if _, err := f.core.Store.DB.Exec(`UPDATE sessions SET first_input='' WHERE id=?`, sid); err != nil {
		t.Fatal(err)
	}
}

// rows dumps the tables a switch may change, to check a refusal changed
// none of them.
func (f *fixture) rows(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	for _, q := range []string{
		`SELECT id, thread_id, agent, state, launch, coalesce(first_input, '') FROM sessions ORDER BY id`,
		`SELECT id, state FROM threads ORDER BY id`,
		`SELECT pos, kind, data FROM events ORDER BY pos`,
		`SELECT key FROM inbox WHERE key LIKE 'switch:%' ORDER BY key`,
	} {
		rows, err := f.core.Store.DB.Query(q)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			v := make([]any, len(cols))
			p := make([]any, len(cols))
			for i := range v {
				p[i] = &v[i]
			}
			if err := rows.Scan(p...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintln(&b, v...)
		}
		rows.Close()
	}
	return b.String()
}

// sessionOf returns session sid's thread, agent, state and first input.
func (f *fixture) sessionOf(t *testing.T, sid int64) (control.ThreadID, string, control.State, string) {
	t.Helper()
	var (
		id         int64
		ag, st, fi string
	)
	if err := f.core.Store.DB.QueryRow(`SELECT thread_id, agent, state, coalesce(first_input, '') FROM sessions WHERE id = ?`, sid).
		Scan(&id, &ag, &st, &fi); err != nil {
		t.Fatal(err)
	}
	return control.ThreadID(id), ag, control.State(st), fi
}

func (f *fixture) workspaceOf(t *testing.T, id control.ThreadID) string {
	t.Helper()
	var ws string
	if err := f.core.Store.DB.QueryRow(`SELECT coalesce(workspace, '') FROM threads WHERE id = ?`, int64(id)).Scan(&ws); err != nil {
		t.Fatal(err)
	}
	return ws
}

// checkSwitched checks that a switch of thread id from session old started
// session sid on agentName, in the thread's workspace, with text as its
// first input, and that it wrote one session_replaced event, the n-th of
// the thread, and no state event for the old session.
func (f *fixture) checkSwitched(t *testing.T, id control.ThreadID, old, sid int64, agentName, text, workspace string, n int) {
	t.Helper()
	th, ag, st, fi := f.sessionOf(t, sid)
	if th != id || ag != agentName || st != control.Creating {
		t.Fatalf("new session: thread %d agent %q state %s", th, ag, st)
	}
	if !strings.Contains(fi, `"text":"`+text+`"`) || !strings.Contains(fi, `"dir":"`+workspace+`"`) {
		t.Fatalf("new session's first input: %s", fi)
	}
	if got := f.workspaceOf(t, id); got != workspace {
		t.Fatalf("workspace %q, want %q", got, workspace)
	}
	if _, _, st, _ := f.sessionOf(t, old); st != control.Closed {
		t.Fatalf("old session is %s", st)
	}
	if st := f.threadState(t, id); st != control.Creating {
		t.Fatalf("thread is %s", st)
	}
	ev := f.eventsOf(t, id, "session_replaced")
	if len(ev) != n {
		t.Fatalf("session_replaced events: %v", ev)
	}
	e := ev[n-1]
	if e["session"] != float64(old) || e["new_session"] != float64(sid) || e["reason"] != ReasonAgentSwitched || e["agent"] != agentName {
		t.Fatalf("session_replaced: %v", e)
	}
	for _, s := range f.eventsOf(t, id, "state") {
		if s["state"] == string(control.Closed) || s["state"] == string(control.Asleep) && s["session"] == float64(old) {
			t.Fatalf("a state event for the switch: %v", s)
		}
	}
	if c := f.runner.Calls(); !strings.Contains(c, fmt.Sprint("supersede ", old)) ||
		!strings.HasSuffix(c, fmt.Sprint("retire ", old, "; start ", text)) {
		t.Fatalf("runner calls: %s", c)
	}
	if !strings.Contains(fi, fmt.Sprintf(`"previous_session":%d`, old)) {
		t.Fatalf("new session's first input: %s", fi)
	}
}

// An idle worker thread switches from fake to other, and back: each time a
// new session on the agent starts in the thread's workspace with the given
// first input, and one session_replaced event records it. The summary
// shows the new agent, and the earlier turns stay with the sessions that
// ran them.
func TestSwitchAgentOfAnIdleThreadAndBack(t *testing.T) {
	f := switchFixture(t)
	id, first := f.idle(t, "t")
	f.reported(t, first)
	ws := f.workspaceOf(t, id)
	if ws == "" {
		t.Fatal("no workspace")
	}
	var turns int
	f.core.Store.DB.QueryRow(`SELECT count(*) FROM turns WHERE session_id = ?`, first).Scan(&turns)
	if turns == 0 {
		t.Fatal("no turn on the first session")
	}

	second, err := f.switchAgent(id, "k1", "other", "carry on")
	if err != nil {
		t.Fatal(err)
	}
	f.checkSwitched(t, id, first, second, "other", "carry on", ws, 1)
	if info := f.info(t, f.owner, id); info.Agent != "other" {
		t.Fatalf("summary agent %q", info.Agent)
	}
	var still int
	f.core.Store.DB.QueryRow(`SELECT count(*) FROM turns WHERE session_id = ?`, first).Scan(&still)
	if still != turns {
		t.Fatalf("turns of the first session: %d, want %d", still, turns)
	}
	// The same key switches nothing again.
	again, err := f.switchAgent(id, "k1", "other", "carry on")
	if err != nil || again != second || len(f.eventsOf(t, id, "session_replaced")) != 1 {
		t.Fatalf("repeat: %d %v", again, err)
	}

	// The new session runs a turn and goes idle; then back to fake.
	f.agentEvent(t, second, 1, agent.Event{Kind: agent.SessionReady})
	if err := f.owner.Send(context.Background(), id, "k2-send", control.Input{Text: "more"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	f.agentEvent(t, second, 2, agent.Event{Kind: agent.TurnStarted})
	f.agentEvent(t, second, 3, agent.Event{Kind: agent.TurnEnded})
	f.reported(t, second)
	if st := f.threadState(t, id); st != control.Idle {
		t.Fatalf("thread is %s", st)
	}
	third, err := f.switchAgent(id, "k3", "fake", "back again")
	if err != nil {
		t.Fatal(err)
	}
	f.checkSwitched(t, id, second, third, "fake", "back again", ws, 2)
	if info := f.info(t, f.owner, id); info.Agent != "fake" {
		t.Fatalf("summary agent %q", info.Agent)
	}
	f.core.Store.DB.QueryRow(`SELECT count(*) FROM turns WHERE session_id = ?`, first).Scan(&still)
	var ofSecond int
	f.core.Store.DB.QueryRow(`SELECT count(*) FROM turns WHERE session_id = ?`, second).Scan(&ofSecond)
	if still != turns || ofSecond == 0 {
		t.Fatalf("turns: first %d (want %d), second %d", still, turns, ofSecond)
	}
}

// An asleep thread switches as an idle one does.
func TestSwitchAgentOfAnAsleepThread(t *testing.T) {
	f := switchFixture(t)
	id, old := f.asleep(t, "t")
	f.reported(t, old)
	sid, err := f.switchAgent(id, "k", "other", "wake on other")
	if err != nil {
		t.Fatal(err)
	}
	f.checkSwitched(t, id, old, sid, "other", "wake on other", f.workspaceOf(t, id), 1)
}

// A thread with a running turn, an open request or input no turn has
// reported is refused with ErrBusy, and no row or event changes.
func TestSwitchAgentOfABusyThreadIsRefused(t *testing.T) {
	for name, busy := range map[string]func(*fixture, *testing.T) control.ThreadID{
		"running turn": func(f *fixture, t *testing.T) control.ThreadID {
			id, sid := f.running(t, "t")
			f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnStarted})
			return id
		},
		"open request": func(f *fixture, t *testing.T) control.ThreadID {
			id, sid := f.running(t, "t")
			f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnStarted})
			f.agentEvent(t, sid, 3, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "q", Text: "Which?", Choices: []string{"a", "b"}}})
			return id
		},
		"open request of an idle session": func(f *fixture, t *testing.T) control.ThreadID {
			id, sid := f.idle(t, "t")
			f.reported(t, sid)
			if _, err := f.core.Store.DB.Exec(`INSERT INTO requests (session_id, request, handle, state, opened_at) VALUES (?, 'q', 'h', 'open', 1)`, sid); err != nil {
				t.Fatal(err)
			}
			return id
		},
		"pending input": func(f *fixture, t *testing.T) control.ThreadID {
			id, sid := f.running(t, "t")
			if err := f.owner.Send(context.Background(), id, "queued", control.Input{Text: "next"}, control.Deliver); err != nil {
				t.Fatal(err)
			}
			_ = sid
			return id
		},
		"pending input of an idle session": func(f *fixture, t *testing.T) control.ThreadID {
			id, sid := f.idle(t, "t")
			f.reported(t, sid)
			if _, err := f.core.Store.DB.Exec(`INSERT INTO pending_inputs (session_id, data) VALUES (?, '{}')`, sid); err != nil {
				t.Fatal(err)
			}
			return id
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := switchFixture(t)
			id := busy(f, t)
			before, calls := f.rows(t), f.runner.Calls()
			sid, err := f.switchAgent(id, "k", "other", "go")
			if !errors.Is(err, ErrBusy) || sid != 0 {
				t.Fatalf("switch: %d %v", sid, err)
			}
			if after := f.rows(t); after != before {
				t.Fatalf("rows changed:\n%s\n---\n%s", before, after)
			}
			if f.runner.Calls() != calls {
				t.Fatalf("runner calls: %s", f.runner.Calls())
			}
		})
	}
}

// A runner that refuses before it ends the session, because the thread
// has a newer session already (a wake that could not resume made one), has
// not switched anything: SwitchAgent returns the refusal, session 0, and
// writes no event and no inbox row.
func TestSwitchAgentSupersedeRefusedForANewerSession(t *testing.T) {
	f := switchFixture(t)
	id, old := f.idle(t, "t")
	var newer int64
	f.runner.beforeSupersede = func(ctx context.Context, sid int64) error {
		res, err := f.core.Store.DB.ExecContext(ctx, `INSERT INTO sessions (thread_id, agent, state, launch, created_at, updated_at)
			VALUES (?, 'fake', 'idle', 0, 1, 1)`, int64(id))
		if err != nil {
			return err
		}
		newer, _ = res.LastInsertId()
		return fmt.Errorf("fake runner: session %d: its thread has a newer session: %w", sid, session.ErrRefused)
	}
	calls := f.runner.Calls()
	sid, err := f.switchAgent(id, "k", "other", "go")
	if !errors.Is(err, session.ErrRefused) || sid != 0 {
		t.Fatalf("switch: %d %v", sid, err)
	}
	if newer == 0 {
		t.Fatal("the runner did not run")
	}
	if n := len(f.eventsOf(t, id, "session_replaced")); n != 0 {
		t.Fatalf("session_replaced events: %d", n)
	}
	var keys int
	if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM inbox WHERE key LIKE 'switch:%'`).Scan(&keys); err != nil || keys != 0 {
		t.Fatalf("switch inbox rows: %d %v", keys, err)
	}
	if _, _, st, _ := f.sessionOf(t, old); st == control.Closed {
		t.Fatalf("old session is %s", st)
	}
	if f.runner.Calls() != calls {
		t.Fatalf("runner calls: %s", f.runner.Calls())
	}
}

// While the old session's agent has not ended, the switched-to agent does
// not start in the workspace: the switch is recorded, with the old
// session as the new one's previous session, and the new session waits.
// Once the old agent has ended, Recover launches it.
func TestSwitchAgentWaitsForTheOldAgentToEnd(t *testing.T) {
	f := switchFixture(t)
	id, old := f.idle(t, "t")
	f.reported(t, old)
	ws := f.workspaceOf(t, id)
	stuck := errors.New("fake runner: the old host has not ended")
	f.runner.retireErr = stuck
	calls := f.runner.Calls()
	sid, err := f.switchAgent(id, "k", "other", "go")
	if !errors.Is(err, stuck) || sid == 0 {
		t.Fatalf("switch: %d %v", sid, err)
	}
	if c := f.runner.Calls(); strings.Contains(strings.TrimPrefix(c, calls), "start ") {
		t.Fatalf("the new agent started: %s", c)
	}
	th, ag, st, fi := f.sessionOf(t, sid)
	if th != id || ag != "other" || st != control.Creating || !strings.Contains(fi, fmt.Sprintf(`"previous_session":%d`, old)) {
		t.Fatalf("new session: thread %d agent %q state %s first input %s", th, ag, st, fi)
	}
	if _, _, st, _ := f.sessionOf(t, old); st != control.Closed {
		t.Fatalf("old session is %s", st)
	}
	if ev := f.eventsOf(t, id, "session_replaced"); len(ev) != 1 || ev[0]["new_session"] != float64(sid) {
		t.Fatalf("session_replaced events: %v", ev)
	}

	f.runner.retireErr = nil
	if err := f.core.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.checkSwitched(t, id, old, sid, "other", "go", ws, 1)
}

// An unknown agent, one the thread's machine does not offer, and a caller
// Start would refuse that agent on that machine are refused, and nothing
// changes.
func TestSwitchAgentRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		set    func(*fixture)
		caller control.Caller
		agent  string
		want   error
		log    string // what the log must say of the refusal
	}{
		"unknown agent": {agent: "nope", want: control.ErrUnknownAgent},
		"empty agent":   {agent: "", want: control.ErrUnknownAgent},
		"local machine does not offer it": {agent: "other", want: session.ErrRefused,
			set: func(f *fixture) { f.core.LocalAgents = []string{"fake"} }},
		"placed machine does not offer it": {agent: "other", want: session.ErrRefused,
			set: func(f *fixture) {
				f.core.Placement = &MachinePlacement{Machines: map[string]PlacementMachine{"local": {Agents: []string{"fake"}}}}
			}},
		"subscription refuses the caller": {agent: "other", want: ErrForbidden, log: SubscriptionReason,
			caller: control.Caller{From: "chat:human", Scopes: []string{"s"}, May: all},
			set: func(f *fixture) {
				subscriptionPeople(f)
				f.core.Subscriptions = &Subscriptions{Probe: func(_ context.Context, l LoginAccount) bool { return l.Agent == "fake" }}
			}},
		"no start grant": {agent: "other", want: ErrForbidden,
			caller: control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead | control.OpSend}},
		"same agent": {agent: "fake", want: session.ErrRefused},
	} {
		t.Run(name, func(t *testing.T) {
			f := switchFixture(t)
			id, sid := f.idle(t, "t")
			f.reported(t, sid)
			if tc.set != nil {
				tc.set(f)
			}
			caller := tc.caller
			if caller.May == 0 {
				caller = control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all}
			}
			before, calls := f.rows(t), f.runner.Calls()
			sid, err := f.core.SwitchAgent(context.Background(), caller, SwitchRequest{Thread: id, Agent: tc.agent, Key: "k", Input: control.Input{Text: "go"}})
			if !errors.Is(err, tc.want) || sid != 0 {
				t.Fatalf("switch: %d %v, want %v", sid, err, tc.want)
			}
			if f.rows(t) != before || f.runner.Calls() != calls {
				t.Fatalf("changed: %s", f.runner.Calls())
			}
			if !strings.Contains(f.log.String(), tc.log) {
				t.Fatalf("log does not say %q:\n%s", tc.log, f.log.String())
			}
		})
	}
}

// A supervisor's, a conversation or a confined thread is refused.
func TestSwitchAgentOfANonWorkerThreadIsRefused(t *testing.T) {
	for _, set := range []string{
		`kind = 'supervisor'`,
		`kind = 'conversation'`,
		`confined = 1`,
	} {
		t.Run(set, func(t *testing.T) {
			f := switchFixture(t)
			id, sid := f.idle(t, "t")
			f.reported(t, sid)
			if _, err := f.core.Store.DB.Exec(`UPDATE threads SET `+set+` WHERE id = ?`, int64(id)); err != nil {
				t.Fatal(err)
			}
			before, calls := f.rows(t), f.runner.Calls()
			sid, err := f.switchAgent(id, "k", "other", "go")
			if !errors.Is(err, session.ErrRefused) || sid != 0 {
				t.Fatalf("switch: %d %v", sid, err)
			}
			if f.rows(t) != before || f.runner.Calls() != calls {
				t.Fatal("changed")
			}
		})
	}
}
