package runner

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// A Claude Code background subagent's end is followed by the turn that
// reports its result (testdata/2.1.331/failure_resumed of the adapter: Stop
// lists the subagent, SubagentStop, then the task notification's
// UserPromptSubmit). Between the end and that turn the session must keep
// counting the task: the resident cap, Sleep and Shut leave it, and the
// turn the agent starts is accepted. Records only: no host or tmux runs.
func TestBackgroundReporterKeepsEndedChild1875(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, options{})
	r := f.run
	ad, err := claudecode.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Adapters["claude-code"] = ad
	r.MaxResidentAgents = 1
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'s','claude','owner','idle',0,1),(2,'s','other','owner','running',0,1)`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,1,'claude-code','idle',0,1),(2,2,'fake','running',0,1)`,
	} {
		if _, err := f.st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	r.live = map[int64]*live{1: {id: 1, dir: t.TempDir()}, 2: {id: 2}}
	// These records have no follower goroutines for Close to join.
	t.Cleanup(func() { r.live = nil })
	m := f.core.Machine
	seq := uint64(0)
	emit := func(e agent.Event) {
		t.Helper()
		seq++
		e.Seq = seq
		if err := m.Apply(ctx, 1, session.Input{Kind: session.AgentEvent, Agent: e}); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Apply(ctx, 1, session.Input{Kind: session.Send, Key: "root"}); err != nil {
		t.Fatal(err)
	}
	emit(agent.Event{Kind: agent.SubagentStarted, ID: "a"})
	emit(agent.Event{Kind: agent.TurnEnded, Status: agent.Completed, Background: 1, Subagents: []string{"a"}})
	emit(agent.Event{Kind: agent.SubagentEnded, ID: "a"})
	if err := f.st.Update(ctx, func(tx *store.Tx) error {
		n, _, err := r.background(ctx, tx, 1)
		if err == nil && n != 1 {
			t.Errorf("background %d after the child's end, want 1 until the next turn ends", n)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// The cap compares the session's last change with the time of its pass.
	time.Sleep(2 * time.Millisecond)
	r.enforceResidentCap()
	if got := sessionState(t, f.st, 1); got != "idle" {
		t.Fatalf("resident cap: state %s, want idle", got)
	}
	slept, err := r.Sleep(ctx, control.ThreadID(1))
	if err != nil || slept {
		t.Fatalf("Sleep: slept %v, %v", slept, err)
	}
	if err := r.Shut(ctx, 1, "closed"); !errors.Is(err, session.ErrRefused) {
		t.Fatalf("Shut: %v, want refused", err)
	}
	if got := sessionState(t, f.st, 1); got != "idle" {
		t.Fatalf("after Sleep and Shut: state %s, want idle", got)
	}
	// The task notification's turn.
	emit(agent.Event{Kind: agent.TurnStarted, StartedBy: agent.ByAgent})
	if got := sessionState(t, f.st, 1); got != "running" {
		t.Fatalf("notification turn: state %s, want running", got)
	}
	emit(agent.Event{Kind: agent.TurnEnded, Status: agent.Completed})
	if err := f.st.Update(ctx, func(tx *store.Tx) error {
		n, _, err := r.background(ctx, tx, 1)
		if err == nil && n != 0 {
			t.Errorf("background %d after the notification turn, want 0", n)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
