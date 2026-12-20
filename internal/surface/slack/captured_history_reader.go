package slack

import (
	"bytes"
	"context"
	"errors"

	"github.com/yousan/hataori/internal/surface"
)

// These errors are fixed text: they never carry an identity, a cursor or a
// response body.
var (
	errCapturedHistoryInvalid   = errors.New("slack: captured history requires an exchange, a projector and a positive page limit")
	errCapturedHistoryRawBudget = errors.New("slack: history raw-message budget exhausted before the final page")
)

// readCapturedHistory reads the bounded history of conv after the exact
// timestamp cursor after, one page per call of exchange, and returns the
// included messages once each, oldest first. It composes the merged pieces
// without changing them: exchangeHistoryPage encodes, sends, classifies and
// frames each page; projectHistoryPage projects the accepted body with
// project; readHistory follows the exact opaque continuations and reduces the
// pages. Nothing is persisted, paced or retried.
//
// maxPages bounds the exchanges. maxRaw bounds the raw messages of every page
// together, counted as the service returned them, before project omits any
// and before readHistory drops duplicates or messages at or before after:
// readHistory alone counts only included messages, so a projector that omits
// messages could otherwise pull pages without bound. Each request asks for
// at most pageLimit messages, lowered to the raw budget still left, and a
// page holding more than that is refused before it is projected. When the
// budget is spent before the service reports the final page, no further page
// is requested and the read fails.
//
// A page whose messages are all omitted still continues the chain. Any
// failure, including a repeated continuation, a message projected outside
// conv, a gone conversation (matchable with surface.ErrGone), a cancellation,
// a transport failure or exhausted bounds, returns Complete false and no
// messages, so it cannot pass for a complete empty history or advance a
// cursor. Invalid input calls exchange zero times.
func readCapturedHistory(ctx context.Context, conv surface.Conversation, after string, maxPages, maxRaw, pageLimit int, exchange historyExchange, project historyMessageProjector) (historyReadResult, error) {
	if exchange == nil || project == nil || pageLimit <= 0 {
		return historyReadResult{}, errCapturedHistoryInvalid
	}
	rawLeft := maxRaw
	read := func(ctx context.Context, req historyReadRequest) (historyReadPage, error) {
		if rawLeft <= 0 {
			return historyReadPage{}, errCapturedHistoryRawBudget
		}
		// readHistory's own budget counts included messages only, so it is
		// never below the raw budget; the lower of the two is sent.
		req.Limit = min(req.Limit, rawLeft)
		var body []byte
		keep := func(ctx context.Context, method string, wire []byte) historyExchangeResponse {
			resp := exchange(ctx, method, wire)
			// The exchange may reuse its buffer once it returns.
			body = bytes.Clone(resp.body)
			return resp
		}
		wire, err := exchangeHistoryPage(ctx, req, pageLimit, keep)
		if err != nil {
			return historyReadPage{}, err
		}
		// Every raw message is spent, whatever projection keeps of it.
		rawLeft -= len(wire.Messages)
		return projectHistoryPage(req, body, req.Limit, project)
	}
	return readHistory(ctx, conv, after, maxPages, maxRaw, read)
}
