package slack

import "context"

// pacedHistoryExchange returns a historyExchange that obtains admission from
// the workspace's shared pacer before every call of exchange, so it can be
// supplied to readCapturedHistory or exchangeHistoryPage as is. Neither the
// cursor nor the reading policy changes: the reader still encodes, classifies,
// frames, bounds and chains every page exactly as without pacing.
//
// The reader validates and encodes the exact pending conversations.history or
// conversations.replies request before it calls the returned exchange, so an
// invalid request obtains no admission. The returned exchange itself admits
// only those two methods, keyed by the exact method it is given; reads use
// method pacing only, since channel intervals are reserved for posts. Each
// call, and so each page of a chain, obtains its own admission and then calls
// exchange at most once. Keep one admission across calls and reconnects.
//
// A refused or cancelled admission calls exchange zero times and answers with
// the admission's error and no response, which the reader reports as a
// failure, never as an empty page. Nothing is retried, and no response is read
// as rate-limit evidence: an HTTP 429 or a ratelimited body is a failed page,
// and no Retry-After is published to the pacer. Nil admission or exchange
// returns nil, which the reader refuses before any call.
func pacedHistoryExchange(admission pacedAdmission, exchange historyExchange) historyExchange {
	if admission == nil || exchange == nil {
		return nil
	}
	return func(ctx context.Context, method string, body []byte) historyExchangeResponse {
		if method != historyMethodChannel && method != historyMethodThread {
			return historyExchangeResponse{err: errPacedInvalid}
		}
		var resp historyExchangeResponse
		called := false
		_, err := callPaced(ctx, admission, "", method, pacedRead, 1, func(ctx context.Context) (pacedAttempt, error) {
			called = true
			resp = exchange(ctx, method, body)
			// The reader classifies the answer; nothing here is evidence of a
			// rate limit or of non-application.
			return pacedAttempt{state: pacedSucceeded}, nil
		})
		if !called {
			if err == nil {
				err = errPacedInvalid
			}
			return historyExchangeResponse{err: err}
		}
		return resp
	}
}
