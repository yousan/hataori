package runner

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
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

// A queued input or answer that the runner refuses at revalidation ends its
// turn without the agent, while a subagent of an earlier turn still runs.
// That turn end carries the subagent, so the session keeps counting it: the
// resident cap, Sleep and Shut leave its agent (#2264). Records only: no host
// or tmux runs.
func TestRevalidationRefusalKeepsBackground2264(t *testing.T) {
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
				lv := &live{id: 1, dir: t.TempDir()}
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
				var raw []byte
				if err := f.st.DB.QueryRow(`SELECT data FROM events WHERE thread_id=1 AND kind='turn_ended' ORDER BY pos DESC LIMIT 1`).Scan(&raw); err != nil {
					t.Fatal(err)
				}
				var end struct {
					Background int      `json:"background"`
					Subagents  []string `json:"subagents"`
				}
				if err := json.Unmarshal(raw, &end); err != nil {
					t.Fatal(err)
				}
				if end.Background != 1 || !reflect.DeepEqual(end.Subagents, []string{"a"}) {
					t.Errorf("refused turn end: background %d subagents %v, want 1 [a]", end.Background, end.Subagents)
				}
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
}

// A turn the runner ends itself carries the subagents that run by the
// reports since the newest ended turn: for an agent that does not report each
// end in a turn of its own, a listed subagent that ended is dropped and one
// started since is added (#2264).
func TestCarriedBackgroundFollowsReports2264(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, options{})
	r := f.run
	ad, err := codex.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Adapters["codex"] = ad
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'s','carried','owner','idle',0,1)`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,1,'codex','idle',0,1)`,
	} {
		if _, err := f.st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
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
	emit(agent.Event{Kind: agent.SubagentStarted, ID: "b"})
	emit(agent.Event{Kind: agent.TurnEnded, Status: agent.Completed, Background: 3, Subagents: []string{"a", "b"}})
	emit(agent.Event{Kind: agent.SubagentEnded, ID: "a"})
	emit(agent.Event{Kind: agent.SubagentStarted, ID: "c"})
	if err := f.st.Update(ctx, func(tx *store.Tx) error {
		n, subagents, err := r.carriedBackground(ctx, tx, 1)
		if err == nil && (n != 3 || !reflect.DeepEqual(subagents, []string{"b", "c"})) {
			t.Errorf("carried %d %v, want 3 [b c]", n, subagents)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
