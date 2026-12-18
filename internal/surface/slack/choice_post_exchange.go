package slack

import (
	"bytes"
	"context"

	"github.com/yousan/hataori/internal/surface"
)

// exchangeChoicePost sends one part built by buildChoicePostContent for one
// pending delivery and reports whether the service positively accepted it. It
// is exchangePost for a part that may carry an actions block: the same
// pending binding, the same single call and the same acknowledgement contract.
//
// Before the exchange runs, the part must target exactly conv, and its
// metadata must be byte for byte the envelope encodeDeliveryMetadata produces
// for key. The body is encodeChoicePostRequest's output, so the final part's
// actions, labels and tokens reach the exchange unchanged from the builder's
// part, and previews stay suppressed. Invalid, mismatched or unencodable input,
// or a context that has already ended, makes no exchange call.
//
// The exchange runs once. Its result is decoded with decodePostAcknowledgement
// against conv, and an accepted result names conv, key and the decoded
// reference. The key always comes from the pending operation: response
// metadata is never read. A transport failure, cancellation, unexpected status,
// API failure, or a malformed or mismatched acknowledgement returns no accepted
// result and a fixed-text error that carries no choice token, label or
// response text. Nothing is retried: whether such a post landed is unknown,
// and the delivery executor reconciles it before any new write.
//
// This sends one part only. It does not order parts, allocate keys or block
// and action IDs, authorize presses or recover a lost response from history.
func exchangeChoicePost(ctx context.Context, exchange postExchange, conv surface.Conversation, key string, content choicePostContent) (deliveryResult, error) {
	if exchange == nil || conv.Channel == "" || !validDeliveryKey(key) {
		return deliveryResult{}, errPostExchangeInvalid
	}
	metadata, err := encodeDeliveryMetadata(key)
	if err != nil || content.Channel != conv.Channel || content.ThreadTS != conv.Thread || !bytes.Equal(content.Metadata, metadata) {
		return deliveryResult{}, errPostExchangeBinding
	}
	body, err := encodeChoicePostRequest(content)
	if err != nil {
		return deliveryResult{}, err
	}
	if ctx.Err() != nil {
		return deliveryResult{}, errPostExchangeCanceled
	}
	result := exchange(ctx, body)
	// A caller that stopped waiting gets no acceptance, even if the service
	// answered: the post stays uncertain until history reconciles it.
	if ctx.Err() != nil {
		return deliveryResult{}, errPostExchangeCanceled
	}
	ref, err := decodePostAcknowledgement(conv, result)
	if err != nil {
		return deliveryResult{}, err
	}
	if ref.Conv != conv || ref.ID == "" {
		return deliveryResult{}, errPostAckMismatch
	}
	return deliveryResult{Accepted: true, Key: key, Ref: ref}, nil
}
