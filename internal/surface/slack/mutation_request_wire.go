package slack

import (
	"encoding/json"
	"errors"
	"unicode/utf8"
)

// The Web API methods behind the two message mutations.
const (
	slackChatUpdate = "chat.update"
	slackChatDelete = "chat.delete"
)

// messageMutationWire is the request one pending mutation sends: the Web API
// method and its JSON body. It is not sent, paced or retried here.
type messageMutationWire struct {
	method string
	body   []byte
}

// messageMutationWireBody lists the only fields a mutation sends. Text is a
// pointer so an edit always carries it, even when empty, and a delete never
// does.
type messageMutationWireBody struct {
	Channel string  `json:"channel"`
	TS      string  `json:"ts"`
	Text    *string `json:"text,omitempty"`
}

// This diagnostic is a fixed string: it never carries replacement text, IDs
// or any part of the request.
var errMessageMutationWire = errors.New("slack: message mutation request needs an edit or delete of one exact message in valid UTF-8")

// encodeMessageMutationRequest selects chat.update for an edit and
// chat.delete for a delete and encodes req's exact target: channel is the
// conversation's channel and ts is the message's own ID. The conversation's
// thread is never sent; a reply is addressed by its own ID, not its root.
// An edit carries its replacement text unchanged; a delete carries no text.
//
// An unknown operation, a missing channel or message ID, a delete with text,
// or invalid UTF-8 in any value produces no request. Values are never
// trimmed, parsed, rounded or repaired.
func encodeMessageMutationRequest(req messageMutationRequest) (messageMutationWire, error) {
	ref := req.ref
	if ref.Conv.Channel == "" || ref.ID == "" {
		return messageMutationWire{}, errMessageMutationWire
	}
	// JSON replaces malformed UTF-8; refuse it rather than change a value.
	if !utf8.ValidString(ref.Conv.Channel) || !utf8.ValidString(ref.ID) || !utf8.ValidString(req.text) {
		return messageMutationWire{}, errMessageMutationWire
	}
	body := messageMutationWireBody{Channel: ref.Conv.Channel, TS: ref.ID}
	var method string
	switch req.op {
	case messageEdit:
		method = slackChatUpdate
		text := req.text
		body.Text = &text
	case messageDelete:
		if req.text != "" {
			return messageMutationWire{}, errMessageMutationWire
		}
		method = slackChatDelete
	default:
		return messageMutationWire{}, errMessageMutationWire
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return messageMutationWire{}, errMessageMutationWire
	}
	return messageMutationWire{method: method, body: encoded}, nil
}
