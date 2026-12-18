package slack

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// messageMutationResponse is what the transport read for one pending
// chat.update or chat.delete call. err reports a transport failure: no
// complete response was read, so status and body mean nothing.
type messageMutationResponse struct {
	status int
	body   []byte
	err    error
}

// The only service error recorded as proof that a message is gone: the second
// chat.delete of one message answered HTTP 200 with ok=false and this code.
const slackMessageNotFound = "message_not_found"

// decodeMessageMutationResponse turns the response to req, the exact pending
// mutation it answers, into normalized evidence for mutateMessage. It issues
// nothing and never asks for a retry.
//
// Applied needs HTTP 200, ok=true and the echoed channel and ts equal to
// req's channel and message ID. Slack identifies a message by those two;
// chat.delete echoes no thread, so the thread is not compared. An edit's
// response must carry the updated message object, which a delete's lacks;
// the echoed text never identifies the message. Gone is only the recorded
// delete answer: HTTP 200, ok=false, error message_not_found. Everything
// else, including that answer to an edit, returns a zero result and an error
// wrapping errMessageMutationUncertain or errMessageMutationMismatch. Errors
// hold no replacement text, body or service text. Both the result and the
// updated-message object must be unambiguous JSON objects with exact keys.
func decodeMessageMutationResponse(req messageMutationRequest, resp messageMutationResponse) (messageMutationResult, error) {
	if req.ref.Conv.Channel == "" || req.ref.ID == "" || (req.op != messageEdit && req.op != messageDelete) {
		return messageMutationResult{}, errMessageMutationInvalid
	}
	if resp.err != nil {
		// Context errors carry no service text; keep them for the caller.
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
			if errors.Is(resp.err, cause) {
				return messageMutationResult{}, fmt.Errorf("slack: message mutation response not read: %w: %w", errMessageMutationUncertain, cause)
			}
		}
		return messageMutationResult{}, fmt.Errorf("slack: message mutation response not read: %w", errMessageMutationUncertain)
	}
	if resp.status != 200 {
		return messageMutationResult{}, fmt.Errorf("slack: message mutation answered HTTP %d: %w", resp.status, errMessageMutationUncertain)
	}
	fields, valid := mutationResponseObject(resp.body)
	if !valid {
		return messageMutationResult{}, fmt.Errorf("slack: message mutation response is not an unambiguous JSON object: %w", errMessageMutationUncertain)
	}
	ok, isBool := wireBool(fields["ok"])
	if !isBool {
		return messageMutationResult{}, fmt.Errorf("slack: message mutation response has no boolean ok: %w", errMessageMutationUncertain)
	}
	if !ok {
		for _, key := range []string{"channel", "ts", "message"} {
			if _, present := fields[key]; present {
				return messageMutationResult{}, fmt.Errorf("slack: refused mutation response carries success fields: %w", errMessageMutationUncertain)
			}
		}
		code, _ := wireString(fields["error"])
		if code == slackMessageNotFound && req.op == messageDelete {
			return messageMutationResult{op: req.op, ref: req.ref, state: messageMutationGone}, nil
		}
		return messageMutationResult{}, fmt.Errorf("slack: message mutation was refused: %w", errMessageMutationUncertain)
	}
	if _, hasError := fields["error"]; hasError {
		return messageMutationResult{}, fmt.Errorf("slack: message mutation response is both ok and an error: %w", errMessageMutationUncertain)
	}
	channel, hasChannel := wireString(fields["channel"])
	ts, hasTS := wireString(fields["ts"])
	if !hasChannel || !hasTS || channel == "" || ts == "" {
		return messageMutationResult{}, fmt.Errorf("slack: message mutation response does not echo its message: %w", errMessageMutationUncertain)
	}
	if channel != req.ref.Conv.Channel || ts != req.ref.ID {
		return messageMutationResult{}, fmt.Errorf("slack: message mutation response echoes another message: %w", errMessageMutationMismatch)
	}
	message, hasMessage := fields["message"]
	switch req.op {
	case messageEdit:
		if _, valid := mutationResponseObject(message); !hasMessage || !valid {
			return messageMutationResult{}, fmt.Errorf("slack: edit response carries no updated message: %w", errMessageMutationMismatch)
		}
	case messageDelete:
		if hasMessage {
			return messageMutationResult{}, fmt.Errorf("slack: delete response carries an updated message: %w", errMessageMutationMismatch)
		}
	}
	return messageMutationResult{op: req.op, ref: req.ref, state: messageMutationApplied}, nil
}

// Reuse the merged post decoder's structural reader: it rejects duplicate
// decoded keys, invalid UTF-8 and anything after the object. Refuse case
// variants of recognized result/identity keys as well, even if the canonical
// spelling is absent. Unknown fields remain opaque; nested message objects
// receive the same checks when parsed, but content/author objects do not.
func mutationResponseObject(raw []byte) (map[string]json.RawMessage, bool) {
	fields, valid := postAckObject(raw)
	if !valid {
		return nil, false
	}
	for key := range fields {
		for _, recognized := range []string{"ok", "error", "channel", "ts", "message", "thread_ts"} {
			if key != recognized && strings.EqualFold(key, recognized) {
				return nil, false
			}
		}
	}
	return fields, true
}

// wireBool and wireString accept only a JSON value of exactly that type.
func wireBool(raw json.RawMessage) (bool, bool) {
	var v *bool
	if raw == nil || json.Unmarshal(raw, &v) != nil || v == nil {
		return false, false
	}
	return *v, true
}

func wireString(raw json.RawMessage) (string, bool) {
	var v *string
	if raw == nil || json.Unmarshal(raw, &v) != nil || v == nil {
		return "", false
	}
	return *v, true
}
