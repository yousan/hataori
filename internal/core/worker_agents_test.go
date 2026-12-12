package core

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
)

// Without worker placement, the agents a start may name are those local's
// machines[].agents permits, and the refusal of another names only those
// (#2195).
func TestWorkerAgentsFollowLocalAgents(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	f.core.Agent = "codex"
	f.core.Agents = map[string]AgentDefaults{"codex": {}, "claude-code": {}}
	if _, got := f.core.WorkerAgents("s"); !slices.Equal(got, []string{"claude-code", "codex"}) {
		t.Fatalf("without machines[].agents: %v", got)
	}
	f.core.LocalAgents = []string{"codex"}
	if def, got := f.core.WorkerAgents("s"); def != "codex" || !slices.Equal(got, []string{"codex"}) {
		t.Fatalf("with local's machines[].agents [codex]: %q %v", def, got)
	}
	_, err := f.owner.Start(context.Background(), control.StartRequest{Scope: "s", Thread: "t", Key: "k", Agent: "claude-code", Input: control.Input{Text: "go"}})
	if !errors.Is(err, control.ErrUnknownAgent) || !errors.Is(err, session.ErrRefused) {
		t.Fatalf("start on a forbidden agent: %v", err)
	}
	if msg := err.Error(); !strings.Contains(msg, "(it may use: codex)") {
		t.Fatalf("the refusal does not name only codex: %s", msg)
	}
	f.core.LocalAgents = []string{}
	if _, got := f.core.WorkerAgents("s"); len(got) != 0 {
		t.Fatalf("with local's machines[].agents []: %v", got)
	}
}

// Under "propose", a start on an agent local's machines[].agents forbids
// is refused before a proposal is made (#2195).
func TestProposedStartOnLocallyForbiddenAgentIsRefused(t *testing.T) {
	ctx := context.Background()
	f, proposer, asksIn, _ := proposalFixture(t)
	f.core.Agents = map[string]AgentDefaults{"fake": {}, "other": {}}
	f.core.LocalAgents = []string{"fake"}
	threads := count(t, f.core.Store, "threads")
	_, err := proposer.Start(ctx, control.StartRequest{Key: "k", Scope: "s", Agent: "other", Input: control.Input{Text: "build it"}})
	if errors.Is(err, control.ErrProposed) || !errors.Is(err, control.ErrUnknownAgent) {
		t.Fatalf("start on a forbidden agent: %v", err)
	}
	if n := count(t, f.core.Store, "proposals"); n != 0 {
		t.Fatalf("%d proposals stored", n)
	}
	if got := count(t, f.core.Store, "threads"); got != threads {
		t.Fatalf("%d threads, want %d", got, threads)
	}
	if pm := eventsOf(t, f, asksIn, "proposal_made"); len(pm) != 0 {
		t.Fatalf("proposal_made: %v", pm)
	}
}

// A proposed start whose agent local's machines[].agents forbids by the
// time a person approves it fails as an unknown agent, not as a thread
// that takes no input (#2195).
func TestApprovedStartOnLocallyForbiddenAgentIsNotNoInput(t *testing.T) {
	ctx := context.Background()
	f, proposer, asksIn, _ := proposalFixture(t)
	threads := count(t, f.core.Store, "threads")
	_, err := proposer.Start(ctx, control.StartRequest{Key: "k", Scope: "s", Input: control.Input{Text: "build it"}})
	proposalOf(t, err)
	f.core.LocalAgents = []string{"other"}
	d, err := f.owner.Thread(ctx, asksIn, 0, 0)
	if err != nil || len(d.Requests) != 1 {
		t.Fatalf("requests: %+v %v", d.Requests, err)
	}
	if err := f.owner.Answer(ctx, d.Requests[0].ID, control.Answer{Choices: []string{"approve"}}); err != nil {
		t.Fatal(err)
	}
	ev := eventsOf(t, f, asksIn, "proposal_answered")
	if len(ev) != 1 || !strings.Contains(ev[0], `"outcome":"failed"`) || !strings.Contains(ev[0], `"reason_code":"unknown_agent"`) {
		t.Fatalf("proposal_answered: %v", ev)
	}
	if got := count(t, f.core.Store, "threads"); got != threads {
		t.Fatalf("%d threads, want %d", got, threads)
	}
}
