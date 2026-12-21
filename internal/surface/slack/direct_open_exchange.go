package slack

import (
	"context"
	"errors"
	"fmt"
)

// directOpenExchange sends the given method and form-encoded body unchanged
// and returns the HTTP result correlated with that single request. A failure
// to send or read the complete response goes in Err. The callback is injected:
// this helper opens no connection, holds no credential and never retries.
type directOpenExchange func(ctx context.Context, method string, body []byte) directOpenHTTPResult

var (
	errDirectOpenExchangeInvalid  = errors.New("slack: direct open requires an exchange")
	errDirectOpenExchangeCanceled = errors.New("slack: direct open exchange was canceled")
)

// exchangeDirectOpen sends one conversations.open request for exactly user,
// encoded by encodeDirectOpenRequest without interpreting its opaque value.
// Invalid input, a nil exchange or an already-ended context calls exchange
// zero times; otherwise it is called once. Cancellation after the callback
// discards even a successful response. Other failures are refused by
// decodeDirectOpenResponse, and nothing is retried.
//
// The returned facts are only the observed channel and optional flags. They
// establish no workspace, person, direct-conversation evidence or confirmed
// binding; the independently established evidence and directOpener gates are
// still required. Diagnostics never contain callback text or wire identities.
func exchangeDirectOpen(ctx context.Context, user string, exchange directOpenExchange) (directOpenWireResult, error) {
	if exchange == nil {
		return directOpenWireResult{}, errDirectOpenExchangeInvalid
	}
	req, err := encodeDirectOpenRequest(user)
	if err != nil {
		return directOpenWireResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return directOpenWireResult{}, fmt.Errorf("%w: %w", errDirectOpenExchangeCanceled, err)
	}
	result := exchange(ctx, directOpenWireMethod, []byte(req.form().Encode()))
	if err := ctx.Err(); err != nil {
		return directOpenWireResult{}, fmt.Errorf("%w: %w", errDirectOpenExchangeCanceled, err)
	}
	return decodeDirectOpenResponse(req, result)
}
