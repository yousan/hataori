package slack

import (
	"context"

	"github.com/yousan/hataori/internal/surface"
)

// pacedPostPartsCallbacks supplies synthetic or authenticated normalized facts,
// not wire responses. history obeys deliveryCallbacks' reconciliation contract.
// post binds its result and outcome to exactly the supplied conversation, key
// and content. Only explicit not-applied/rate-limited evidence permits retries;
// a transport failure must be uncertain, regardless of its error text.
type pacedPostPartsCallbacks struct {
	history func(context.Context, surface.Conversation, string) (deliveryHistory, error)
	post    func(context.Context, surface.Conversation, string, postContent) (deliveryResult, pacedAttempt, error)
}

// deliverPacedPostParts composes ordered delivery with shared workspace pacing.
// Keep e and admission across calls/reconnects. maxAttempts bounds each part's
// initial write plus safe retries, each admitted for conv.Channel (never its
// thread) and chat.postMessage. History is delegated unchanged to the executor.
// All part/key validation precedes any callback or admission.
//
// The caller owns the immutable key/content binding as for deliverPostParts.
// An uncertain write stops this call; a later explicit invocation reuses the
// confirmed prefix and reconciles uncertainty through e before another write.
// This helper adds no wire parsing, metadata recovery or automatic later retry.
func deliverPacedPostParts(ctx context.Context, e *deliveryExecutor, admission pacedAdmission, conv surface.Conversation, text string, keys []string, maxAttempts int, callbacks pacedPostPartsCallbacks) (postPartsResult, error) {
	if admission == nil || maxAttempts <= 0 || callbacks.history == nil || callbacks.post == nil {
		return postPartsResult{}, errPacedInvalid
	}
	return deliverPostParts(ctx, e, conv, text, keys, postPartsCallbacks{
		history: callbacks.history,
		post: func(ctx context.Context, conv surface.Conversation, key string, content postContent) (deliveryResult, error) {
			var confirmed deliveryResult
			_, err := callPaced(ctx, admission, conv.Channel, "chat.postMessage", pacedWrite, maxAttempts, func(ctx context.Context) (pacedAttempt, error) {
				result, attempt, err := callbacks.post(ctx, conv, key, content)
				// Conflicting acceptance and rejection cannot establish a safe
				// retry. Let the executor reconcile instead of writing again.
				if result.Accepted && attempt.state != pacedSucceeded {
					attempt = pacedAttempt{state: pacedUncertain}
				}
				confirmed = result
				return attempt, err
			})
			if err != nil {
				return deliveryResult{}, err
			}
			return confirmed, nil
		},
	})
}
