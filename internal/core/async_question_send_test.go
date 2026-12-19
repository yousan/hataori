package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
)

// A message sent to a thread whose non-blocking question is open answers
// that question while the thread runs or is idle, as it does while the
// thread waits: chat shows such a question as "answered by the next
// message" (#1111). An answer joining the running turn does not own it.
func TestAsyncQuestionSendAnswers1111(t *testing.T) {
	for _, completed := range []bool{false, true} {
		t.Run(fmt.Sprintf("completed=%t", completed), func(t *testing.T) {
			ctx := context.Background()
			f := newFixture(t, fakeOwner{})
			id, sid := f.running(t, "question")
			f.agentEvent(t, sid, 2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{
				ID: "colour", Text: "Which colour?", NonBlocking: true,
			}})
			if completed {
				f.agentEvent(t, sid, 3, agent.Event{Kind: agent.TurnEnded})
			}

			// A caller that may not answer still gives ordinary input.
			waker := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead | control.OpSend, NoAnswer: true})
			if completed {
				if err := waker.Send(ctx, id, "wake", control.Input{Text: "digest"}, control.Refuse); err != nil {
					t.Fatalf("a NoAnswer send to an idle thread: %v", err)
				}
				if s := requestState(t, f, "colour"); s != "open" {
					t.Fatalf("a NoAnswer send left the question %s", s)
				}
				f.agentEvent(t, sid, 4, agent.Event{Kind: agent.TurnEnded})
			}

			if !completed {
				// Into a running turn an answer goes only with Deliver, and
				// never from a caller that refuses busy threads, such as the
				// supervisor (#1111).
				supervisor := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpRead | control.OpSend, RefuseBusy: true})
				for _, c := range []struct {
					api  control.API
					busy control.Busy
				}{{supervisor, control.Deliver}, {supervisor, control.Interrupt}, {f.owner, control.Refuse}} {
					calls := f.runner.Calls()
					if err := c.api.Send(ctx, id, fmt.Sprintf("refused-%d", c.busy), control.Input{Text: "green"}, c.busy); !errors.Is(err, ErrBusy) {
						t.Errorf("busy %d into the running turn: %v, want ErrBusy", c.busy, err)
					}
					if got := strings.TrimPrefix(f.runner.Calls(), calls); got != "" {
						t.Errorf("a refused answer reached the runner: %q", got)
					}
					if s := requestState(t, f, "colour"); s != "open" {
						t.Fatalf("a refused answer left the question %s", s)
					}
					var pending int
					if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM pending_inputs WHERE session_id = ? AND request = 'colour'`, sid).Scan(&pending); err != nil || pending != 0 {
						t.Errorf("a refused answer left %d pending rows: %v", pending, err)
					}
				}
			}

			calls := f.runner.Calls()
			if err := f.owner.Send(ctx, id, "reply", control.Input{Text: "green"}, control.Deliver); err != nil {
				t.Fatalf("the typed reply: %v", err)
			}
			if s := requestState(t, f, "colour"); s != "answered" {
				t.Fatalf("the typed reply left the question %s", s)
			}
			if got := strings.TrimPrefix(f.runner.Calls(), calls); !strings.Contains(got, "answer colour") || strings.Contains(got, "deliver") {
				t.Fatalf("the typed reply reached the runner as %q, want the answer", got)
			}
			var owned int64
			if err := f.core.Store.DB.QueryRow(`SELECT caller_turn FROM pending_inputs WHERE session_id = ? AND request = 'colour'`, sid).Scan(&owned); err != nil {
				t.Fatal(err)
			}
			if !completed && owned != 0 {
				t.Errorf("the reply owns the running turn %d it joined", owned)
			}
			if completed && owned == 0 {
				t.Error("the reply does not own the turn it started")
			}
			d, err := f.owner.Thread(ctx, id, 0, 0)
			if err != nil || len(d.Requests) != 0 {
				t.Errorf("answered question still listed: %+v, %v", d.Requests, err)
			}
		})
	}
}

// A proposed send to a thread with an open non-blocking question answers
// that question once approved, as one to a waiting thread does (#1111).
func TestAsyncQuestionProposedAnswer1111(t *testing.T) {
	ctx := context.Background()
	f, proposer, asksIn, _ := proposalFixture(t)
	target, sid := f.running(t, "target2")
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{
		ID: "colour", Text: "Which colour?", NonBlocking: true,
	}})
	f.agentEvent(t, sid, 3, agent.Event{Kind: agent.TurnEnded})
	proposalOf(t, proposer.Send(ctx, target, "k", control.Input{Text: "green"}, control.Refuse))
	d, err := f.owner.Thread(ctx, asksIn, 0, 0)
	if err != nil || len(d.Requests) != 1 || d.Requests[0].Kind != control.Approval {
		t.Fatalf("requests: %+v %v", d.Requests, err)
	}
	if err := f.owner.Answer(ctx, d.Requests[0].ID, control.Answer{Choices: []string{"approve"}}); err != nil {
		t.Fatal(err)
	}
	if s := requestState(t, f, "colour"); s != "answered" {
		t.Fatalf("the approved proposal left the question %s", s)
	}
	if calls := f.runner.Calls(); !strings.Contains(calls, "answer colour") {
		t.Fatalf("runner calls: %s", calls)
	}
}

// A proposal that answers a non-blocking question and is approved while the
// thread runs is not given to the running turn: its outcome is busy (#1111).
func TestAsyncQuestionProposedAnswerWhileRunning1111(t *testing.T) {
	ctx := context.Background()
	f, proposer, asksIn, _ := proposalFixture(t)
	target, sid := f.running(t, "target2")
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{
		ID: "colour", Text: "Which colour?", NonBlocking: true,
	}})
	proposalOf(t, proposer.Send(ctx, target, "k", control.Input{Text: "green"}, control.Refuse))
	d, err := f.owner.Thread(ctx, asksIn, 0, 0)
	if err != nil || len(d.Requests) != 1 || d.Requests[0].Kind != control.Approval {
		t.Fatalf("requests: %+v %v", d.Requests, err)
	}
	calls := f.runner.Calls()
	if err := f.owner.Answer(ctx, d.Requests[0].ID, control.Answer{Choices: []string{"approve"}}); err != nil {
		t.Fatal(err)
	}
	if s := requestState(t, f, "colour"); s != "open" {
		t.Fatalf("the approved proposal left the question %s", s)
	}
	if got := strings.TrimPrefix(f.runner.Calls(), calls); strings.Contains(got, "answer colour") {
		t.Fatalf("the approved proposal reached the running turn: %q", got)
	}
	ev := eventsOf(t, f, asksIn, "proposal_answered")
	if len(ev) != 1 || !strings.Contains(ev[0], `"outcome":"busy"`) {
		t.Fatalf("proposal_answered: %v", ev)
	}
}
