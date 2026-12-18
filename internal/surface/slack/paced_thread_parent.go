package slack

import (
	"context"

	"github.com/yousan/hataori/internal/surface"
)

// pacedThreadParentExchange is a threadParentExchange whose one write also
// takes the workspace's shared post pacing. Admission is the same pacer seam
// that every other post of the workspace waits on (see callPaced); keep it,
// like the executor, across explicit invocations and reconnects.
type pacedThreadParentExchange struct {
	Parent    threadParentExchange
	Admission pacedAdmission
}

// openPacedThreadParent opens the thread for request through e, as
// openThreadParent does, with the parent post paced.
//
// A request with a trigger (and its root binding) needs no request to Slack:
// it is decided by e's planner alone. A valid established root is returned
// with no reconciliation, no admission and no exchange, so reuse never waits
// for the channel's post budget; a contradictory root is refused the same
// way. Nothing of parent, not even its admission, is called.
//
// A control start validates one bounded channel parent and its dependencies
// before any callback. Through e's delivery executor it reconciles its
// operation key once and, only when that evidence allows a post, obtains
// admission for the request's channel and chat.postMessage, the same keys as
// every channel and thread post there, before the one exchange. A cancelled
// or refused admission writes nothing. Every write that is not positively
// confirmed, including an admission failure, leaves the executor's ticket
// uncertain: no thread is returned, nothing is retried, and a later explicit
// call reconciles again before it may admit and post once more.
func openPacedThreadParent(ctx context.Context, e *threadOpenExecutor, request threadOpenRequest, parent pacedThreadParentExchange) (surface.Conversation, error) {
	if e == nil {
		return surface.Conversation{}, errThreadParentInvalid
	}
	if request.Trigger != nil || request.Binding != nil {
		// An empty exchange: root reuse can reach none of parent's callbacks.
		return openThreadParent(ctx, e, request, threadParentExchange{})
	}
	if parent.Admission == nil {
		return surface.Conversation{}, errThreadParentInvalid
	}
	callbacks, err := threadParentCallbacks(request, parent.Parent)
	if err != nil {
		return surface.Conversation{}, err
	}
	return e.open(ctx, request, pacedThreadParentCallbacks(request, parent.Admission, callbacks))
}

// pacedThreadParentCallbacks wraps the parent's exact post callback in one
// paced write. The ticket is checked before admission, so a post for another
// target or key neither waits for nor consumes the channel's budget. The
// exchange reports no not-applied or rate-limited evidence, so one attempt is
// all a write may have: anything but a confirmed acceptance is uncertain.
func pacedThreadParentCallbacks(request threadOpenRequest, admission pacedAdmission, callbacks deliveryCallbacks) deliveryCallbacks {
	target := surface.Conversation{Channel: request.Channel}
	post := callbacks.post
	callbacks.post = func(ctx context.Context, conv surface.Conversation, key string) (deliveryResult, error) {
		if conv != target || key != request.Operation {
			return deliveryResult{}, errDeliveryTicket
		}
		var confirmed deliveryResult
		_, err := callPaced(ctx, admission, target.Channel, "chat.postMessage", pacedWrite, 1, func(ctx context.Context) (pacedAttempt, error) {
			result, err := post(ctx, conv, key)
			if err != nil || !result.Accepted {
				return pacedAttempt{state: pacedUncertain}, err
			}
			confirmed = result
			return pacedAttempt{state: pacedSucceeded}, nil
		})
		if err != nil {
			return deliveryResult{}, err
		}
		return confirmed, nil
	}
	return callbacks
}
