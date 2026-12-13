package core

import (
	"context"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
)

// An approved interrupt of a turn whose non-blocking question is open
// interrupts that turn and gives the reason as the approval's marked input;
// it does not answer the question, and it is recorded interrupted only
// because the turn was interrupted (#1995).
func TestApprovedInterruptWithOpenNonBlockingQuestion1995(t *testing.T) {
	ctx := context.Background()
	f, _, sid, _, req := approvalFixture(t)
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{
		ID: "colour", Text: "Which colour?", NonBlocking: true,
	}})
	before := f.runner.Calls()
	if err := f.owner.Answer(ctx, req, control.Answer{Choices: []string{"approve"}}); err != nil {
		t.Fatal(err)
	}
	calls := strings.TrimPrefix(f.runner.Calls(), before)
	if strings.Contains(calls, "answer colour") {
		t.Fatalf("the approved interrupt answered the question: %q", calls)
	}
	if strings.Count(calls, "interrupt") != 1 || !strings.Contains(calls, "deliver supervisor\nurgent") {
		t.Fatalf("runner calls: %q, want one interrupt and the marked reason", calls)
	}
	if s := requestState(t, f, "colour"); s != "open" {
		t.Errorf("the question is %s; only the agent withdraws it when its turn is interrupted", s)
	}
	var answers int
	if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM pending_inputs WHERE session_id = ? AND request = 'colour'`, sid).Scan(&answers); err != nil || answers != 0 {
		t.Errorf("the reason was kept as %d answers to the question: %v", answers, err)
	}
	if s := approvalState(t, f, req); s != "interrupted" {
		t.Errorf("approval state %s, want interrupted", s)
	}
}

// A person's own Send with busy Interrupt while a non-blocking question is
// open still answers it and interrupts nothing (#1111); only an approved
// interrupt does not (#1995).
func TestInterruptSendWithOpenNonBlockingQuestionAnswers1995(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, fakeOwner{})
	id, sid := f.running(t, "question")
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{
		ID: "colour", Text: "Which colour?", NonBlocking: true,
	}})
	before := f.runner.Calls()
	if err := f.owner.Send(ctx, id, "reply", control.Input{Text: "green"}, control.Interrupt); err != nil {
		t.Fatal(err)
	}
	calls := strings.TrimPrefix(f.runner.Calls(), before)
	if !strings.Contains(calls, "answer colour") || strings.Contains(calls, "interrupt") {
		t.Fatalf("runner calls: %q, want the answer and no interrupt", calls)
	}
	if s := requestState(t, f, "colour"); s != "answered" {
		t.Fatalf("the question is %s, want answered", s)
	}
}
