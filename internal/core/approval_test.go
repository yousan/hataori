package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

func TestApprovalInterruptOnce(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, fakeOwner{key: "chat"})
	f.core.People = people.New([]people.Person{{Name: "sv", IDs: []string{"supervisor:s"}}}, "owner", map[string][]string{"s": {"sv"}})
	askerThread, _ := f.running(t, "asker")
	target, _ := f.running(t, "target")
	asker := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpAsk, AsksIn: askerThread, Mark: "supervisor"})
	if _, err := asker.AskInterrupt(ctx, askerThread, "self", "urgent"); !errors.Is(err, control.ErrForbidden) {
		t.Fatalf("ask to interrupt own thread: %v", err)
	}
	req, err := asker.AskInterrupt(ctx, target, "key", "urgent")
	if err != nil {
		t.Fatal(err)
	}
	again, err := asker.AskInterrupt(ctx, target, "different-key", "different")
	if err != nil || again != req {
		t.Fatalf("repeated ask: %q %v", again, err)
	}
	d, err := f.owner.Thread(ctx, askerThread, 0, 0)
	if err != nil || len(d.Requests) != 1 || d.Requests[0].ID != req {
		t.Fatalf("requests: %+v %v", d.Requests, err)
	}
	self := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpAnswer})
	if err := self.Answer(ctx, req, control.Answer{Allow: true}); !errors.Is(err, control.ErrForbidden) {
		t.Fatalf("self approval: %v", err)
	}
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := f.owner.Answer(ctx, req, control.Answer{Choices: []string{"approve"}})
			if err != nil && !errors.Is(err, ErrNotOpen) {
				t.Errorf("answer: %v", err)
			}
		}()
	}
	wg.Wait()
	calls := f.runner.Calls()
	if strings.Count(calls, "interrupt") != 1 || strings.Count(calls, "deliver supervisor\nurgent") != 1 {
		t.Fatalf("runner calls: %s", calls)
	}
	if got := count(t, f.core.Store, "approvals"); got != 1 {
		t.Fatalf("approval rows: %d", got)
	}
}

func TestApprovalCannotInterruptLaterTurn(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, fakeOwner{key: "chat"})
	f.core.People = people.New([]people.Person{{Name: "sv", IDs: []string{"supervisor:s"}}}, "owner", map[string][]string{"s": {"sv"}})
	askerThread, _ := f.running(t, "asker")
	target, sid := f.running(t, "target")
	asker := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpAsk, AsksIn: askerThread})
	req, err := asker.AskInterrupt(ctx, target, "key", "urgent")
	if err != nil {
		t.Fatal(err)
	}
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnStarted})
	f.agentEvent(t, sid, 3, agent.Event{Kind: agent.TurnEnded})
	if _, err := asker.AskInterrupt(ctx, target, "idle", "urgent"); !errors.Is(err, session.ErrRefused) {
		t.Fatalf("idle ask: %v", err)
	}
	if err := f.owner.Send(ctx, target, "new-turn", control.Input{Text: "new"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	before := f.runner.Calls()
	if err := f.owner.Answer(ctx, req, control.Answer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if got := f.runner.Calls(); got != before {
		t.Fatalf("old approval reached later turn: %s", got)
	}
	var state string
	if err := f.core.Store.DB.QueryRow(`SELECT state FROM approvals WHERE handle = ?`, req).Scan(&state); err != nil || state != "ended" {
		t.Fatalf("state %q: %v", state, err)
	}
}

func TestApprovalAlreadyInterruptedTurn(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, fakeOwner{key: "chat"})
	f.core.People = people.New([]people.Person{{Name: "sv", IDs: []string{"supervisor:s"}}}, "owner", map[string][]string{"s": {"sv"}})
	askerThread, _ := f.running(t, "asker")
	target, _ := f.running(t, "target")
	asker := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpAsk, AsksIn: askerThread})
	first, err := asker.AskInterrupt(ctx, target, "first", "urgent")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.owner.Answer(ctx, first, control.Answer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	second, err := asker.AskInterrupt(ctx, target, "second", "urgent")
	if err != nil || second == first {
		t.Fatalf("second request %q: %v", second, err)
	}
	if err := f.owner.Answer(ctx, second, control.Answer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := f.core.Store.DB.QueryRow(`SELECT state FROM approvals WHERE handle = ?`, second).Scan(&state); err != nil || state != "ended" {
		t.Fatalf("state %q: %v", state, err)
	}
	if calls := f.runner.Calls(); strings.Count(calls, "interrupt") != 1 {
		t.Fatalf("runner calls: %s", calls)
	}
}

// #493: the asked turn ends, and the next one starts, after the approval
// took the reason and before the interrupt. The next turn keeps running:
// nothing is interrupted, and the outcome is ended. The reason, taken while
// the asked turn ran, is handed over once, as any input of a turn that
// ended first.
func TestApprovalOfATurnThatEndsBeforeTheInterrupt(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, fakeOwner{key: "chat"})
	f.core.People = people.New([]people.Person{{Name: "sv", IDs: []string{"supervisor:s"}}}, "owner", map[string][]string{"s": {"sv"}})
	askerThread, _ := f.running(t, "asker")
	target, sid := f.running(t, "target")
	asker := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpAsk, AsksIn: askerThread, Mark: "supervisor"})
	req, err := asker.AskInterrupt(ctx, target, "key", "urgent")
	if err != nil {
		t.Fatal(err)
	}
	var asked int64
	if err := f.core.Store.DB.QueryRow(`SELECT turn_id FROM approvals WHERE handle = ?`, req).Scan(&asked); err != nil {
		t.Fatal(err)
	}
	f.runner.beforeInterrupt = func() {
		f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnEnded, Status: agent.Completed})
		if err := f.owner.Send(ctx, target, "next", control.Input{Text: "the next turn"}, control.Deliver); err != nil {
			t.Errorf("the next turn: %v", err)
		}
	}
	before := f.runner.Calls()
	if err := f.owner.Answer(ctx, req, control.Answer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if calls := strings.TrimPrefix(f.runner.Calls(), before); strings.Contains(calls, "interrupt") ||
		strings.Count(calls, "deliver supervisor\nurgent") != 1 {
		t.Fatalf("runner calls after the approval: %s", calls)
	}
	var next int64
	if err := f.core.Store.DB.QueryRow(`SELECT id FROM turns WHERE session_id = ? AND ended_at IS NULL`, sid).Scan(&next); err != nil || next == asked {
		t.Fatalf("the open turn %d (asked %d): %v", next, asked, err)
	}
	var state string
	if err := f.core.Store.DB.QueryRow(`SELECT state FROM approvals WHERE handle = ?`, req).Scan(&state); err != nil || state != "ended" {
		t.Fatalf("approval state %q: %v", state, err)
	}
}

// #493: when the reason cannot be handed over after the interrupt was
// refused, the approval still ends as ended, and it is not left open for
// an answer that would record it as interrupted.
func TestApprovalOfATurnThatEndsBeforeTheInterruptAndADeliveryThatFails(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, fakeOwner{key: "chat"})
	f.core.People = people.New([]people.Person{{Name: "sv", IDs: []string{"supervisor:s"}}}, "owner", map[string][]string{"s": {"sv"}})
	askerThread, _ := f.running(t, "asker")
	target, sid := f.running(t, "target")
	asker := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpAsk, AsksIn: askerThread})
	req, err := asker.AskInterrupt(ctx, target, "key", "urgent")
	if err != nil {
		t.Fatal(err)
	}
	f.runner.beforeInterrupt = func() {
		f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnEnded, Status: agent.Completed})
		if err := f.owner.Send(ctx, target, "next", control.Input{Text: "the next turn"}, control.Deliver); err != nil {
			t.Errorf("the next turn: %v", err)
		}
		f.runner.mu.Lock()
		f.runner.deliverErr = errors.New("the session is gone")
		f.runner.mu.Unlock()
	}
	if err := f.owner.Answer(ctx, req, control.Answer{Allow: true}); err != nil {
		t.Fatalf("the approval: %v", err)
	}
	var state string
	if err := f.core.Store.DB.QueryRow(`SELECT state FROM approvals WHERE handle = ?`, req).Scan(&state); err != nil || state != "ended" {
		t.Fatalf("approval state %q: %v", state, err)
	}
	if calls := f.runner.Calls(); strings.Contains(calls, "interrupt") {
		t.Fatalf("runner calls: %s", calls)
	}
}

// approvalFixture is a supervisor's approval asked for the running turn of
// a thread: the fixture, the target, its session, the asked turn and the
// request.
func approvalFixture(t *testing.T) (*fixture, control.ThreadID, int64, int64, control.RequestID) {
	t.Helper()
	f := newFixture(t, fakeOwner{key: "chat"})
	f.core.People = people.New([]people.Person{{Name: "sv", IDs: []string{"supervisor:s"}}}, "owner", map[string][]string{"s": {"sv"}})
	askerThread, _ := f.running(t, "asker")
	target, sid := f.running(t, "target")
	asker := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpAsk, AsksIn: askerThread, Mark: "supervisor"})
	req, err := asker.AskInterrupt(context.Background(), target, "key", "urgent")
	if err != nil {
		t.Fatal(err)
	}
	var turn int64
	if err := f.core.Store.DB.QueryRow(`SELECT turn_id FROM approvals WHERE handle = ?`, req).Scan(&turn); err != nil {
		t.Fatal(err)
	}
	return f, target, sid, turn, req
}

// failOutcomeOnce makes the next write of an approval's outcome fail, as a
// database error would: its event is refused, and its transaction with it.
func failOutcomeOnce(f *fixture) {
	check := f.core.Store.CheckEvent
	var once sync.Once
	f.core.Store.CheckEvent = func(e control.Event) error {
		if e.Kind == "approval_answered" {
			var err error
			once.Do(func() { err = errors.New("the disk is full") })
			if err != nil {
				return err
			}
		}
		if check != nil {
			return check(e)
		}
		return nil
	}
}

func approvalState(t *testing.T, f *fixture, req control.RequestID) string {
	t.Helper()
	var state string
	if err := f.core.Store.DB.QueryRow(`SELECT state FROM approvals WHERE handle = ?`, req).Scan(&state); err != nil {
		t.Fatal(err)
	}
	return state
}

// #902: any failure after accepting the reason must prevent an opposite
// answer. The queued input survives a refusal, and approving again decides
// only the original turn without accepting or delivering the reason twice.
func TestApprovalCannotBeRefusedAfterItsReasonWasAccepted(t *testing.T) {
	for _, ended := range []bool{false, true} {
		t.Run(fmt.Sprintf("ended=%v", ended), func(t *testing.T) {
			ctx := context.Background()
			f, _, sid, _, req := approvalFixture(t)
			interruptErr := errors.New("the session is not reconnected yet")
			f.runner.interruptErr = interruptErr
			if err := f.owner.Answer(ctx, req, control.Answer{Allow: true}); !errors.Is(err, interruptErr) {
				t.Fatalf("the first approval: %v", err)
			}
			var pendingID int64
			var pending string
			if err := f.core.Store.DB.QueryRow(`SELECT id, data FROM pending_inputs WHERE session_id = ? AND json_extract(data, '$.origin.key') = ? AND written = 0`, sid, "approval:"+string(req)).Scan(&pendingID, &pending); err != nil {
				t.Fatal(err)
			}
			var input session.PendingInput
			if err := json.Unmarshal([]byte(pending), &input); err != nil || input.Text != "supervisor\nurgent" {
				t.Fatalf("the accepted reason: %s, %v", pending, err)
			}
			before := f.runner.Calls()
			if err := f.owner.Answer(ctx, req, control.Answer{Choices: []string{"refuse"}}); !errors.Is(err, ErrNotOpen) {
				t.Errorf("refusal of an accepted reason: %v", err)
			}
			if state := approvalState(t, f, req); state != "open" {
				t.Errorf("the refused retry changed the decision to %q", state)
			}
			var answered int
			if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM events WHERE kind = 'approval_answered'`).Scan(&answered); err != nil || answered != 0 {
				t.Fatalf("answered events after the refusal: %d, %v", answered, err)
			}
			var kept string
			if err := f.core.Store.DB.QueryRow(`SELECT data FROM pending_inputs WHERE id = ? AND written = 0`, pendingID).Scan(&kept); err != nil || kept != pending {
				t.Fatalf("the queued reason changed: %s, %v", kept, err)
			}
			if got := f.runner.Calls(); got != before {
				t.Fatalf("the refusal called the runner: %q", got)
			}
			if ended {
				f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnEnded, Status: agent.Completed})
			}
			if err := f.owner.Answer(ctx, req, control.Answer{Allow: true}); err != nil {
				t.Fatal(err)
			}
			want := "interrupted"
			if ended {
				want = "ended"
			}
			if got := approvalState(t, f, req); got != want {
				t.Fatalf("reapproved state: %q, want %q", got, want)
			}
			var n int
			if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM pending_inputs WHERE session_id = ? AND json_extract(data, '$.origin.key') = ?`, sid, "approval:"+string(req)).Scan(&n); err != nil || n != 1 {
				t.Fatalf("copies of the reason: %d, %v", n, err)
			}
			if calls := f.runner.Calls(); strings.Contains(calls, "deliver supervisor\nurgent") {
				t.Fatalf("a retry delivered the reason again: %q", calls)
			}
		})
	}
}

func TestApprovalRefusalIgnoresAnUnrelatedSendReceipt(t *testing.T) {
	for _, sameTarget := range []bool{false, true} {
		t.Run(fmt.Sprintf("sameTarget=%v", sameTarget), func(t *testing.T) {
			ctx := context.Background()
			f, target, _, _, req := approvalFixture(t)
			if !sameTarget {
				other, sid := f.running(t, "unrelated")
				f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnEnded, Status: agent.Completed})
				target = other
			}
			asker := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpSend, OrdinaryOnly: true})
			if err := asker.Send(ctx, target, "approval:"+string(req), control.Input{Text: "unrelated input"}, control.Deliver); err != nil {
				t.Fatal(err)
			}
			before := f.runner.Calls()
			if err := f.owner.Answer(ctx, req, control.Answer{Choices: []string{"refuse"}}); err != nil {
				t.Fatalf("an unrelated send blocked the owner's refusal: %v", err)
			}
			if got := approvalState(t, f, req); got != "refused" {
				t.Fatalf("approval state: %q", got)
			}
			if got := f.runner.Calls(); got != before {
				t.Fatalf("the refusal called the runner: %q", got)
			}
		})
	}
}

func TestApprovalLegacyReceiptRequiresExplicitReapproval(t *testing.T) {
	ctx := context.Background()
	f, _, sid, _, req := approvalFixture(t)
	if err := f.core.Store.Update(ctx, func(tx *store.Tx) error {
		_, err := tx.Accept(ctx, "send:s\x00approval:"+string(req), []byte(`{"thread":2,"session":2,"text":"supervisor\nurgent"}`))
		if err != nil {
			return err
		}
		_, err = tx.Accept(ctx, store.LegacyApprovalInputPrefix+string(req), nil)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := f.owner.Answer(ctx, req, control.Answer{}); !errors.Is(err, ErrNotOpen) || !strings.Contains(err.Error(), "may already have been accepted before upgrade") {
		t.Fatalf("legacy refusal: %v", err)
	}
	if got := approvalState(t, f, req); got != "open" {
		t.Fatalf("legacy state: %q", got)
	}
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnEnded, Status: agent.Completed})
	before := f.runner.Calls()
	if err := f.owner.Answer(ctx, req, control.Answer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if got := approvalState(t, f, req); got != "ended" {
		t.Fatalf("reapproved legacy state: %q", got)
	}
	if got := f.runner.Calls(); got != before {
		t.Fatalf("legacy reapproval repeated the input: %q", got)
	}
}

// #902: the window refuses the interrupt, but the approved reason was
// taken and handed over. A later refusal must not contradict that input.
func TestApprovalCannotBeRefusedAfterItsInterruptWasNotTaken(t *testing.T) {
	ctx := context.Background()
	f, _, sid, _, req := approvalFixture(t)
	f.runner.interruptErr = fmt.Errorf("the fake's window: %w", control.ErrNotInterrupted)
	before := f.runner.Calls()
	if err := f.owner.Answer(ctx, req, control.Answer{Allow: true}); !errors.Is(err, control.ErrNotInterrupted) {
		t.Fatalf("the approval: %v", err)
	}
	if got := strings.TrimPrefix(f.runner.Calls(), before+"; "); got != "deliver supervisor\nurgent" {
		t.Fatalf("runner calls after the approval: %q", got)
	}
	if err := f.owner.Answer(ctx, req, control.Answer{Choices: []string{"refuse"}}); !errors.Is(err, ErrNotOpen) {
		t.Errorf("a refusal after the reason was given: %v", err)
	}
	if got := approvalState(t, f, req); got != "not_interrupted" {
		t.Errorf("approval state: %q", got)
	}
	var data []byte
	if err := f.core.Store.DB.QueryRow(`SELECT data FROM events WHERE kind = 'approval_answered'`).Scan(&data); err != nil {
		t.Fatal(err)
	}
	var answer struct {
		Allow   bool   `json:"allow"`
		Outcome string `json:"outcome"`
	}
	if err := json.Unmarshal(data, &answer); err != nil {
		t.Fatal(err)
	}
	if !answer.Allow || answer.Outcome != "not_interrupted" {
		t.Errorf("approval_answered contradicts the accepted reason: %s", data)
	}
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnEnded, Status: agent.Completed})
	if calls := f.runner.Calls(); strings.Contains(calls, "interrupt") || strings.Count(calls, "deliver supervisor\nurgent") != 1 {
		t.Fatalf("runner calls after the turn ended: %q", calls)
	}
}

func TestApprovalRecordsRejectedInterruptDespiteDeliveryErrorOrCancellation(t *testing.T) {
	for _, cancelCall := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancel=%v", cancelCall), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f, _, _, _, req := approvalFixture(t)
			f.runner.interruptErr = control.ErrNotInterrupted
			deliveryErr := errors.New("the reason could not be handed over")
			f.runner.deliverErr = deliveryErr
			if cancelCall {
				f.runner.beforeInterrupt = cancel
			}
			err := f.owner.Answer(ctx, req, control.Answer{Allow: true})
			if !errors.Is(err, control.ErrNotInterrupted) || !errors.Is(err, deliveryErr) {
				t.Fatalf("the approval lost an error: %v", err)
			}
			if got := approvalState(t, f, req); got != "not_interrupted" {
				t.Fatalf("approval state: %q", got)
			}
			if err := f.owner.Answer(context.Background(), req, control.Answer{}); !errors.Is(err, ErrNotOpen) {
				t.Fatalf("a refusal after the input was taken: %v", err)
			}
		})
	}
}

func TestApprovalAnsweredAgainWhenWindowDoesNotTakeInterrupt(t *testing.T) {
	for _, failOutcome := range []bool{false, true} {
		t.Run(fmt.Sprintf("outcome=%v", failOutcome), func(t *testing.T) {
			ctx := context.Background()
			f, _, _, _, req := approvalFixture(t)
			if failOutcome {
				failOutcomeOnce(f)
			} else {
				f.runner.interruptErr = errors.New("the session is not reconnected yet")
			}
			if err := f.owner.Answer(ctx, req, control.Answer{Allow: true}); err == nil {
				t.Fatal("the first answer: no error")
			}
			before := f.runner.Calls()
			f.runner.interruptErr = fmt.Errorf("the fake's window: %w", control.ErrNotInterrupted)
			if err := f.owner.Answer(ctx, req, control.Answer{Allow: true}); !errors.Is(err, control.ErrNotInterrupted) {
				t.Fatalf("the repeated approval: %v", err)
			}
			if got := approvalState(t, f, req); got != "not_interrupted" {
				t.Fatalf("approval state: %q", got)
			}
			if err := f.owner.Answer(ctx, req, control.Answer{}); !errors.Is(err, ErrNotOpen) {
				t.Fatalf("a refusal after the repeated approval: %v", err)
			}
			if got := f.runner.Calls(); got != before {
				t.Fatalf("the repeated answer called the runner again: %q", got)
			}
		})
	}
}

// #523: the first answer's interrupt fails (the session is not reconnected
// yet), so the approval stays open with its reason taken. Answered again,
// it interrupts the asked turn, which still runs, naming it to the runner,
// and does not give the reason again.
func TestApprovalAnsweredAgainAfterItsInterruptFailed(t *testing.T) {
	ctx := context.Background()
	f, _, _, turn, req := approvalFixture(t)
	f.runner.mu.Lock()
	f.runner.interruptErr = errors.New("the session is not running")
	f.runner.mu.Unlock()
	if err := f.owner.Answer(ctx, req, control.Answer{Allow: true}); err == nil {
		t.Fatal("the first answer: no error")
	}
	if s := approvalState(t, f, req); s != "open" {
		t.Fatalf("after the first answer: %q", s)
	}
	before := f.runner.Calls()
	if err := f.owner.Answer(ctx, req, control.Answer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if calls, want := strings.TrimPrefix(f.runner.Calls(), before+"; "), fmt.Sprintf("interrupt turn %d", turn); calls != want {
		t.Fatalf("runner calls of the second answer: %q, want %q", calls, want)
	}
	if s := approvalState(t, f, req); s != "interrupted" {
		t.Fatalf("after the second answer: %q", s)
	}
	if n := strings.Count(f.runner.Calls(), "deliver supervisor\nurgent"); n > 1 {
		t.Fatalf("the reason was given %d times", n)
	}
}

// #523: as above, but the asked turn ended before the approval is answered
// again: nothing is interrupted, and the outcome is ended.
func TestApprovalAnsweredAgainAfterItsInterruptFailedAndTheTurnEnded(t *testing.T) {
	ctx := context.Background()
	f, _, sid, _, req := approvalFixture(t)
	f.runner.mu.Lock()
	f.runner.interruptErr = errors.New("the session is not running")
	f.runner.mu.Unlock()
	if err := f.owner.Answer(ctx, req, control.Answer{Allow: true}); err == nil {
		t.Fatal("the first answer: no error")
	}
	f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnEnded, Status: agent.Completed})
	before := f.runner.Calls()
	if err := f.owner.Answer(ctx, req, control.Answer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if calls := strings.TrimPrefix(f.runner.Calls(), before); strings.Contains(calls, "interrupt") {
		t.Fatalf("runner calls of the second answer: %q", calls)
	}
	if s := approvalState(t, f, req); s != "ended" {
		t.Fatalf("after the second answer: %q", s)
	}
}

// #523: the interrupt is refused (the asked turn ended and the next began),
// but writing the outcome fails. Answered again, the approval records
// ended, not interrupted: the reason's key, taken by the first answer, does
// not decide the outcome.
func TestApprovalAnsweredAgainAfterItsOutcomeWasNotWritten(t *testing.T) {
	ctx := context.Background()
	f, target, sid, _, req := approvalFixture(t)
	f.runner.beforeInterrupt = func() {
		f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnEnded, Status: agent.Completed})
		if err := f.owner.Send(ctx, target, "next", control.Input{Text: "the next turn"}, control.Deliver); err != nil {
			t.Errorf("the next turn: %v", err)
		}
	}
	failOutcomeOnce(f)
	if err := f.owner.Answer(ctx, req, control.Answer{Allow: true}); err == nil {
		t.Fatal("the first answer: no error")
	}
	if s := approvalState(t, f, req); s != "open" {
		t.Fatalf("after the first answer: %q", s)
	}
	if err := f.owner.Answer(ctx, req, control.Answer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if s := approvalState(t, f, req); s != "ended" {
		t.Fatalf("after the second answer: %q", s)
	}
	if calls := f.runner.Calls(); strings.Contains(calls, "interrupt") || strings.Count(calls, "deliver supervisor\nurgent") != 1 {
		t.Fatalf("runner calls: %q", calls)
	}
}

// #523: the interrupt was sent, but writing the outcome failed. Answered
// again while the asked turn still runs, the approval interrupts it again,
// naming it, and records interrupted; the reason is given once.
func TestApprovalAnsweredAgainAfterItsSentInterruptWasNotRecorded(t *testing.T) {
	ctx := context.Background()
	f, _, _, turn, req := approvalFixture(t)
	failOutcomeOnce(f)
	if err := f.owner.Answer(ctx, req, control.Answer{Allow: true}); err == nil {
		t.Fatal("the first answer: no error")
	}
	if s := approvalState(t, f, req); s != "open" {
		t.Fatalf("after the first answer: %q", s)
	}
	if err := f.owner.Answer(ctx, req, control.Answer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	if s := approvalState(t, f, req); s != "interrupted" {
		t.Fatalf("after the second answer: %q", s)
	}
	calls := f.runner.Calls()
	if n := strings.Count(calls, fmt.Sprintf("interrupt turn %d", turn)); n != 2 || strings.Count(calls, "deliver supervisor\nurgent") != 1 {
		t.Fatalf("runner calls: %q", calls)
	}
}

// #523: the call's context ends once the interrupt has a result. The
// outcome is written all the same, as the interrupt did it: sent, and the
// turn ended by it, is interrupted; refused is ended. Nothing is left open
// for an answer given again, which could only look at the turn.
func TestApprovalRecordsItsOutcomeWhenTheCallEnds(t *testing.T) {
	for _, refused := range []bool{false, true} {
		ctx := context.Background()
		f, target, sid, _, req := approvalFixture(t)
		first, cancel := context.WithCancel(ctx)
		f.runner.beforeInterrupt = func() {
			if refused {
				f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnEnded, Status: agent.Completed})
				if err := f.owner.Send(ctx, target, "next", control.Input{Text: "the next turn"}, control.Deliver); err != nil {
					t.Errorf("the next turn: %v", err)
				}
			}
			cancel()
		}
		if err := f.owner.Answer(first, req, control.Answer{Allow: true}); err != nil {
			t.Fatalf("refused %v: the answer: %v", refused, err)
		}
		if !refused {
			// The interrupt ends the asked turn.
			f.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnEnded, Status: agent.Interrupted})
		}
		want := map[bool]string{false: "interrupted", true: "ended"}[refused]
		if s := approvalState(t, f, req); s != want {
			t.Fatalf("refused %v: %q, want %q", refused, s, want)
		}
	}
}

// An approval answered by a caller with Via says so in its
// approval_answered event, as an answer does (#604).
func TestApprovalAnsweredNamesTheWay(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, fakeOwner{key: "chat"})
	f.core.People = people.New([]people.Person{{Name: "sv", IDs: []string{"supervisor:s"}}}, "owner", map[string][]string{"s": {"sv"}})
	askerThread, _ := f.running(t, "asker")
	target, _ := f.running(t, "target")
	asker := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpAsk, AsksIn: askerThread})
	req, err := asker.AskInterrupt(ctx, target, "key", "urgent")
	if err != nil {
		t.Fatal(err)
	}
	dash := f.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: control.OpAnswer, Via: "dashboard"})
	if err := dash.Answer(ctx, req, control.Answer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	var data string
	if err := f.core.Store.DB.QueryRow(`SELECT data FROM events WHERE kind = 'approval_answered'`).Scan(&data); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(data, `"via":"dashboard"`) || !strings.Contains(data, `"principal":"owner"`) {
		t.Fatalf("approval_answered %s, want the owner and via dashboard", data)
	}
}
