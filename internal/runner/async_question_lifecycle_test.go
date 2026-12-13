package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// This fixture owns only an isolated SQLite store: no runner loop, host client,
// command, process, terminal, remote connection or synthetic PID is created.
func asyncQuestionDB1111(t *testing.T, completed bool) (*Runner, *store.Store) {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if _, err := st.DB.Exec(`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'fixture','question','owner','idle',0,0);
INSERT INTO sessions(id,thread_id,agent,state,agent_session_id,first_input,created_at,updated_at) VALUES(1,1,'fake','idle','fresh','',0,0)`); err != nil {
		t.Fatal(err)
	}
	r := &Runner{Store: st, Machine: &session.Machine{Store: st}, Root: root}
	for _, in := range []session.Input{
		{Kind: session.Send, Key: "fixture-input", Principal: "owner"},
		{Kind: session.AgentEvent, Agent: agent.Event{Seq: 1, Kind: agent.Request, Request: &agent.RequestInfo{ID: "q", NonBlocking: true}}},
	} {
		if err := r.Machine.Apply(t.Context(), 1, in); err != nil {
			t.Fatal(err)
		}
	}
	if completed {
		if err := r.Machine.Apply(t.Context(), 1, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 2, Kind: agent.TurnEnded}}); err != nil {
			t.Fatal(err)
		}
	}
	return r, st
}

func TestAsyncQuestionGuardPrepared1111(t *testing.T) {
	r, st := asyncQuestionDB1111(t, true)
	check := func(sid int64, want bool) {
		t.Helper()
		if err := st.Update(t.Context(), func(tx *store.Tx) error {
			got, err := hasOpenQuestionTx(t.Context(), tx, sid)
			if err != nil {
				return err
			}
			if got != want {
				t.Errorf("session %d guard=%t, want %t", sid, got, want)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	check(1, true)
	check(2, false) // Another session's question must not lock this session.
	if err := r.Machine.Apply(t.Context(), 1, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 3, Kind: agent.RequestWithdrawn, Request: &agent.RequestInfo{ID: "q"}}}); err != nil {
		t.Fatal(err)
	}
	check(1, false)
	if err := r.Machine.Apply(t.Context(), 1, session.Input{Kind: session.Send, Key: "approval"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Machine.Apply(t.Context(), 1, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 4, Kind: agent.Request, Request: &agent.RequestInfo{ID: "approval", Approval: true}}}); err != nil {
		t.Fatal(err)
	}
	check(1, true)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := st.Update(t.Context(), func(tx *store.Tx) error {
		_, err := hasOpenQuestionTx(cancelled, tx, 1)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("failed query must not mean no question: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// The existing Shut callback deliberately stops execution inside the DB
// transaction before Machine.Close or any operational host/PID path. Missing
// protection must fail at this boundary, rather than touching a real host.
func TestAsyncQuestionCloseIntegration1111(t *testing.T) {
	r, st := asyncQuestionDB1111(t, true)
	reachedClose := false
	stop := errors.New("fixture: close boundary reached without question guard")
	err := r.Shut(t.Context(), 1, "fixture", func(*store.Tx) error {
		reachedClose = true
		return stop
	})
	if !errors.Is(err, session.ErrRefused) || reachedClose {
		t.Errorf("open question did not refuse Close before side effects: reached=%t err=%v", reachedClose, err)
	}
	var state string
	if err := st.DB.QueryRow(`SELECT state FROM sessions WHERE id=1`).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != string(control.Idle) {
		t.Errorf("refused close changed state: %s", state)
	}
}

func TestAsyncQuestionFreshConversationIntegration1111(t *testing.T) {
	r, st := asyncQuestionDB1111(t, true)
	if _, err := st.DB.Exec(`UPDATE sessions SET set_aside='previous' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	slept := false
	err := st.Update(t.Context(), func(tx *store.Tx) error {
		return r.endAside(t.Context(), tx, &live{id: 1}, batch{events: []agent.Event{{Kind: agent.TurnEnded}}}, &slept)
	})
	if err != nil {
		t.Fatal(err)
	}
	var state, conversation string
	if err := st.DB.QueryRow(`SELECT state, agent_session_id FROM sessions WHERE id=1`).Scan(&state, &conversation); err != nil {
		t.Fatal(err)
	}
	if slept || state != string(control.Idle) || conversation != "fresh" {
		t.Errorf("fresh conversation with an unanswered question was discarded: slept=%t state=%s conversation=%s", slept, state, conversation)
	}
}

func TestAsyncQuestionFreshConversationReleasedPrepared1111(t *testing.T) {
	r, st := asyncQuestionDB1111(t, true)
	if _, err := st.DB.Exec(`UPDATE sessions SET set_aside='previous' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if err := r.Machine.Apply(t.Context(), 1, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 3, Kind: agent.RequestWithdrawn, Request: &agent.RequestInfo{ID: "q"}}}); err != nil {
		t.Fatal(err)
	}
	slept := false
	if err := st.Update(t.Context(), func(tx *store.Tx) error {
		return r.endAside(t.Context(), tx, &live{id: 1}, batch{events: []agent.Event{{Kind: agent.RequestWithdrawn}}}, &slept)
	}); err != nil {
		t.Fatal(err)
	}
	var state, conversation string
	if err := st.DB.QueryRow(`SELECT state, agent_session_id FROM sessions WHERE id=1`).Scan(&state, &conversation); err != nil {
		t.Fatal(err)
	}
	if !slept || state != string(control.Asleep) || conversation != "previous" {
		t.Errorf("withdrawn question kept fresh conversation unnecessarily: slept=%t state=%s conversation=%s", slept, state, conversation)
	}
}

// Exercise the actual unchanged refusal consumer against existing caller_turn
// records. A joining answer must store zero; an answer owning a new turn must
// still fail that turn on rejection. Producer integration is tested in core.
func TestAsyncAnswerRefusalPrepared1111(t *testing.T) {
	for _, ownsTurn := range []bool{false, true} {
		name := "joining"
		if ownsTurn {
			name = "new-turn"
		}
		t.Run(name, func(t *testing.T) {
			r, st := asyncQuestionDB1111(t, ownsTurn)
			if err := r.Machine.Apply(t.Context(), 1, session.Input{Kind: session.Answer, Request: "q", Principal: "owner", Key: "fixture-answer"}); err != nil {
				t.Fatal(err)
			}
			var turn int64
			if err := st.DB.QueryRow(`SELECT id FROM turns WHERE session_id=1 AND ended_at IS NULL`).Scan(&turn); err != nil {
				t.Fatal(err)
			}
			owned := int64(0)
			if ownsTurn {
				owned = turn
			}
			res, err := st.DB.Exec(`INSERT INTO pending_inputs(session_id,request,data,caller_turn) VALUES(1,'q','{}',?)`, owned)
			if err != nil {
				t.Fatal(err)
			}
			pending, err := res.LastInsertId()
			if err != nil {
				t.Fatal(err)
			}
			if err := r.refusePendingAnswer(1, pending); err != nil {
				t.Fatal(err)
			}
			var state string
			var open, pendingRows int
			if err := st.DB.QueryRow(`SELECT state FROM sessions WHERE id=1`).Scan(&state); err != nil {
				t.Fatal(err)
			}
			if err := st.DB.QueryRow(`SELECT count(*) FROM turns WHERE id=? AND ended_at IS NULL`, turn).Scan(&open); err != nil {
				t.Fatal(err)
			}
			if err := st.DB.QueryRow(`SELECT count(*) FROM pending_inputs WHERE id=?`, pending).Scan(&pendingRows); err != nil {
				t.Fatal(err)
			}
			if pendingRows != 0 || (ownsTurn && (open != 0 || state != string(control.Idle))) || (!ownsTurn && (open != 1 || state != string(control.Running))) {
				t.Fatalf("refusal ownership violated: owns=%t open=%d state=%s pending=%d", ownsTurn, open, state, pendingRows)
			}
		})
	}
}
