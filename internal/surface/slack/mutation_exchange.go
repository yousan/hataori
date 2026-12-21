package slack

import "context"

// messageMutationExchange sends one encoded chat.update or chat.delete call,
// method and JSON body exactly as given, and reports what it read. It is
// injected: this file opens no connection, paces nothing and never retries.
// A failure to read one complete response goes in the response's err.
type messageMutationExchange func(ctx context.Context, method string, body []byte) messageMutationResponse

// exchangeMessageMutation edits or deletes req's exact message through one
// call of exchange. The selected method, the encoded body and the decoded
// response all stay bound to req: chat.update for an edit with its
// replacement text unchanged, chat.delete for a delete with no text, both
// addressed by the message's own ID, never its thread's root.
//
// Invalid input, including a nil exchange, a request that cannot be encoded
// or a context already done, calls exchange zero times; anything else calls
// it exactly once. The outcome is mutateMessage's: a confirmed edit or delete
// returns nil, and so does a delete answered message_not_found, since the
// message is gone. Every other outcome, including an answer for another
// message or operation, a transport error, a cancellation and a malformed or
// refused response, is an error that asks the caller to reconcile; nothing is
// retried. Errors hold no replacement text, IDs, response body or the
// exchange's own error text.
func exchangeMessageMutation(ctx context.Context, req messageMutationRequest, exchange messageMutationExchange) error {
	if exchange == nil {
		return errMessageMutationInvalid
	}
	return mutateMessage(ctx, req, func(ctx context.Context, pending messageMutationRequest) (messageMutationResult, error) {
		wire, err := encodeMessageMutationRequest(pending)
		if err != nil {
			return messageMutationResult{}, err
		}
		return decodeMessageMutationResponse(pending, exchange(ctx, wire.method, wire.body))
	})
}
