package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// historyWirePage is the framing of one conversations.history or
// conversations.replies response body. Messages are raw JSON objects in
// service order, each in its own buffer; nothing in them is interpreted.
// An empty Next means the service explicitly reported the final page.
type historyWirePage struct {
	Messages []json.RawMessage
	Next     string
}

// decodeHistoryPageWire decodes the page framing only. It never infers
// authors, builds Inbound values, or reorders or deduplicates messages, and it
// decodes no number, so timestamps and nested metadata keep their exact text.
// A failed call, a limited page, or missing or contradictory pagination fields
// return an error rather than a page that could pass for complete history.
// Diagnostics are fixed text and never retain response or JSON parser detail.
// The result shares no memory with body.
func decodeHistoryPageWire(body []byte) (historyWirePage, error) {
	fields, err := decodeHistoryWireObject(body)
	if err != nil {
		return historyWirePage{}, fmt.Errorf("slack: history page: %w", err)
	}
	ok, isBool := historyWireBool(fields["ok"])
	if !isBool {
		return historyWirePage{}, errors.New("slack: history page without a boolean ok")
	}
	if !ok {
		// Preserve the recorded codes as fixed diagnostics, never arbitrary text.
		code, _ := historyWireString(fields["error"])
		switch code {
		case "thread_not_found":
			return historyWirePage{}, errors.New(`slack: history page error "thread_not_found"`)
		case "channel_not_found":
			return historyWirePage{}, errors.New(`slack: history page error "channel_not_found"`)
		}
		return historyWirePage{}, errors.New("slack: history page error")
	}
	if raw, present := fields["is_limited"]; present {
		limited, isBool := historyWireBool(raw)
		if !isBool {
			return historyWirePage{}, errors.New("slack: history page with a non-boolean is_limited")
		}
		if limited {
			return historyWirePage{}, errors.New("slack: history page is limited")
		}
	}
	hasMore, isBool := historyWireBool(fields["has_more"])
	if !isBool {
		return historyWirePage{}, errors.New("slack: history page without a boolean has_more")
	}
	next, err := historyWireNextCursor(fields)
	if err != nil {
		return historyWirePage{}, err
	}
	if hasMore && next == "" {
		return historyWirePage{}, errors.New("slack: history page has more without a next cursor")
	}
	if !hasMore && next != "" {
		return historyWirePage{}, errors.New("slack: final history page carries a next cursor")
	}
	rawMessages, present := fields["messages"]
	if !present || len(rawMessages) == 0 || rawMessages[0] != '[' {
		return historyWirePage{}, errors.New("slack: history page without a messages array")
	}
	var messages []json.RawMessage
	if err := json.Unmarshal(rawMessages, &messages); err != nil {
		return historyWirePage{}, errors.New("slack: history page messages are invalid")
	}
	page := historyWirePage{Next: next}
	for _, message := range messages {
		if len(message) == 0 || message[0] != '{' {
			return historyWirePage{}, errors.New("slack: history page message is not an object")
		}
		page.Messages = append(page.Messages, bytes.Clone(message))
	}
	return page, nil
}

// historyWireNextCursor returns the opaque next_cursor, or "" when the
// response metadata or its cursor is absent or empty.
func historyWireNextCursor(fields map[string]json.RawMessage) (string, error) {
	raw, present := fields["response_metadata"]
	if !present {
		return "", nil
	}
	metadata, err := decodeHistoryWireObject(raw)
	if err != nil {
		return "", fmt.Errorf("slack: history page response_metadata: %w", err)
	}
	rawCursor, present := metadata["next_cursor"]
	if !present {
		return "", nil
	}
	cursor, isString := historyWireString(rawCursor)
	if !isString {
		return "", errors.New("slack: history page with a non-string next_cursor")
	}
	return cursor, nil
}

// decodeHistoryWireObject splits exactly one JSON object into its fields. A
// repeated field could hide a contradiction, so it is refused, as is any
// truncated or trailing input.
func decodeHistoryWireObject(raw []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil {
		return nil, errors.New("invalid JSON object")
	} else if delim, isDelim := tok.(json.Delim); !isDelim || delim != '{' {
		return nil, errors.New("not a JSON object")
	}
	fields := make(map[string]json.RawMessage)
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, errors.New("invalid JSON object")
		}
		key, isKey := tok.(string)
		if !isKey {
			return nil, errors.New("invalid object key")
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, errors.New("invalid JSON object")
		}
		if _, repeated := fields[key]; repeated {
			return nil, errors.New("repeated object field")
		}
		fields[key] = value
	}
	if _, err := dec.Token(); err != nil {
		return nil, errors.New("invalid JSON object")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("data after the JSON object")
	}
	return fields, nil
}

func historyWireBool(raw json.RawMessage) (value, ok bool) {
	switch string(raw) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

func historyWireString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || raw[0] != '"' {
		return "", false
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", false
	}
	return value, true
}
