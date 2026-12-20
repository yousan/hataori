package slack

import (
	"context"
	"errors"

	"github.com/yousan/hataori/internal/surface"
)

type ackDispatchState uint8

const (
	ackUnadmitted ackDispatchState = iota
	ackUndelivered
	ackAdmitted
)

type ackDispatchOutcome struct {
	state  ackDispatchState
	result <-chan error
}

// acknowledgeAndDispatch handles one normalized callback, not a service payload.
// The injected ACK must report success only after it finishes. It runs inline,
// outside the queue's locks, and must honor ctx if it can block. No ACK deadline,
// connection management, event deduplication or retry is implemented here.
//
// Unadmitted means ACK was not called or failed, so the service still owns
// redelivery; undelivered means ACK succeeded but the event was not admitted,
// whether the queue refused it or cancellation prevented admission. Admitted
// is not delivery: result reports completion or cancellation by dispatchQueue.
// Context cancellation is checked before ACK and at the admission decision
// under the queue lock. Once admitted, ctx does not revoke work; the queue owns
// its lifecycle, including when cancellation races that decision.
func acknowledgeAndDispatch(ctx context.Context, q *dispatchQueue, conv surface.Conversation, ack func(context.Context) error, callback func()) (ackDispatchOutcome, error) {
	if err := ctx.Err(); err != nil {
		return ackDispatchOutcome{}, err
	}
	if ack == nil || q == nil || conv.Channel == "" || callback == nil {
		return ackDispatchOutcome{}, errors.New("slack: ACK dispatch requires a queue, conversation and callbacks")
	}
	if q.deliveries {
		// Refuse before ACK: a delivery queue never runs inbound callbacks.
		return ackDispatchOutcome{}, errDispatchRole
	}
	if err := ack(ctx); err != nil {
		return ackDispatchOutcome{}, err
	}
	return q.admitAcknowledged(ctx, conv, callback)
}

// admitAcknowledged uses the dispatch queue's existing capacity, lanes, workers
// and completion results. Its admission decision also checks ctx while holding
// the queue lock, so cancellation during lock contention cannot invoke a sink.
// Keep queue invariants aligned with admit; the ordinary admission entry point
// has no context and cannot make this decision on the caller's behalf.
// It runs only after a successful ACK, so every refusal is undelivered.
func (q *dispatchQueue) admitAcknowledged(ctx context.Context, conv surface.Conversation, callback func()) (ackDispatchOutcome, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	refused := ackDispatchOutcome{state: ackUndelivered}
	if err := ctx.Err(); err != nil {
		return refused, err
	}
	if q.deliveries {
		return refused, errDispatchRole
	}
	if q.closed {
		return refused, errDispatchClosed
	}
	if conv.Channel == "" || callback == nil {
		return refused, errDispatchInvalid
	}
	if q.pending == q.capacity {
		return refused, errDispatchFull
	}
	call := &dispatchCall{callback: callback, result: make(chan error, 1)}
	lane := q.lanes[conv]
	if lane == nil {
		lane = &dispatchLane{}
		q.lanes[conv] = lane
		go q.run(conv, lane)
	}
	if lane.last == nil {
		lane.first = call
	} else {
		lane.last.next = call
	}
	lane.last = call
	q.pending++
	return ackDispatchOutcome{state: ackAdmitted, result: call.result}, nil
}
