package runner

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// Revalidation refusals must preserve a person's Stop of the last real turn.
// Exercise both refusal implementations, multiple refusals and both reporting
// styles using records only, with no host or tmux process.
func TestRevalidationRefusalPreservesStop2348(t *testing.T) {
	paths := map[string]func(r *Runner, lv *live, pending int64) error{
		"input": func(r *Runner, lv *live, pending int64) error {
			return r.revalidatePending(lv, pending, false)
		},
		"answer": func(r *Runner, lv *live, pending int64) error {
			return r.revalidatePending(lv, pending, true)
		},
		"answer-refused": func(r *Runner, _ *live, pending int64) error {
			return r.refusePendingAnswer(1, pending)
		},
	}
	for _, name := range []string{"claude-code", "codex"} {
		for _, path := range []string{"input", "answer", "answer-refused"} {
			t.Run(name+"/"+path, func(t *testing.T) {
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
				r.RevalidatePending = func(context.Context, int64, int64) error { return core.ErrForbidden }
				for _, q := range []string{
					`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'s','refused','owner','idle',0,1),(2,'s','other','owner','running',0,1)`,
					`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,1,'` + name + `','idle',0,1),(2,2,'fake','running',0,1)`,
				} {
					if _, err := f.st.DB.Exec(q); err != nil {
						t.Fatal(err)
					}
				}
				done := make(chan struct{})
				close(done) // The record-only session has no follower to join.
				lv := &live{id: 1, dir: t.TempDir(), done: done}
				r.live = map[int64]*live{1: lv, 2: {id: 2}}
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
						n, stopped, err := r.background(ctx, tx, 1)
						if err == nil && (n != want || !stopped) {
							t.Errorf("background %d stopped %v, want %d true", n, stopped, want)
						}
						return err
					}); err != nil {
						t.Fatal(err)
					}
				}
				if err := m.Apply(ctx, 1, session.Input{Kind: session.Send, Key: "root"}); err != nil {
					t.Fatal(err)
				}
				if _, err := f.st.DB.Exec(`UPDATE turns SET stopped_by='owner' WHERE session_id=1 AND ended_at IS NULL`); err != nil {
					t.Fatal(err)
				}
				emit(agent.Event{Kind: agent.SubagentStarted, ID: "a"})
				emit(agent.Event{Kind: agent.TurnEnded, Status: agent.Interrupted, Background: 1, Subagents: []string{"a"}})
				count(1)
				// Sleep and the cap hold background work even after a person's Stop.
				// Refusing input must preserve this baseline as well as allowing Shut.
				time.Sleep(2 * time.Millisecond)
				r.enforceResidentCap()
				if got := sessionState(t, f.st, 1); got != "idle" {
					t.Fatalf("baseline cap: state %s, want idle", got)
				}
				if slept, err := r.Sleep(ctx, 1); slept || err != nil {
					t.Fatalf("baseline Sleep: slept %v, %v", slept, err)
				}
				for i := 0; i < 2; i++ {
					if err := m.Apply(ctx, 1, session.Input{Kind: session.Send, Key: fmt.Sprint("next", i)}); err != nil {
						t.Fatal(err)
					}
					var turn int64
					if err := f.st.DB.QueryRow(`SELECT id FROM turns WHERE session_id=1 AND ended_at IS NULL`).Scan(&turn); err != nil {
						t.Fatal(err)
					}
					if _, err := f.st.DB.Exec(`UPDATE sessions SET last_seq=? WHERE id=1`, seq); err != nil {
						t.Fatal(err)
					}
					q, args := `INSERT INTO pending_inputs(session_id,data) VALUES(1,json_object('text','next','origin',json_object('key','next','turn',?)))`, []any{turn}
					if path != "input" {
						q, args = `INSERT INTO pending_inputs(session_id,request,data,caller_turn) VALUES(1,'q','{}',?)`, []any{turn}
					}
					res, err := f.st.DB.Exec(q, args...)
					if err != nil {
						t.Fatal(err)
					}
					pending, err := res.LastInsertId()
					if err != nil {
						t.Fatal(err)
					}
					err = paths[path](r, lv, pending)
					if path == "answer-refused" && err != nil || path != "answer-refused" && !errors.Is(err, core.ErrForbidden) {
						t.Fatalf("refusal: %v", err)
					}
					var status, reason string
					var ended *int64
					if err := f.st.DB.QueryRow(`SELECT status,reason,ended_at FROM turns WHERE id=?`, turn).Scan(&status, &reason, &ended); err != nil {
						t.Fatal(err)
					}
					if ended == nil || status != session.Failure || reason != string(agent.NotDelivered) {
						t.Fatalf("refused turn: ended %v status %q reason %q", ended, status, reason)
					}
					count(1)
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
				if err := r.Shut(ctx, 1, "closed"); err != nil {
					t.Fatalf("Shut: %v", err)
				}
				if got := sessionState(t, f.st, 1); got != "closed" {
					t.Fatalf("after Shut: state %s, want closed", got)
				}
			})
		}
	}
}

// Only undelivered failures can carry Stop, within the current agent process.
func TestBackgroundStopProvenance2348(t *testing.T) {
	type turn struct{ status, reason, by string }
	stopped := turn{session.Failure, session.ReasonInterrupted, "owner"}
	refused := turn{session.Failure, string(agent.NotDelivered), ""}
	notTaken := turn{session.Failure, string(agent.NotTaken), ""}
	for _, tc := range []struct {
		name     string
		turns    []turn
		boundary int
		want     bool
	}{
		{"not taken", []turn{stopped, notTaken}, 0, true},
		{"mixed refusals", []turn{stopped, refused, notTaken, refused}, 0, true},
		{"no person", []turn{{session.Failure, session.ReasonInterrupted, ""}, refused}, 0, false},
		{"no earlier turn", []turn{refused}, 0, false},
		{"completion replaces Stop", []turn{stopped, {session.Completion, "", ""}, refused}, 0, false},
		{"failure replaces Stop", []turn{stopped, {session.Failure, string(agent.APIError), ""}, refused}, 0, false},
		{"new turn running", []turn{stopped, {"", "", ""}}, 0, false},
		{"new agent process", []turn{stopped, refused}, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, options{})
			for _, q := range []string{
				`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'s','stop','owner','idle',0,1)`,
				`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,1,'fake','idle',0,1)`,
			} {
				if _, err := f.st.DB.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := f.st.DB.Exec(`UPDATE sessions SET updated_at=? WHERE id=1`, time.Now().UnixMilli()); err != nil {
				t.Fatal(err)
			}
			for i, tu := range tc.turns {
				var ended any = time.Now().UnixMilli()
				if tu.status == "" {
					ended = nil
				}
				res, err := f.st.DB.Exec(`INSERT INTO turns(session_id,started_by,started_at,ended_at,status,reason,stopped_by,background) VALUES(1,'owner',0,?,?,?,?,1)`, ended, tu.status, tu.reason, tu.by)
				if err != nil {
					t.Fatal(err)
				}
				if i+1 == tc.boundary {
					id, err := res.LastInsertId()
					if err != nil {
						t.Fatal(err)
					}
					if _, err := f.st.DB.Exec(`UPDATE sessions SET agent_after_turn=? WHERE id=1`, id); err != nil {
						t.Fatal(err)
					}
				}
			}
			ctx := context.Background()
			if err := f.st.Update(ctx, func(tx *store.Tx) error {
				n, got, err := f.run.background(ctx, tx, 1)
				if err == nil && (n != 1 || got != tc.want) {
					t.Errorf("background %d stopped %v, want 1 %v", n, got, tc.want)
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
