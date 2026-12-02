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
			position := questionOpening(t, f, req)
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
			if err := answer.AnswerInput(t.Context(), req, position, control.Input{Text: "answer A"}); !errors.Is(err, control.ErrStopped) {
				t.Fatalf("blocked: %v", err)
			}
			if count(t, f.core.Store, "machine_held_actions") != 0 || count(t, f.core.Store, "events") != before || requestState(t, f, "q1") != "open" {
				t.Fatal("blocked input was admitted")
			}
			blocked = false
			if err := answer.AnswerInput(t.Context(), req, position, control.Input{Text: "answer A"}); err != nil {
				t.Fatal(err)
			}
			if err := answer.AnswerInput(t.Context(), req, position, control.Input{Text: "different duplicate"}); err != nil {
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
		if err := f.core.As(caller).(control.QuestionInputAnswerer).AnswerInput(t.Context(), session.RequestHandle(sid, "q1"), questionOpening(t, f, session.RequestHandle(sid, "q1")), control.Input{Text: "no"}); err == nil {
			t.Fatal("unauthorized reply accepted")
		}
	}
	if hooks.n.Load() != 0 || requestState(t, f, "q1") != "open" {
		t.Fatal("unauthorized reply ran gate or answered")
	}
}

func TestQuestionInputRejectsAgentApproval(t *testing.T) {
	for _, mode := range []string{"initial", "during hook local", "during hook away", "held then changed"} {
		t.Run(mode, func(t *testing.T) {
			var f *fixture
			var sid int64
			if mode == "during hook local" {
				f = newFixture(t, fakeOwner{})
				_, sid = f.running(t, "worker")
			} else {
				f, _, sid, _ = awayFixture(t)
			}
			f.agentEvent(t, sid, 2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "first?", Approval: mode == "initial"}})
			f.runner.calls = nil
			changeToApproval := func() {
				f.agentEvent(t, sid, 3, agent.Event{Kind: agent.RequestWithdrawn, Request: &agent.RequestInfo{ID: "q1"}})
				f.agentEvent(t, sid, 4, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "permission?", Approval: true}})
			}
			calls := 0
			f.core.Hooks = changingQuestionHooks{run: func(c control.HookCall) control.HookResult {
				calls++
				if mode == "during hook local" || mode == "during hook away" {
					changeToApproval()
				}
				return control.HookResult{}
			}}
			answer := f.owner.(control.QuestionInputAnswerer)
			req := session.RequestHandle(sid, "q1")
			position := questionOpening(t, f, req)
			before := count(t, f.core.Store, "pending_inputs")
			err := answer.AnswerInput(t.Context(), req, position, control.Input{Text: "typed text"})
			if mode == "held then changed" {
				if err != nil {
					t.Fatal(err)
				}
				changeToApproval()
				restartAwayCore(t, f)
				awayReady(t, f, sid)
				if err := f.core.DispatchHeld(t.Context()); err != nil {
					t.Fatal(err)
				}
				var state string
				f.core.Store.DB.QueryRow(`SELECT state FROM machine_held_actions`).Scan(&state)
				if state != "refused" {
					t.Fatalf("changed approval receipt=%s", state)
				}
			} else {
				if err == nil {
					t.Fatal("typed route admitted agent approval")
				}
				if count(t, f.core.Store, "machine_held_actions") != 0 {
					t.Fatal("approval admitted durably")
				}
			}
			if mode == "initial" && calls != 0 {
				t.Fatalf("approval ran %d input hooks", calls)
			}
			if count(t, f.core.Store, "pending_inputs") != before || requestState(t, f, "q1") != "open" || len(f.runner.calls) != 0 {
				t.Fatalf("approval changed: state=%s calls=%v", requestState(t, f, "q1"), f.runner.calls)
			}
		})
	}
}

func TestQuestionInputRejectsReopenedOrdinaryQuestion(t *testing.T) {
	for _, mode := range []string{"during hook local", "during hook away", "held then changed"} {
		t.Run(mode, func(t *testing.T) {
			var f *fixture
			var sid int64
			if mode == "during hook local" {
				f = newFixture(t, fakeOwner{})
				_, sid = f.running(t, "worker")
			} else {
				f, _, sid, _ = awayFixture(t)
			}
			f.agentEvent(t, sid, 2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "first?", Approval: mode == "initial"}})
			f.runner.calls = nil
			replaceQuestion := func() {
				f.agentEvent(t, sid, 3, agent.Event{Kind: agent.RequestWithdrawn, Request: &agent.RequestInfo{ID: "q1"}})
				f.agentEvent(t, sid, 4, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "replacement?", Approval: false}})
			}
			calls := 0
			f.core.Hooks = changingQuestionHooks{run: func(c control.HookCall) control.HookResult {
				calls++
				if mode == "during hook local" || mode == "during hook away" {
					replaceQuestion()
				}
				return control.HookResult{}
			}}
			answer := f.owner.(control.QuestionInputAnswerer)
			req := session.RequestHandle(sid, "q1")
			position := questionOpening(t, f, req)
			before := count(t, f.core.Store, "pending_inputs")
			err := answer.AnswerInput(t.Context(), req, position, control.Input{Text: "typed text"})
			if mode == "held then changed" {
				if err != nil {
					t.Fatal(err)
				}
				replaceQuestion()
				restartAwayCore(t, f)
				awayReady(t, f, sid)
				if err := f.core.DispatchHeld(t.Context()); err != nil {
					t.Fatal(err)
				}
				var state string
				f.core.Store.DB.QueryRow(`SELECT state FROM machine_held_actions`).Scan(&state)
				if state != "refused" {
					t.Fatalf("changed question receipt=%s", state)
				}
			} else {
				if err == nil {
					t.Fatal("typed route admitted agent question")
				}
				if count(t, f.core.Store, "machine_held_actions") != 0 {
					t.Fatal("question admitted durably")
				}
			}
			if mode == "initial" && calls != 0 {
				t.Fatalf("question ran %d input hooks", calls)
			}
			if count(t, f.core.Store, "pending_inputs") != before || requestState(t, f, "q1") != "open" || len(f.runner.calls) != 0 {
				t.Fatalf("question changed: state=%s calls=%v", requestState(t, f, "q1"), f.runner.calls)
			}
		})
	}
}

func questionOpening(t *testing.T, f *fixture, req control.RequestID) int64 {
	t.Helper()
	var position int64
	if err := f.core.Store.DB.QueryRow(`SELECT max(pos) FROM events WHERE kind='request' AND json_extract(data,'$.request')=?`, string(req)).Scan(&position); err != nil {
		t.Fatal(err)
	}
	return position
}

func TestQuestionInputReusedHandleHasIndependentReceipts(t *testing.T) {
	f, _, sid, _ := awayFixture(t)
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "A?"}})
	req := session.RequestHandle(sid, "q1")
	first := questionOpening(t, f, req)
	answer := f.owner.(control.QuestionInputAnswerer)
	hooks := &countHooks{}
	f.core.Hooks = hooks
	if err := answer.AnswerInput(t.Context(), req, first, control.Input{Text: "A"}); err != nil {
		t.Fatal(err)
	}
	f.agentEvent(t, sid, 3, agent.Event{Kind: agent.RequestWithdrawn, Request: &agent.RequestInfo{ID: "q1"}})
	f.agentEvent(t, sid, 4, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "B?"}})
	second := questionOpening(t, f, req)
	if err := answer.AnswerInput(t.Context(), req, second, control.Input{Text: "B"}); err != nil {
		t.Fatal(err)
	}
	if count(t, f.core.Store, "machine_held_actions") != 2 || hooks.n.Load() != 2 {
		t.Fatal("replacement answer suppressed by old receipt")
	}
	restartAwayCore(t, f)
	awayReady(t, f, sid)
	if err := f.core.DispatchHeld(t.Context()); err != nil {
		t.Fatal(err)
	}
	var refused, dispatched int
	f.core.Store.DB.QueryRow(`SELECT count(*) FROM machine_held_actions WHERE state='refused'`).Scan(&refused)
	f.core.Store.DB.QueryRow(`SELECT count(*) FROM machine_held_actions WHERE state='dispatched'`).Scan(&dispatched)
	if refused != 1 || dispatched != 1 || len(f.runner.calls) != 1 || requestState(t, f, "q1") != "answered" {
		t.Fatalf("receipts refused=%d dispatched=%d calls=%v", refused, dispatched, f.runner.calls)
	}
}
