package slack

import (
	"context"

	"github.com/yousan/hataori/internal/surface"
)

// pacedPostExchangeCallbacks injects normalized reconciliation history and a
// single-call raw post exchange. History follows deliveryCallbacks' contract;
// it is not inferred from the exchange's response metadata.
type pacedPostExchangeCallbacks struct {
	history  func(context.Context, surface.Conversation, string) (deliveryHistory, error)
	exchange postExchange
}

// deliverPacedPostExchange binds paced multipart delivery to the captured
// chat.postMessage boundary. Keep e and admission across explicit invocations;
// the caller retains the immutable key/content binding of deliverPostParts.
// All parts and callbacks are validated before history or pacing admission.
// Channel and thread posts share the channel's chat.postMessage pacing key.
//
// Only a matching acknowledgement confirms a pending part. No wire failure
// establishes not-applied or rate-limit evidence, even when its text alleges
// otherwise: it stays uncertain and stops this invocation without a second
// write or starting later parts. maxAttempts bounds the underlying paced call;
// this wire boundary currently provides no outcome that permits a safe retry.
func deliverPacedPostExchange(ctx context.Context, e *deliveryExecutor, admission pacedAdmission, conv surface.Conversation, text string, keys []string, maxAttempts int, callbacks pacedPostExchangeCallbacks) (postPartsResult, error) {
	if callbacks.exchange == nil {
		return postPartsResult{}, errPacedInvalid
	}
	return deliverPacedPostParts(ctx, e, admission, conv, text, keys, maxAttempts, pacedPostPartsCallbacks{
		history: callbacks.history,
		post: func(ctx context.Context, conv surface.Conversation, key string, content postContent) (deliveryResult, pacedAttempt, error) {
			result, err := exchangePost(ctx, callbacks.exchange, conv, key, content)
			if err == nil && result.Accepted {
				return result, pacedAttempt{state: pacedSucceeded}, nil
			}
			return result, pacedAttempt{state: pacedUncertain}, err
		},
	})
}
