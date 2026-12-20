package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"
)

// directOpenWireMethod is the Web API method the recorded direct opens used.
const directOpenWireMethod = "conversations.open"

// directOpenWireRequest is one conversations.open request for exactly one
// user identity. Build it with encodeDirectOpenRequest; the zero value is not
// a request and is refused by decodeDirectOpenResponse.
type directOpenWireRequest struct {
	user string
}

// directOpenHTTPResult is the HTTP result the caller has correlated with one
// directOpenWireRequest. Err is a transport failure, in which case Status and
// Body mean nothing; otherwise they are what the service returned, unchanged.
type directOpenHTTPResult struct {
	Err    error
	Status int
	Body   []byte
}

// directOpenWireFlag is a boolean that the response may carry. Present is
// false when the field was absent, and then Value is false too.
type directOpenWireFlag struct {
	Present bool
	Value   bool
}

// directOpenWireResult holds only what one successful response carried: the
// opened conversation's channel ID and the no_op and already_open flags. The
// response does not echo the requested user or name a workspace, so the result
// names neither, and it says nothing about whether the conversation is direct.
// None of that may be inferred from the channel ID's form or from the flags.
// The eventual authenticated caller must establish the person, workspace and
// direct-conversation evidence itself before it builds a directOpenResult.
type directOpenWireResult struct {
	Channel     string
	NoOp        directOpenWireFlag
	AlreadyOpen directOpenWireFlag
}

// These errors are fixed text: they never carry a user ID, channel ID,
// response body, service error code or transport error text.
var (
	errDirectOpenUser      = errors.New("slack: direct open requires exactly one nonempty user identity")
	errDirectOpenTransport = errors.New("slack: direct open request failed in transport")
	errDirectOpenStatus    = errors.New("slack: direct open response has an unexpected HTTP status")
	errDirectOpenMalformed = errors.New("slack: direct open response is not one complete, unambiguous JSON object")
	errDirectOpenRejected  = errors.New("slack: direct open response does not report API success")
	errDirectOpenIdentity  = errors.New("slack: direct open response lacks a channel identity")
)

// encodeDirectOpenRequest builds the request for one explicit user identity,
// kept exactly as given: no trimming, case change or lookup. The users
// parameter also takes a comma-separated list, which would open a group
// conversation, so a value holding a comma is refused, as are an empty or
// invalid UTF-8 value. Accepting a value authorizes nothing and proves
// nothing about who it names.
func encodeDirectOpenRequest(user string) (directOpenWireRequest, error) {
	if !directOpenWireUser(user) {
		return directOpenWireRequest{}, errDirectOpenUser
	}
	return directOpenWireRequest{user: user}, nil
}

func directOpenWireUser(user string) bool {
	return user != "" && utf8.ValidString(user) && !strings.Contains(user, ",")
}

// form is the request's application/x-www-form-urlencoded body parameters.
func (r directOpenWireRequest) form() url.Values {
	return url.Values{"users": {r.user}}
}

// decodeDirectOpenResponse reads the result correlated with req. It needs a
// successful transport, HTTP 200, a literal ok=true with no error field, and a
// channel object whose id is a nonempty string. no_op and already_open must be
// booleans where present and are reported only as observed. Any other
// outcome, including incomplete, trailing or ambiguous JSON, duplicated keys
// or case aliases of read fields, returns a zero result and an error. Errors
// from a cancelled or expired context stay visible to errors.Is; no other
// cause text is kept.
func decodeDirectOpenResponse(req directOpenWireRequest, result directOpenHTTPResult) (directOpenWireResult, error) {
	if !directOpenWireUser(req.user) {
		return directOpenWireResult{}, errDirectOpenUser
	}
	if result.Err != nil {
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
			if errors.Is(result.Err, cause) {
				return directOpenWireResult{}, fmt.Errorf("%w: %w", errDirectOpenTransport, cause)
			}
		}
		return directOpenWireResult{}, errDirectOpenTransport
	}
	if result.Status != http.StatusOK {
		return directOpenWireResult{}, errDirectOpenStatus
	}
	top, ok := directOpenWireObject(result.Body)
	if !ok || !wireKeysCanonical(top, "ok", "error", "channel", "no_op", "already_open") {
		return directOpenWireResult{}, errDirectOpenMalformed
	}
	// API errors arrive with HTTP 200 and ok=false; only a literal true is
	// success, and a success must not also report an error.
	if raw, present := top["ok"]; !present || string(bytes.TrimSpace(raw)) != "true" {
		return directOpenWireResult{}, errDirectOpenRejected
	}
	if _, present := top["error"]; present {
		return directOpenWireResult{}, errDirectOpenRejected
	}
	var out directOpenWireResult
	if out.NoOp, ok = directOpenWireBool(top, "no_op"); !ok {
		return directOpenWireResult{}, errDirectOpenMalformed
	}
	if out.AlreadyOpen, ok = directOpenWireBool(top, "already_open"); !ok {
		return directOpenWireResult{}, errDirectOpenMalformed
	}
	raw, present := top["channel"]
	if !present {
		return directOpenWireResult{}, errDirectOpenIdentity
	}
	channel, ok := directOpenWireObject(raw)
	if !ok || !wireKeysCanonical(channel, "id") {
		return directOpenWireResult{}, errDirectOpenMalformed
	}
	if out.Channel, ok = directOpenWireString(channel, "id"); !ok {
		return directOpenWireResult{}, errDirectOpenIdentity
	}
	return out, nil
}

// directOpenWireObject reads exactly one JSON object and nothing after it.
// Keys match exactly, and a repeated key refuses the object instead of
// letting one copy win.
func directOpenWireObject(raw []byte) (map[string]json.RawMessage, bool) {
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

// directOpenWireString reads a field that must be a nonempty JSON string.
func directOpenWireString(fields map[string]json.RawMessage, key string) (string, bool) {
	raw := bytes.TrimSpace(fields[key])
	var s string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &s) != nil || s == "" {
		return "", false
	}
	return s, true
}

// directOpenWireBool reads an optional field that must be a JSON boolean when
// present; null or any other type is refused.
func directOpenWireBool(fields map[string]json.RawMessage, key string) (directOpenWireFlag, bool) {
	raw, present := fields[key]
	if !present {
		return directOpenWireFlag{}, true
	}
	switch string(bytes.TrimSpace(raw)) {
	case "true":
		return directOpenWireFlag{Present: true, Value: true}, true
	case "false":
		return directOpenWireFlag{Present: true}, true
	}
	return directOpenWireFlag{}, false
}
