package slack

import (
	"errors"
	"net/url"
	"strconv"
	"unicode/utf8"
)

// historyWireRequest is one conversations.history or conversations.replies
// call: the Web API method and its application/x-www-form-urlencoded body.
// It carries no credential and is not sent by this package.
type historyWireRequest struct {
	Method string
	Body   []byte
}

const (
	historyMethodChannel = "conversations.history"
	historyMethodThread  = "conversations.replies"
)

// encodeHistoryRequestWire encodes one page request of a bounded history
// read. A thread reads conversations.replies with its root as ts; a channel or
// direct conversation reads conversations.history. All identities, After and
// the opaque Continuation are sent byte for byte: nothing is parsed out of,
// canonicalized in or substituted for them.
//
// The serialized limit is pageLimit, lowered to req.Limit, the remaining
// message budget, so a page request never asks for more than the reader may
// still accept. An empty After is the reader's initial cursor and sends no
// oldest; otherwise After and a thread root follow the merged history cursor
// contract. Invalid input returns an error and no request.
func encodeHistoryRequestWire(req historyReadRequest, pageLimit int) (historyWireRequest, error) {
	conv := req.Conv
	if conv.Channel == "" {
		return historyWireRequest{}, errors.New("slack: history request requires a channel")
	}
	// Refuse malformed UTF-8 rather than send an identity or cursor the
	// service would read as something else.
	for _, s := range []string{conv.Channel, conv.Thread, req.After, req.Continuation} {
		if !utf8.ValidString(s) {
			return historyWireRequest{}, errors.New("slack: history request requires valid UTF-8")
		}
	}
	if req.After != "" {
		if _, ok := parseHistoryTimestamp(req.After); !ok {
			return historyWireRequest{}, errors.New("slack: invalid history request cursor")
		}
	}
	if conv.Thread != "" {
		if _, ok := parseHistoryTimestamp(conv.Thread); !ok {
			return historyWireRequest{}, errors.New("slack: invalid history request thread root")
		}
	}
	if pageLimit <= 0 || req.Limit <= 0 {
		return historyWireRequest{}, errors.New("slack: history request requires a positive limit")
	}
	limit := min(pageLimit, req.Limit)

	form := url.Values{}
	form.Set("channel", conv.Channel)
	form.Set("limit", strconv.Itoa(limit))
	if req.After != "" {
		form.Set("oldest", req.After)
	}
	form.Set("include_all_metadata", "true")
	method := historyMethodChannel
	if conv.Thread != "" {
		method = historyMethodThread
		form.Set("ts", conv.Thread)
	}
	if req.Continuation != "" {
		form.Set("cursor", req.Continuation)
	}
	return historyWireRequest{Method: method, Body: []byte(form.Encode())}, nil
}
