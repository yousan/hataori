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
// Unadmitted means ACK failed or cancellation prevented queue admission;
// undelivered means ACK succeeded but the queue refused admission. Admitted
// is not delivery: result reports completion or cancellation by dispatchQueue.
// Context cancellation is checked before ACK and immediately before admission;
// cancellation racing the final check and admission may still admit the call.
// Once admitted, ctx does not revoke work; the queue owns its lifecycle.
func acknowledgeAndDispatch(ctx context.Context, q *dispatchQueue, conv surface.Conversation, ack func(context.Context) error, callback func()) (ackDispatchOutcome, error) {
	if err := ctx.Err(); err != nil {
		return ackDispatchOutcome{}, err
	}
	if ack == nil || q == nil || conv.Channel == "" || callback == nil {
		return ackDispatchOutcome{}, errors.New("slack: ACK dispatch requires a queue, conversation and callbacks")
	}
	if err := ack(ctx); err != nil {
		return ackDispatchOutcome{}, err
	}
	if err := ctx.Err(); err != nil {
		return ackDispatchOutcome{}, err
	}
	result, err := q.admit(conv, callback)
	if err != nil {
		return ackDispatchOutcome{state: ackUndelivered}, err
	}
	return ackDispatchOutcome{state: ackAdmitted, result: result}, nil
}
