package slack

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/surface"
)

// The two history methods this classifier knows. Only the method/error pairs
// recorded in testdata are mapped to surface.ErrGone.
const (
	historyWireReplies = "conversations.replies"
	historyWireHistory = "conversations.history"
)

var (
	errHistoryWireTransport   = errors.New("slack: history request failed before a response")
	errHistoryWireUnsupported = errors.New("slack: history classifier does not support this method")
	errHistoryWireStatus      = errors.New("slack: history response had an unexpected HTTP status")
	errHistoryWireMalformed   = errors.New("slack: history response is not a valid API result")
	errHistoryWireAPI         = errors.New("slack: history API call failed")
	errHistoryWireThreadGone  = errors.New("slack: history thread is not found")
	errHistoryWireChannelGone = errors.New("slack: history channel is not found or not accessible")
)

// historyWireError keeps diagnostics to a fixed message: neither the response
// body nor the transport error's text is printed, since either may carry
// message text, identifiers or credentials. The causes stay matchable with
// errors.Is and errors.As.
type historyWireError struct {
	kind  error
	cause error
}

func (e *historyWireError) Error() string { return e.kind.Error() }

func (e *historyWireError) Unwrap() []error {
	if e.cause == nil {
		return []error{e.kind}
	}
	return []error{e.kind, e.cause}
}

// classifyHistoryWire says whether one conversations.replies or
// conversations.history call succeeded at the API level. A nil error means
// only that: it does not decode messages, check them, or say anything about
// pagination.
//
// transportErr is the failure, if any, that left no response; it wins over
// status and body and never classifies as gone. An HTTP status other than
// 200 fails. With 200 the body must be one JSON object whose "ok" is a
// boolean: true succeeds, false needs a string "error". Invalid UTF-8,
// repeated members and case variants of "ok" or "error" are refused before
// classification. Failures carrying messages or pagination data never map to gone.
// Of the unambiguous failures, only
// thread_not_found from conversations.replies and channel_not_found from
// conversations.history wrap surface.ErrGone; every other failure, and every
// malformed or unsupported input, returns a bounded error that does not.
func classifyHistoryWire(method string, status int, body []byte, transportErr error) error {
	if transportErr != nil {
		return &historyWireError{kind: errHistoryWireTransport, cause: transportErr}
	}
	if method != historyWireReplies && method != historyWireHistory {
		return &historyWireError{kind: errHistoryWireUnsupported}
	}
	if status != 200 {
		return &historyWireError{kind: errHistoryWireStatus}
	}
	// encoding/json replaces invalid UTF-8 and map unmarshalling silently
	// keeps the last duplicate member. Neither may turn uncertainty into gone.
	if !utf8.Valid(body) {
		return &historyWireError{kind: errHistoryWireMalformed}
	}
	fields, err := decodeHistoryWireObject(body)
	if err != nil {
		// The decoder's diagnostics can quote arbitrary response field names.
		return &historyWireError{kind: errHistoryWireMalformed}
	}
	for key := range fields {
		if (strings.EqualFold(key, "ok") && key != "ok") ||
			(strings.EqualFold(key, "error") && key != "error") {
			return &historyWireError{kind: errHistoryWireMalformed}
		}
	}
	rawOK, present := fields["ok"]
	var ok bool
	if !present || !isJSONBool(rawOK) || json.Unmarshal(rawOK, &ok) != nil {
		return &historyWireError{kind: errHistoryWireMalformed}
	}
	rawCode, hasCode := fields["error"]
	if ok {
		if hasCode {
			return &historyWireError{kind: errHistoryWireMalformed}
		}
		return nil
	}
	var code string
	if !hasCode || json.Unmarshal(rawCode, &code) != nil || code == "" || !isJSONString(rawCode) {
		return &historyWireError{kind: errHistoryWireMalformed}
	}
	var goneKind error
	switch {
	case method == historyWireReplies && code == "thread_not_found":
		goneKind = errHistoryWireThreadGone
	case method == historyWireHistory && code == "channel_not_found":
		goneKind = errHistoryWireChannelGone
	default:
		return &historyWireError{kind: errHistoryWireAPI}
	}
	// A gone result cannot also describe a successful history page. Metadata
	// can carry unrelated diagnostics, but a next_cursor is a page result.
	if _, present := fields["messages"]; present {
		return &historyWireError{kind: errHistoryWireMalformed}
	}
	if _, present := fields["has_more"]; present {
		return &historyWireError{kind: errHistoryWireMalformed}
	}
	if raw, present := fields["response_metadata"]; present {
		metadata, err := decodeHistoryWireObject(raw)
		if err != nil {
			return &historyWireError{kind: errHistoryWireMalformed}
		}
		if _, present := metadata["next_cursor"]; present {
			return &historyWireError{kind: errHistoryWireMalformed}
		}
	}
	return &historyWireError{kind: goneKind, cause: surface.ErrGone}
}

// json.Unmarshal accepts null for a bool or string, leaving it zero; the API
// result needs the real literal.
func isJSONBool(raw json.RawMessage) bool {
	s := string(raw)
	return s == "true" || s == "false"
}

func isJSONString(raw json.RawMessage) bool {
	return len(raw) >= 2 && raw[0] == '"'
}
