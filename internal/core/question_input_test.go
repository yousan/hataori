package core

import (
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
)

func TestQuestionInputGateKeepsHeldIdentityAndRunsOnce(t *testing.T) {
	for _, change := range []string{"unchanged", "withdrawn", "revoked"} {
		t.Run(change, func(t *testing.T) {
			f, _, sid, revoked := awayFixture(t)
			f.agentEvent(t, sid, 2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "first?"}})
			req := session.RequestHandle(sid, "q1")
			var calls int
			blocked := true
			f.core.Hooks = changingQuestionHooks{run: func(c control.HookCall) control.HookResult {
				calls++
				if c.Point != PointBeforeAgentRun || c.Text != "answer A" {
					t.Errorf("hook: %+v", c)
				}
				return control.HookResult{Stopped: blocked, By: "policy"}
			}}
			answer := f.owner.(control.QuestionInputAnswerer)
			before := count(t, f.core.Store, "events")
			if err := answer.AnswerInput(t.Context(), req, control.Input{Text: "answer A"}); !errors.Is(err, control.ErrStopped) {
				t.Fatalf("blocked: %v", err)
			}
			if count(t, f.core.Store, "machine_held_actions") != 0 || count(t, f.core.Store, "events") != before || requestState(t, f, "q1") != "open" {
				t.Fatal("blocked input was admitted")
			}
			blocked = false
			if err := answer.AnswerInput(t.Context(), req, control.Input{Text: "answer A"}); err != nil {
				t.Fatal(err)
			}
			if err := answer.AnswerInput(t.Context(), req, control.Input{Text: "different duplicate"}); err != nil {
				t.Fatal(err)
			}
			if calls != 2 || count(t, f.core.Store, "machine_held_actions") != 1 {
				t.Fatalf("calls=%d receipts=%d", calls, count(t, f.core.Store, "machine_held_actions"))
			}
			restartAwayCore(t, f)
			f.core.Hooks = changingQuestionHooks{run: func(c control.HookCall) control.HookResult {
				t.Error("accepted hook repeated on replay")
				return control.HookResult{}
			}}
			if change == "withdrawn" {
				f.agentEvent(t, sid, 3, agent.Event{Kind: agent.RequestWithdrawn, Request: &agent.RequestInfo{ID: "q1"}})
				f.agentEvent(t, sid, 4, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "q2", Text: "second?"}})
			} else if change == "revoked" {
				*revoked = true
			}
			awayReady(t, f, sid)
			if err := f.core.DispatchHeld(t.Context()); err != nil {
				t.Fatal(err)
			}
			if change == "unchanged" {
				if requestState(t, f, "q1") != "answered" || len(f.runner.calls) != 1 {
					t.Fatalf("state=%s calls=%v", requestState(t, f, "q1"), f.runner.calls)
				}
			} else if len(f.runner.calls) != 0 {
				t.Fatalf("stale/revoked reply dispatched: %v", f.runner.calls)
			}
		})
	}
}

func TestQuestionInputAuthorizationPrecedesGate(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	_, sid := f.running(t, "t1")
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "first?"}})
	hooks := &countHooks{}
	f.core.Hooks = hooks
	for _, caller := range []control.Caller{
		{Principal: "guest", Scopes: []string{"s"}, May: control.OpAnswer},
		{Principal: "owner", Scopes: []string{"other"}, May: control.OpAnswer},
		{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead},
	} {
		if err := f.core.As(caller).(control.QuestionInputAnswerer).AnswerInput(t.Context(), session.RequestHandle(sid, "q1"), control.Input{Text: "no"}); err == nil {
			t.Fatal("unauthorized reply accepted")
		}
	}
	if hooks.n.Load() != 0 || requestState(t, f, "q1") != "open" {
		t.Fatal("unauthorized reply ran gate or answered")
	}
}
