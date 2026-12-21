package core

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/handoff"
	"github.com/yousan/hataori/internal/store"
)

// switchFacts are the facts the fake Core.HandoffFacts of these tests
// tells.
var switchFacts = handoff.Facts{Branch: "work-2932", Head: "0123456789abcdef0123456789abcdef01234567",
	PullRequest: "https://example.com/o/r/pull/2932", PRState: "open"}

// tellFacts gives f's core a HandoffFacts that records each thread it is
// told of and tells switchFacts.
func tellFacts(f *fixture) *[]FallbackThread {
	var told []FallbackThread
	f.core.HandoffFacts = func(_ context.Context, t FallbackThread) handoff.Facts {
		told = append(told, t)
		return switchFacts
	}
	return &told
}

// runningRepo starts a thread with a repository and brings it to a running
// turn, as fixture.running does; it returns the thread and its session.
func (f *fixture) runningRepo(t *testing.T, key, repo string) (control.ThreadID, int64) {
	t.Helper()
	ctx := context.Background()
	id, err := f.owner.Start(ctx, control.StartRequest{Key: key, Scope: "s", Thread: key, Repo: repo, Input: control.Input{Text: "go"}})
	if err != nil {
		t.Fatal(err)
	}
	sid, _, err := f.core.current(ctx, f.core.Store.DB, id)
	if err != nil {
		t.Fatal(err)
	}
	f.agentEvent(t, sid, 1, agent.Event{Kind: agent.SessionReady})
	if err := f.owner.Send(ctx, id, key+"-first", control.Input{Text: "go"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	return id, sid
}

// idleRepo is runningRepo with the turn ended and its inputs reported.
func (f *fixture) idleRepo(t *testing.T, key, repo string) control.ThreadID {
	t.Helper()
	id, sid := f.runningRepo(t, key, repo)
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnEnded})
	f.reported(t, sid)
	return id
}

// firstText is the text of session sid's first input.
func (f *fixture) firstText(t *testing.T, sid int64) string {
	t.Helper()
	_, _, _, raw := f.sessionOf(t, sid)
	var in FirstInput
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatalf("session %d's first input %q: %v", sid, raw, err)
	}
	return in.Text
}

// checkFacts checks that text, a switched session's first input, carries
// every fact of switchFacts, and that HandoffFacts was told of thread id
// alone, with its scope, machine, workspace and repository.
func (f *fixture) checkFacts(t *testing.T, text string, told []FallbackThread, id control.ThreadID, repo string) {
	t.Helper()
	for _, part := range []string{"Branch: " + switchFacts.Branch, "Head commit: " + switchFacts.Head,
		switchFacts.PullRequest, switchFacts.PRState} {
		if !strings.Contains(text, part) {
			t.Fatalf("the switched session's first input has no %q:\n%s", part, text)
		}
	}
	want := FallbackThread{ID: id, Scope: "s", Machine: store.LocalMachine, Dir: f.workspaceOf(t, id), Repo: repo}
	if want.Dir == "" || len(told) == 0 {
		t.Fatalf("told %v, workspace %q", told, want.Dir)
	}
	for _, got := range told {
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("HandoffFacts was told %+v, want %+v", got, want)
		}
	}
}

// An owner's switch (control.API.SwitchAgent) hands the new session the
// head commit, the pull request and its state that Core.HandoffFacts tells
// (#2932). Without HandoffFacts it tells the workspace's branch, and
// nothing else, as before.
func TestSwitchAgentHandsOffTheToldFacts(t *testing.T) {
	ctx := context.Background()
	f := switchFixture(t)
	const repo = "https://example.com/o/r.git"
	id := f.idleRepo(t, "t", repo)

	if got, want := f.core.handoffFacts(ctx, id), (handoff.Facts{Branch: "main"}); got != want {
		t.Fatalf("facts without HandoffFacts %+v, want %+v", got, want)
	}
	second, err := f.owner.SwitchAgent(ctx, control.SwitchAgentRequest{ID: id, Key: "k1", Agent: "other"})
	if err != nil {
		t.Fatal(err)
	}
	if text := f.firstText(t, second); !strings.Contains(text, "Branch: main") ||
		strings.Contains(text, "Head commit") || strings.Contains(text, switchFacts.PullRequest) {
		t.Fatalf("the first input of a switch without HandoffFacts:\n%s", text)
	}

	// The new session runs a turn and goes idle; then back to fake, with
	// HandoffFacts.
	f.agentEvent(t, second, 1, agent.Event{Kind: agent.SessionReady})
	if err := f.owner.Send(ctx, id, "k1-send", control.Input{Text: "more"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	finishSwitchTurn(t, f, second)
	told := tellFacts(f)
	third, err := f.owner.SwitchAgent(ctx, control.SwitchAgentRequest{ID: id, Key: "k2", Agent: "fake"})
	if err != nil {
		t.Fatal(err)
	}
	f.checkFacts(t, f.firstText(t, third), *told, id, repo)
}

// A pending switch applied at the idle boundary hands off the same facts
// (#2932).
func TestPendingAgentSwitchHandsOffTheToldFacts(t *testing.T) {
	ctx := context.Background()
	f := switchFixture(t)
	told := tellFacts(f)
	const repo = "https://example.com/o/r.git"
	id, sid := f.runningRepo(t, "t", repo)
	requestSwitch(t, f, id, "one", "other")
	if err := f.core.ApplyAgentSwitches(ctx); err != nil {
		t.Fatal(err)
	}
	if len(*told) != 0 || len(f.eventsOf(t, id, "session_replaced")) != 0 {
		t.Fatalf("a running thread switched: told %v", *told)
	}
	finishSwitchTurn(t, f, sid)
	if err := f.core.ApplyAgentSwitches(ctx); err != nil {
		t.Fatal(err)
	}
	ev := f.eventsOf(t, id, "session_replaced")
	if len(ev) != 1 {
		t.Fatalf("replacements: %v", ev)
	}
	f.checkFacts(t, f.firstText(t, int64(ev[0]["new_session"].(float64))), *told, id, repo)
}
