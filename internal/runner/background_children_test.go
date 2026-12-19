package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

func childStore1407(t *testing.T) (*store.Store, string, *session.Machine) {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'s','children','owner','idle',0,0)`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,1,'fake','idle',0,0),(2,1,'fake','idle',0,0)`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return st, root, &session.Machine{Store: st, Now: func() time.Time { return time.Unix(100, 0) }}
}

func TestBackgroundChildrenPrepared1407(t *testing.T) {
	ctx := context.Background()
	st, root, m := childStore1407(t)
	seq := uint64(0)
	emit := func(e agent.Event) {
		t.Helper()
		seq++
		e.Seq = seq
		if err := m.Apply(ctx, 1, session.Input{Kind: session.AgentEvent, Agent: e}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want int) {
		t.Helper()
		err := st.Update(ctx, func(tx *store.Tx) error {
			got, err := remainingBackground(ctx, tx, 1, 3)
			if err == nil && got != want {
				t.Errorf("remaining %d, want %d", got, want)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Apply(ctx, 1, session.Input{Kind: session.Send, Key: "root"}); err != nil {
		t.Fatal(err)
	}
	emit(agent.Event{Kind: agent.SubagentStarted, ID: "child-a"})
	emit(agent.Event{Kind: agent.SubagentStarted, ID: "child-b"})
	emit(agent.Event{Kind: agent.TurnEnded, Status: agent.Failed, Reason: agent.APIError, Background: 3, Subagents: []string{"child-a", "child-b"}})
	check(3) // Two children plus one unidentifiable background task.
	emit(agent.Event{Kind: agent.SubagentEnded, ID: "unknown"})
	check(3)
	if err := m.Apply(ctx, 2, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Kind: agent.SubagentEnded, ID: "child-a", Seq: 1}}); err != nil {
		t.Fatal(err)
	}
	check(3) // Same thread, different session cannot release this child.
	emit(agent.Event{Kind: agent.SubagentEnded, ID: "child-a"})
	check(2)
	emit(agent.Event{Kind: agent.SubagentEnded, ID: "child-a"})
	check(2)
	// Restoring committed state needs no provider, process, retry, or new root turn.
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	var err error
	st, err = store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m.Store = st
	check(2)
	emit(agent.Event{Kind: agent.SubagentEnded, ID: "child-b"})
	check(1)
	emit(agent.Event{Kind: agent.SubagentStarted, ID: "child-b"})
	check(2)
	var turns, pending, background int
	var state, status, reason string
	if err := st.DB.QueryRow(`SELECT count(*) FROM turns`).Scan(&turns); err != nil {
		t.Fatal(err)
	}
	if err := st.DB.QueryRow(`SELECT count(*) FROM pending_inputs`).Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if err := st.DB.QueryRow(`SELECT s.state,t.status,t.reason,t.background FROM sessions s JOIN turns t ON t.session_id=s.id WHERE s.id=1`).Scan(&state, &status, &reason, &background); err != nil {
		t.Fatal(err)
	}
	if turns != 1 || pending != 0 || state != string(control.Idle) || status != session.Failure || reason != string(agent.APIError) || background != 3 {
		t.Fatalf("history/wake changed: %d %d %s %s %s %d", turns, pending, state, status, reason, background)
	}
}

func TestBackgroundChildrenEvidencePrepared1407(t *testing.T) {
	for _, tc := range []struct {
		name    string
		raw     string
		want    int
		wantErr bool
	}{
		{"legacy", `{"background":2}`, 2, false},
		{"missing", ``, 2, false},
		{"duplicate", `{"background":2,"subagents":["a","a"]}`, 2, true},
		{"empty", `{"background":2,"subagents":[""]}`, 2, true},
		{"mismatch", `{"background":1,"subagents":["a"]}`, 2, true},
		{"too many", `{"background":2,"subagents":["a","b","c"]}`, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			st, _, _ := childStore1407(t)
			if _, err := st.DB.Exec(`INSERT INTO turns(id,session_id,started_by,started_at,ended_at,status,background) VALUES(1,1,'caller',0,1,'failure',2)`); err != nil {
				t.Fatal(err)
			}
			err := st.Update(ctx, func(tx *store.Tx) error {
				// An older completion must not authorize release for the latest turn.
				for _, raw := range []string{`{"session":1,"turn":0,"background":2,"subagents":["a"]}`, tc.raw} {
					if raw == "" {
						continue
					}
					var d map[string]any
					if err := json.Unmarshal([]byte(raw), &d); err != nil {
						return err
					}
					d["by"], d["outcome"] = "caller", "failure"
					if _, ok := d["session"]; !ok {
						d["session"] = 1
						d["turn"] = 1
					}
					b, _ := json.Marshal(d)
					if _, err := tx.Append(ctx, control.Event{Thread: 1, Kind: "turn_ended", Data: b}); err != nil {
						return err
					}
				}
				if _, err := tx.Append(ctx, control.Event{Thread: 1, Kind: "subagent_ended", Data: json.RawMessage(`{"session":1,"id":"a"}`)}); err != nil {
					return err
				}
				got, err := remainingBackground(ctx, tx, 1, 2)
				if (err != nil) != tc.wantErr || got != tc.want {
					t.Errorf("got %d, %v", got, err)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// This calls the production query/reduction/timeout path, using only a private
// store and actual machine commits. No host, sleep, close, or input writer runs.
func TestBackgroundChildrenIntegrated1407(t *testing.T) {
	ctx := context.Background()
	st, _, m := childStore1407(t)
	m.Now = nil
	r := &Runner{Store: st}
	check := func(want int, stopped bool) {
		t.Helper()
		err := st.Update(ctx, func(tx *store.Tx) error {
			got, stop, err := r.background(ctx, tx, 1)
			if err == nil && (got != want || stop != stopped) {
				t.Errorf("background %d/%v, want %d/%v", got, stop, want, stopped)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	check(0, false) // Original no-row contract.
	if err := m.Apply(ctx, 1, session.Input{Kind: session.Send, Key: "root"}); err != nil {
		t.Fatal(err)
	}
	seq := uint64(0)
	emit := func(e agent.Event) {
		t.Helper()
		seq++
		e.Seq = seq
		if err := m.Apply(ctx, 1, session.Input{Kind: session.AgentEvent, Agent: e}); err != nil {
			t.Fatal(err)
		}
	}
	emit(agent.Event{Kind: agent.SubagentStarted, ID: "a"})
	emit(agent.Event{Kind: agent.SubagentStarted, ID: "b"})
	emit(agent.Event{Kind: agent.TurnEnded, Status: agent.Failed, Reason: agent.APIError, Background: 2, Subagents: []string{"a", "b"}})
	check(2, false)
	emit(agent.Event{Kind: agent.SubagentEnded, ID: "a"})
	check(1, false)
	check(1, false)
	emit(agent.Event{Kind: agent.SubagentEnded, ID: "a"})
	check(1, false)
	emit(agent.Event{Kind: agent.SubagentEnded, ID: "b"})
	check(0, false)
	emit(agent.Event{Kind: agent.SubagentStarted, ID: "b"})
	check(1, false)
	if _, err := st.DB.Exec(`UPDATE turns SET reason='interrupted',stopped_by='owner' WHERE session_id=1`); err != nil {
		t.Fatal(err)
	}
	check(1, true)
	if _, err := st.DB.Exec(`UPDATE sessions SET updated_at=0 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	check(0, true) // Existing failure timeout remains the final override.
	// A failed original Scan must retain its error, never invoke reconciliation.
	if _, err := st.DB.Exec(`UPDATE turns SET background='invalid' WHERE session_id=1`); err != nil {
		t.Fatal(err)
	}
	if err := st.Update(ctx, func(tx *store.Tx) error {
		_, _, err := r.background(ctx, tx, 1)
		if err == nil {
			t.Error("query failure was swallowed")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// A child spawned by a listed child after the root ended is not in the root's
// list; its committed start must keep the session's background work nonzero
// until its own end is committed.
func TestBackgroundChildrenStartedAfterRoot1407(t *testing.T) {
	ctx := context.Background()
	st, _, m := childStore1407(t)
	m.Now = nil
	r := &Runner{Store: st}
	check := func(want int) {
		t.Helper()
		err := st.Update(ctx, func(tx *store.Tx) error {
			got, _, err := r.background(ctx, tx, 1)
			if err == nil && got != want {
				t.Errorf("background %d, want %d", got, want)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Apply(ctx, 1, session.Input{Kind: session.Send, Key: "root"}); err != nil {
		t.Fatal(err)
	}
	seq := uint64(0)
	emit := func(e agent.Event) {
		t.Helper()
		seq++
		e.Seq = seq
		if err := m.Apply(ctx, 1, session.Input{Kind: session.AgentEvent, Agent: e}); err != nil {
			t.Fatal(err)
		}
	}
	emit(agent.Event{Kind: agent.SubagentStarted, ID: "a"})
	emit(agent.Event{Kind: agent.TurnEnded, Status: agent.Failed, Reason: agent.APIError, Background: 1, Subagents: []string{"a"}})
	check(1)
	emit(agent.Event{Kind: agent.SubagentStarted, ID: "b"}) // Spawned by a.
	check(2)
	emit(agent.Event{Kind: agent.SubagentEnded, ID: "a"})
	check(1) // b still runs.
	emit(agent.Event{Kind: agent.SubagentEnded, ID: "a"})
	check(1)
	emit(agent.Event{Kind: agent.SubagentEnded, ID: "b"})
	check(0)
	emit(agent.Event{Kind: agent.SubagentStarted, ID: "b"})
	check(1)
	emit(agent.Event{Kind: agent.SubagentEnded, ID: "b"})
	check(0)
}

// These are decoded machine transitions, not a new agent wire capture. A known
// child can reactivate after a root snapshot with no listed children, whether
// that snapshot counted no work or only unidentified background work.
func TestBackgroundChildrenEmptySnapshotReactivation1407(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int
	}{
		{"zero", 0},
		{"unidentified", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			st, _, m := childStore1407(t)
			m.Now = nil
			r := &Runner{Store: st}
			seq := uint64(0)
			emit := func(e agent.Event) {
				t.Helper()
				seq++
				e.Seq = seq
				if err := m.Apply(ctx, 1, session.Input{Kind: session.AgentEvent, Agent: e}); err != nil {
					t.Fatal(err)
				}
			}
			check := func(want int) {
				t.Helper()
				if err := st.Update(ctx, func(tx *store.Tx) error {
					got, _, err := r.background(ctx, tx, 1)
					if err == nil && got != want {
						t.Errorf("background %d, want %d", got, want)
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
			emit(agent.Event{Kind: agent.SubagentEnded, ID: "a"})
			emit(agent.Event{Kind: agent.TurnEnded, Status: agent.Failed, Reason: agent.APIError, Background: tc.count})
			check(tc.count)
			// Another session in the same thread cannot add or end this work.
			if err := m.Apply(ctx, 2, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 1, Kind: agent.SubagentStarted, ID: "a"}}); err != nil {
				t.Fatal(err)
			}
			check(tc.count)
			emit(agent.Event{Kind: agent.SubagentEnded, ID: "unknown"})
			check(tc.count)
			emit(agent.Event{Kind: agent.SubagentStarted, ID: "a"})
			check(tc.count + 1)
			emit(agent.Event{Kind: agent.SubagentStarted, ID: "a"})
			check(tc.count + 1)
			if err := m.Apply(ctx, 2, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 2, Kind: agent.SubagentEnded, ID: "a"}}); err != nil {
				t.Fatal(err)
			}
			check(tc.count + 1)
			emit(agent.Event{Kind: agent.SubagentEnded, ID: "a"})
			check(tc.count)
			emit(agent.Event{Kind: agent.SubagentEnded, ID: "a"})
			check(tc.count)
			emit(agent.Event{Kind: agent.SubagentStarted, ID: "a"})
			check(tc.count + 1)
			emit(agent.Event{Kind: agent.SubagentEnded, ID: "a"})
			check(tc.count)
		})
	}
}

func TestBackgroundChildrenEmptySnapshotEvidence1407(t *testing.T) {
	for _, tc := range []struct {
		name, evidence string
		count          int
		wantErr        bool
	}{
		{"missing-zero", "", 0, false},
		{"missing-positive", "", 1, false},
		{"inconsistent-zero", `{"background":1}`, 0, true},
		{"invalid-zero", `{"background":0,"subagents":["a"]}`, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			st, _, _ := childStore1407(t)
			if _, err := st.DB.Exec(`INSERT INTO turns(id,session_id,started_by,started_at,ended_at,status,background) VALUES(1,1,'caller',0,1,'completion',?)`, tc.count); err != nil {
				t.Fatal(err)
			}
			if err := st.Update(ctx, func(tx *store.Tx) error {
				if tc.evidence != "" {
					var data map[string]any
					if err := json.Unmarshal([]byte(tc.evidence), &data); err != nil {
						return err
					}
					data["session"], data["turn"] = 1, 1
					data["by"], data["outcome"] = "caller", "completion"
					raw, _ := json.Marshal(data)
					if _, err := tx.Append(ctx, control.Event{Thread: 1, Kind: "turn_ended", Data: raw}); err != nil {
						return err
					}
				}
				if _, err := tx.Append(ctx, control.Event{Thread: 1, Kind: "subagent_started", Data: json.RawMessage(`{"session":1,"id":"a"}`)}); err != nil {
					return err
				}
				got, err := remainingBackground(ctx, tx, 1, tc.count)
				if (err != nil) != tc.wantErr || got != tc.count {
					t.Errorf("background %d, %v; want %d, error=%v", got, err, tc.count, tc.wantErr)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
