package slack

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"

	"github.com/yousan/hataori/internal/surface"
)

// These tests control normalized callbacks; they decode no Slack payloads.
func TestACKFinishesBeforeDispatchAdmission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(1)
		defer q.cancel()
		releaseACK := make(chan struct{})
		defer close(releaseACK)
		ackStarted, ackFinished, called := false, false, false
		var outcome ackDispatchOutcome
		var err error
		go func() {
			outcome, err = acknowledgeAndDispatch(context.Background(), q, surface.Conversation{Channel: "channel"}, func(context.Context) error {
				ackStarted = true
				<-releaseACK
				ackFinished = true
				return nil
			}, func() {
				if !ackFinished {
					t.Error("sink invoked before ACK finished")
				}
				called = true
			})
		}()
		synctest.Wait()
		q.mu.Lock()
		pending := q.pending
		q.mu.Unlock()
		if !ackStarted || called || pending != 0 {
			t.Fatal("callback admitted before ACK finished")
		}
		releaseACK <- struct{}{}
		synctest.Wait()
		if err != nil || outcome.state != ackAdmitted || !called {
			t.Fatalf("outcome = %+v, error = %v, called = %v", outcome, err, called)
		}
		dispatchResult(t, outcome.result, nil)
	})
}

func TestACKDispatchFailureAndCancellation(t *testing.T) {
	ackErr := errors.New("ACK failed")
	for _, mode := range []string{"failure", "canceled before ACK", "canceled during ACK", "ACK succeeded after cancellation"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				q := newDispatchQueue(1)
				defer q.cancel()
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if mode == "canceled before ACK" {
					cancel()
				}
				ackCalled := false
				outcome, err := acknowledgeAndDispatch(ctx, q, surface.Conversation{Channel: "channel"}, func(ctx context.Context) error {
					ackCalled = true
					if mode == "failure" {
						return ackErr
					}
					cancel()
					if mode == "ACK succeeded after cancellation" {
						return nil
					}
					return ctx.Err()
				}, func() { t.Error("unadmitted sink invoked") })
				wantErr, wantState := error(context.Canceled), ackUnadmitted
				if mode == "failure" {
					wantErr = ackErr
				}
				if mode == "ACK succeeded after cancellation" {
					wantState = ackUndelivered
				}
				synctest.Wait()
				if !errors.Is(err, wantErr) || outcome.state != wantState || outcome.result != nil || ackCalled != (mode != "canceled before ACK") {
					t.Fatalf("outcome = %+v, error = %v, ACK called = %v", outcome, err, ackCalled)
				}
			})
		})
	}
}

func TestBlockedDispatchDoesNotBlockAnotherACK(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(2)
		defer q.cancel()
		conv := surface.Conversation{Channel: "channel"}
		release := make(chan struct{})
		defer close(release)
		acked := 0
		ack := func(context.Context) error { acked++; return nil }
		first, err := acknowledgeAndDispatch(context.Background(), q, conv, ack, func() { <-release })
		if err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		called := false
		second, err := acknowledgeAndDispatch(context.Background(), q, conv, ack, func() { called = true })
		if err != nil || second.state != ackAdmitted || acked != 2 || called {
			t.Fatalf("second outcome = %+v, error = %v, ACK count = %d", second, err, acked)
		}
		select {
		case <-second.result:
			t.Fatal("queued callback reported delivered while sink blocked")
		default:
		}
		full, err := acknowledgeAndDispatch(context.Background(), q, conv, ack, func() { t.Error("refused sink invoked") })
		if err != errDispatchFull || full.state != ackUndelivered || full.result != nil || acked != 3 {
			t.Fatalf("full outcome = %+v, error = %v, ACK count = %d", full, err, acked)
		}
		q.cancel()
		synctest.Wait()
		dispatchResult(t, second.result, errDispatchCanceled)
		closed, err := acknowledgeAndDispatch(context.Background(), q, conv, ack, func() { t.Error("closed sink invoked") })
		if err != errDispatchClosed || closed.state != ackUndelivered || closed.result != nil || acked != 4 {
			t.Fatalf("closed outcome = %+v, error = %v, ACK count = %d", closed, err, acked)
		}
		release <- struct{}{}
		synctest.Wait()
		dispatchResult(t, first.result, nil)
	})
}

func TestACKDispatchRejectsInvalidInputBeforeACK(t *testing.T) {
	q := newDispatchQueue(1)
	defer q.cancel()
	conv := surface.Conversation{Channel: "channel"}
	ack := func(context.Context) error { t.Error("invalid input invoked ACK"); return nil }
	for _, input := range []struct {
		q        *dispatchQueue
		conv     surface.Conversation
		ack      func(context.Context) error
		callback func()
	}{{nil, conv, ack, func() {}}, {q, surface.Conversation{}, ack, func() {}}, {q, conv, nil, func() {}}, {q, conv, ack, nil}} {
		outcome, err := acknowledgeAndDispatch(context.Background(), input.q, input.conv, input.ack, input.callback)
		if err == nil || outcome.state != ackUnadmitted || outcome.result != nil {
			t.Fatalf("invalid outcome = %+v, error = %v", outcome, err)
		}
	}
	deliveries := newDeliveryQueue(1)
	defer deliveries.cancel()
	outcome, err := acknowledgeAndDispatch(context.Background(), deliveries, conv, ack, func() { t.Error("delivery queue ran an inbound callback") })
	if err != errDispatchRole || outcome.state != ackUnadmitted || outcome.result != nil {
		t.Fatalf("delivery queue outcome = %+v, error = %v", outcome, err)
	}
	if refused, err := deliveries.admitAcknowledged(context.Background(), conv, func() { t.Error("delivery queue ran an inbound callback") }); err != errDispatchRole || refused.result != nil {
		t.Fatalf("delivery queue admission = %+v, error = %v", refused, err)
	}
}

func TestACKDispatchCancellationWhileAdmissionWaits(t *testing.T) {
	q := newDispatchQueue(1)
	defer q.cancel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	acked := make(chan struct{})
	type response struct {
		outcome ackDispatchOutcome
		err     error
	}
	done := make(chan response, 1)
	q.mu.Lock()
	go func() {
		outcome, err := acknowledgeAndDispatch(ctx, q, surface.Conversation{Channel: "channel"}, func(context.Context) error {
			close(acked)
			return nil
		}, func() { t.Error("sink invoked after cancellation during admission wait") })
		done <- response{outcome, err}
	}()
	<-acked
	cancel()
	q.mu.Unlock()
	got := <-done
	if got.outcome.state != ackUndelivered || got.outcome.result != nil || !errors.Is(got.err, context.Canceled) {
		t.Fatalf("outcome = %+v, error = %v", got.outcome, got.err)
	}
}

// This controlled context cancels at the final cancellation check and verifies
// that the queue lock protects that check. It does not model a service payload.
type ackAdmissionContext struct {
	context.Context
	q      *dispatchQueue
	t      *testing.T
	checks int
}

func (ctx *ackAdmissionContext) Err() error {
	ctx.checks++
	if ctx.checks == 1 {
		return nil
	}
	if ctx.q.mu.TryLock() {
		ctx.q.mu.Unlock()
		ctx.t.Error("admission cancellation checked outside queue lock")
	}
	return context.Canceled
}

func TestACKDispatchCancellationDecisionHoldsQueueLock(t *testing.T) {
	q := newDispatchQueue(1)
	defer q.cancel()
	ctx := &ackAdmissionContext{Context: context.Background(), q: q, t: t}
	outcome, err := acknowledgeAndDispatch(ctx, q, surface.Conversation{Channel: "channel"}, func(context.Context) error { return nil }, func() { t.Error("canceled sink invoked") })
	if outcome.state != ackUndelivered || outcome.result != nil || !errors.Is(err, context.Canceled) || ctx.checks != 2 {
		t.Fatalf("outcome = %+v, error = %v, checks = %d", outcome, err, ctx.checks)
	}
}
