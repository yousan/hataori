package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/surface"
)

// postHTTPResult is one chat.postMessage HTTP result, already correlated by
// the caller with the request it answers. Err is a transport failure; Status
// and Body are what the service returned, unchanged.
type postHTTPResult struct {
	Err    error
	Status int
	Body   []byte
}

// These errors are fixed text: they never carry the response body, a service
// error code, an identifier or the posted message.
var (
	errPostAckInvalid   = errors.New("slack: post acknowledgement requires a pending conversation")
	errPostAckTransport = errors.New("slack: post request failed in transport; reconciliation required")
	errPostAckStatus    = errors.New("slack: post response has an unexpected HTTP status; reconciliation required")
	errPostAckMalformed = errors.New("slack: post response is not one complete, unambiguous JSON acknowledgement; reconciliation required")
	errPostAckRejected  = errors.New("slack: post response does not report API success; reconciliation required")
	errPostAckIdentity  = errors.New("slack: post response lacks a canonical message identity; reconciliation required")
	errPostAckMismatch  = errors.New("slack: post response is for another target; reconciliation required")
)

// decodePostAcknowledgement returns the exact reference of a message that the
// service reports it accepted for pending: pending itself as the conversation
// and the posted message's ts as the ID. Any failed transport, non-200 status,
// incomplete or ambiguous JSON, missing ok=true, missing or non-canonical
// identity, or disagreement with pending refuses with no reference.
//
// The top-level channel and ts are required; message.ts, message.channel and a
// top-level thread_ts must agree with them where present. A reply needs
// message.thread_ts equal to pending.Thread; a channel post must not carry one.
// Timestamps are compared as exact strings and never parsed as numbers.
//
// Keys match exactly. A key that differs only in case from one this decoder
// reads, at the top level or among the message echo's identity fields, makes
// the acknowledgement ambiguous and refuses it, with or without the canonical
// key beside it: a reader that folds case could take the other copy. Fields
// the decoder does not read stay opaque.
//
// The reference is observed evidence of one post only. Metadata in the
// response is not read: it neither supplies nor confirms a delivery key, and
// nothing here marks history complete or recovers a lost response. Accepting a
// reference does not mean the whole requested content was delivered; Slack may
// truncate overlong text. Request sizing and binding the caller's key to the
// content it posted remain the caller's obligations.
func decodePostAcknowledgement(pending surface.Conversation, result postHTTPResult) (surface.MessageRef, error) {
	if pending.Channel == "" {
		return surface.MessageRef{}, errPostAckInvalid
	}
	if result.Err != nil {
		return surface.MessageRef{}, errPostAckTransport
	}
	if result.Status != http.StatusOK {
		return surface.MessageRef{}, errPostAckStatus
	}
	top, ok := postAckObject(result.Body)
	if !ok {
		return surface.MessageRef{}, errPostAckMalformed
	}
	// The overlong markdown failure arrives with status 200 and ok=false; only
	// a literal true is success, and a success must not also report an error.
	if okRaw, present := top["ok"]; !present || string(okRaw) != "true" {
		return surface.MessageRef{}, errPostAckRejected
	}
	if _, present := top["error"]; present {
		return surface.MessageRef{}, errPostAckRejected
	}
	if postAckCaseAlias(top, postAckTopFields) {
		return surface.MessageRef{}, errPostAckMalformed
	}
	channel, ok := postAckString(top, "channel", true)
	if !ok {
		return surface.MessageRef{}, errPostAckIdentity
	}
	ts, ok := postAckString(top, "ts", true)
	if !ok || !canonicalPostTS(ts) {
		return surface.MessageRef{}, errPostAckIdentity
	}
	if channel != pending.Channel || ts == pending.Thread {
		return surface.MessageRef{}, errPostAckMismatch
	}
	thread, ok := postAckString(top, "thread_ts", false)
	if !ok {
		return surface.MessageRef{}, errPostAckMalformed
	}
	if thread != "" && thread != pending.Thread {
		return surface.MessageRef{}, errPostAckMismatch
	}

	var message map[string]json.RawMessage
	if raw, present := top["message"]; present {
		if message, ok = postAckObject(raw); !ok || postAckCaseAlias(message, postAckMessageFields) {
			return surface.MessageRef{}, errPostAckMalformed
		}
	}
	// A reply is confirmed only by the message echo naming its root.
	if message == nil && pending.Thread != "" {
		return surface.MessageRef{}, errPostAckIdentity
	}
	if message != nil {
		messageTS, ok := postAckString(message, "ts", false)
		if !ok {
			return surface.MessageRef{}, errPostAckMalformed
		}
		if messageTS != "" && messageTS != ts {
			return surface.MessageRef{}, errPostAckMismatch
		}
		messageChannel, ok := postAckString(message, "channel", false)
		if !ok {
			return surface.MessageRef{}, errPostAckMalformed
		}
		if messageChannel != "" && messageChannel != channel {
			return surface.MessageRef{}, errPostAckMismatch
		}
		messageThread, ok := postAckString(message, "thread_ts", false)
		if !ok {
			return surface.MessageRef{}, errPostAckMalformed
		}
		if messageThread != pending.Thread {
			return surface.MessageRef{}, errPostAckMismatch
		}
	}
	return surface.MessageRef{Conv: pending, ID: ts}, nil
}

// postAckObject reads exactly one JSON object and nothing after it. Keys match
// exactly, unlike encoding/json's case-insensitive struct fields, and a
// repeated key refuses the object instead of letting the last copy win.
func postAckObject(raw []byte) (map[string]json.RawMessage, bool) {
	if !utf8.Valid(raw) {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, false
	}
	fields := make(map[string]json.RawMessage)
	for dec.More() {
		tok, err := dec.Token()
		key, isKey := tok.(string)
		if err != nil || !isKey {
			return nil, false
		}
		if _, dup := fields[key]; dup {
			return nil, false
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, false
		}
		fields[key] = value
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	return fields, true
}

// The keys decodePostAcknowledgement reads in the result and in its message
// echo. Only these are checked for case aliases.
var (
	postAckTopFields     = []string{"ok", "error", "channel", "ts", "thread_ts", "message"}
	postAckMessageFields = []string{"ts", "channel", "thread_ts"}
)

// postAckCaseAlias reports whether fields holds a key that is not one of read
// but equals one of them under Unicode case folding, such as "TS" or "Ok".
func postAckCaseAlias(fields map[string]json.RawMessage, read []string) bool {
	for key := range fields {
		for _, name := range read {
			if key != name && strings.EqualFold(key, name) {
				return true
			}
		}
	}
	return false
}

// postAckString reads one field that must be a JSON string when present. An
// absent optional field reads as "" and true; null or any other type is false.
func postAckString(fields map[string]json.RawMessage, key string, required bool) (string, bool) {
	raw, present := fields[key]
	if !present {
		return "", !required
	}
	raw = bytes.TrimSpace(raw)
	var s string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &s) != nil || s == "" {
		return "", false
	}
	return s, true
}

// canonicalPostTS accepts Slack's message timestamp form: nonzero seconds
// without a leading zero, a dot and exactly six fractional digits. The string
// stays the identity as given, so equal references compare equal as strings.
func canonicalPostTS(ts string) bool {
	dot := len(ts) - 7
	if dot < 1 || ts[dot] != '.' || ts[0] == '0' {
		return false
	}
	for i := range len(ts) {
		if i != dot && (ts[i] < '0' || ts[i] > '9') {
			return false
		}
	}
	return true
}
