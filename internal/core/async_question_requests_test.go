package core

import (
	"errors"
	"fmt"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
)

// This public-API regression intentionally fails until Thread's withheld
// Waiting-only request enumeration is integrated. It uses the real session
// machine and store with the existing fake runner; no agent or host runs.
func TestAsyncQuestionRequestsIntegration1111(t *testing.T) {
	for _, completed := range []bool{false, true} {
		for _, noText := range []bool{false, true} {
			t.Run(fmt.Sprintf("completed=%t/noText=%t", completed, noText), func(t *testing.T) {
				ctx := t.Context()
				f := newFixture(t, fakeOwner{})
				id, sid := f.running(t, "question")
				f.agentEvent(t, sid, 2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{
					ID: "colour", Text: "Which colour?", Choices: []string{"blue", "green"}, NonBlocking: true,
				}})
				wantState := control.Running
				if completed {
					f.agentEvent(t, sid, 3, agent.Event{Kind: agent.TurnEnded})
					wantState = control.Idle
				}
				caller := control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead | control.OpAnswer, NoText: noText}
				api := f.core.As(caller)
				d, err := api.Thread(ctx, id, 0, 0)
				if err != nil {
					t.Fatal(err)
				}
				if d.State != wantState {
					t.Errorf("question changed actual activity: %s, want %s", d.State, wantState)
				}
				handle := session.RequestHandle(sid, "colour")
				if len(d.Requests) != 1 || d.Requests[0].ID != handle {
					t.Errorf("open question missing from %s ThreadDetail: %+v", wantState, d.Requests)
				} else if noText {
					if d.Requests[0].Text != "" || len(d.Requests[0].Choices) != 0 {
						t.Errorf("NoText leaked question text/options: %+v", d.Requests[0])
					}
				} else if d.Requests[0].Text != "Which colour?" || len(d.Requests[0].Choices) != 2 || d.Requests[0].Choices[1].Token != "green" {
					t.Errorf("question controls lost their content: %+v", d.Requests[0])
				}
				for _, denied := range []control.Caller{
					{Principal: "owner", Scopes: []string{"elsewhere"}, May: control.OpRead | control.OpAnswer},
					{Principal: "owner", Scopes: []string{"s"}},
				} {
					other := f.core.As(denied)
					if got, err := other.Thread(ctx, id, 0, 0); err == nil || len(got.Requests) != 0 {
						t.Errorf("unauthorized Thread exposed question: %+v, %v", got.Requests, err)
					}
					if err := other.Answer(ctx, handle, control.Answer{Text: "green"}); err == nil {
						t.Error("unauthorized answer was accepted")
					}
				}
				// Submit exactly the same opaque handle the button must retain.
				if err := api.Answer(ctx, handle, control.Answer{Choices: []string{"green"}}); err != nil {
					t.Fatal(err)
				}
				if err := api.Answer(ctx, handle, control.Answer{Text: "again"}); !errors.Is(err, ErrNotOpen) {
					t.Errorf("answered question accepted twice: %v", err)
				}
				d, err = api.Thread(ctx, id, 0, 0)
				if err != nil || len(d.Requests) != 0 {
					t.Errorf("answered question still exposed: %+v, %v", d.Requests, err)
				}
			})
		}
	}
}
