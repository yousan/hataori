package slack

import (
	"context"
	"errors"
)

// historyExchangeResponse is what one injected history exchange read: the
// HTTP status and the complete response body, or the failure that left no
// complete response.
type historyExchangeResponse struct {
	status int
	body   []byte
	err    error
}

// historyExchange sends one encoded conversations.history or
// conversations.replies call, method and form body exactly as given, and
// reports what it read. It is injected: this file opens no connection, holds
// no credential, paces nothing and never retries.
type historyExchange func(ctx context.Context, method string, body []byte) historyExchangeResponse

// These errors are fixed text: they never carry an identity, a cursor, the
// response body or the exchange's own error text.
var (
	errHistoryExchangeInvalid  = errors.New("slack: history exchange requires an exchange")
	errHistoryExchangeCanceled = errors.New("slack: history exchange was canceled")
	errHistoryExchangePage     = errors.New("slack: history exchange response is not a valid page")
	errHistoryExchangeBound    = errors.New("slack: history exchange page exceeds the requested message bound")
)

// historyExchangeError keeps a fixed diagnostic while its cause, a context
// error, stays matchable with errors.Is.
type historyExchangeError struct {
	kind  error
	cause error
}

func (e *historyExchangeError) Error() string { return e.kind.Error() }

func (e *historyExchangeError) Unwrap() []error {
	if e.cause == nil {
		return []error{e.kind}
	}
	return []error{e.kind, e.cause}
}

// exchangeHistoryPage reads one page of req through one call of exchange and
// returns its raw messages, in service order, with the exact opaque
// continuation. It does not parse authors, project messages, persist a cursor
// or read a second page.
//
// The request is encodeHistoryRequestWire(req, pageLimit), and exchange gets
// exactly that method and body. Invalid input, including a nil exchange, a
// request that cannot be encoded or a context already done, calls exchange
// zero times; anything else calls it exactly once, and nothing is retried.
//
// The outcome is classified with classifyHistoryWire against the method that
// was sent, before any page is decoded: a missing thread or channel stays an
// error that wraps surface.ErrGone and never passes for an empty page. A
// successful result is framed by decodeHistoryPageWire. The page may hold at
// most req.Limit messages, the reader's remaining raw-message budget: the
// serialized limit asks the service for no more than that, but
// conversations.replies is recorded returning the thread root besides its
// limit. A transport failure, a cancellation, a refused or malformed answer or
// a page over the bound returns no page at all. Errors are fixed text and hold
// no identity, cursor, response body or exchange error text.
func exchangeHistoryPage(ctx context.Context, req historyReadRequest, pageLimit int, exchange historyExchange) (historyWirePage, error) {
	if exchange == nil {
		return historyWirePage{}, errHistoryExchangeInvalid
	}
	wire, err := encodeHistoryRequestWire(req, pageLimit)
	if err != nil {
		return historyWirePage{}, err
	}
	if err := ctx.Err(); err != nil {
		return historyWirePage{}, &historyExchangeError{kind: errHistoryExchangeCanceled, cause: err}
	}
	resp := exchange(ctx, wire.Method, wire.Body)
	// A caller that stopped waiting gets no page, even if the service answered.
	if err := ctx.Err(); err != nil {
		return historyWirePage{}, &historyExchangeError{kind: errHistoryExchangeCanceled, cause: err}
	}
	if err := classifyHistoryWire(wire.Method, resp.status, resp.body, resp.err); err != nil {
		return historyWirePage{}, err
	}
	page, err := decodeHistoryPageWire(resp.body)
	if err != nil {
		// The decoder's text may quote a field name or code from the body.
		return historyWirePage{}, errHistoryExchangePage
	}
	if len(page.Messages) > req.Limit {
		return historyWirePage{}, errHistoryExchangeBound
	}
	return page, nil
}
