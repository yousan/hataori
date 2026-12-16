package slack

import (
	"bytes"
	"context"
	"errors"

	"github.com/yousan/hataori/internal/surface"
)

// postExchange sends one chat.postMessage request body and returns the HTTP
// result that answers exactly that request. It is injected: this package has no
// HTTP client, SDK or credential of its own. The body must be sent unchanged.
// A failure to send or to read the answer is reported in Err; its text never
// leaves exchangePost.
type postExchange func(ctx context.Context, body []byte) postHTTPResult

// These errors are fixed text: they never carry the target, the content, the
// delivery key or anything the exchange returned.
var (
	errPostExchangeInvalid  = errors.New("slack: post exchange requires an exchange, a conversation and a delivery key")
	errPostExchangeBinding  = errors.New("slack: post content is not bound to the pending conversation and delivery key")
	errPostExchangeCanceled = errors.New("slack: post exchange was canceled; reconciliation required")
)

// exchangePost sends one text part for one pending delivery and reports whether
// the service positively accepted it. It has the signature of
// postPartsCallbacks.post; bind an exchange with postExchangeCallback.
//
// Before the exchange runs, the content must target exactly conv, and its
// metadata must be byte for byte the envelope encodeDeliveryMetadata produces
// for key. The body is encodePostRequest's output, so previews stay suppressed
// and no other field reaches it. Invalid, mismatched or unencodable input, or
// a context that has already ended, makes no exchange call.
//
// The exchange runs once. Its result is decoded with decodePostAcknowledgement
// against conv, and an accepted result names conv, key and the decoded
// reference. The key always comes from the pending operation: response
// metadata is never read. A transport failure, cancellation, unexpected status,
// API failure, or a malformed or mismatched acknowledgement returns no accepted
// result and a fixed-text error. Nothing is retried: whether such a post landed
// is unknown, and the delivery executor reconciles it before any new write.
func exchangePost(ctx context.Context, exchange postExchange, conv surface.Conversation, key string, content postContent) (deliveryResult, error) {
	if exchange == nil || conv.Channel == "" || !validDeliveryKey(key) {
		return deliveryResult{}, errPostExchangeInvalid
	}
	metadata, err := encodeDeliveryMetadata(key)
	if err != nil || content.Channel != conv.Channel || content.ThreadTS != conv.Thread || !bytes.Equal(content.Metadata, metadata) {
		return deliveryResult{}, errPostExchangeBinding
	}
	body, err := encodePostRequest(content)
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

// postExchangeCallback binds exchange as the post callback of deliverPostParts.
func postExchangeCallback(exchange postExchange) func(context.Context, surface.Conversation, string, postContent) (deliveryResult, error) {
	return func(ctx context.Context, conv surface.Conversation, key string, content postContent) (deliveryResult, error) {
		return exchangePost(ctx, exchange, conv, key, content)
	}
}
