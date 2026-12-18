package runner

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// A turn whose input was rejected, refused or not delivered ends while a
// subagent of an earlier turn still runs. The codecs list that subagent at
// such an end (their tests for #2049), so the session keeps counting it: the
// resident cap, Sleep and Shut leave its agent. Records only: no host or tmux
// runs.
func TestRefusedInputKeepsBackground2049(t *testing.T) {
	for _, name := range []string{"claude-code", "codex"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			f := newFixture(t, options{})
			r := f.run
			newAdapter := map[string]func([]byte) (agent.Adapter, error){"claude-code": claudecode.New, "codex": codex.New}[name]
			ad, err := newAdapter(nil)
			if err != nil {
				t.Fatal(err)
			}
			r.Adapters[name] = ad
			r.MaxResidentAgents = 1
			for _, q := range []string{
				`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'s','refused','owner','idle',0,1),(2,'s','other','owner','running',0,1)`,
				`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,1,'` + name + `','idle',0,1),(2,2,'fake','running',0,1)`,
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
			count := func(want int) {
				t.Helper()
				if err := f.st.Update(ctx, func(tx *store.Tx) error {
					n, _, err := r.background(ctx, tx, 1)
					if err == nil && n != want {
						t.Errorf("background %d, want %d", n, want)
					}
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			if err := m.Apply(ctx, 1, session.Input{Kind: session.Send, Key: "root"}); err != nil {
				t.Fatal(err)
			}
			emit(agent.Event{Kind: agent.SubagentStarted, ID: "a"})
			emit(agent.Event{Kind: agent.TurnEnded, Status: agent.Completed, Background: 1, Subagents: []string{"a"}})
			count(1)
			if err := m.Apply(ctx, 1, session.Input{Kind: session.Send, Key: "next"}); err != nil {
				t.Fatal(err)
			}
			emit(agent.Event{Kind: agent.TurnEnded, Status: agent.Failed, Reason: agent.NotDelivered, Background: 1, Subagents: []string{"a"}})
			count(1)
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
		})
	}
}
