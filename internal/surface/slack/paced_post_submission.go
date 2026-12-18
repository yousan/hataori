package slack

import (
	"context"

	"github.com/yousan/hataori/internal/surface"
)

// deliverPacedExchange makes one explicit attempt at the submission through the
// captured chat.postMessage boundary: each retained part, in order, through
// e.deliver, then the workspace admission shared by the channel and all of its
// threads, then exactly one exchangePost. Keep s, e and admission across
// explicit invocations; unlike deliverPacedPostExchange, the caller keeps no
// key/content binding, because the submission retains its own.
//
// Every dependency is checked before any history read, admission or exchange:
// a nil or malformed submission, executor, admission, attempt limit, history or
// exchange returns errPacedInvalid and invokes nothing.
//
// Only an acknowledgement that exchangePost accepts for the pending
// conversation and key confirms a part. Every other outcome, whatever its error
// text alleges, is uncertain: it stops this invocation without a second write
// or any later part. A later explicit invocation reuses the confirmed prefix
// and reconciles the uncertain part through e before it is written again.
// maxAttempts bounds the underlying paced call; this wire boundary currently
// provides no outcome that permits a safe retry. Nothing is retried
// automatically, and no response metadata is read.
func (s *postSubmission) deliverPacedExchange(ctx context.Context, e *deliveryExecutor, admission pacedAdmission, maxAttempts int, callbacks pacedPostExchangeCallbacks) (postPartsResult, error) {
	if s == nil || len(s.keys) != len(s.parts) || e == nil || e.queue == nil || admission == nil || maxAttempts <= 0 || callbacks.history == nil || callbacks.exchange == nil {
		return postPartsResult{}, errPacedInvalid
	}
	exchange := callbacks.exchange
	return s.deliver(ctx, e, postPartsCallbacks{
		history: callbacks.history,
		post: func(ctx context.Context, conv surface.Conversation, key string, content postContent) (deliveryResult, error) {
			var confirmed deliveryResult
			// Posts are paced per channel, never per thread.
			_, err := callPaced(ctx, admission, conv.Channel, "chat.postMessage", pacedWrite, maxAttempts, func(ctx context.Context) (pacedAttempt, error) {
				result, err := exchangePost(ctx, exchange, conv, key, content)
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
		},
	})
}
