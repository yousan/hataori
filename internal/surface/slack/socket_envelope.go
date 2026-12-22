package slack

import (
	"bytes"
	"encoding/json"
	"errors"
)

type socketEnvelopeKind uint8

const (
	socketEnvelopeHello socketEnvelopeKind = iota + 1
	socketEnvelopeEvent
	socketEnvelopeInteractive
)

// Decode failures form a closed set. They never wrap a decoder error or quote
// any received value, so no payload, token or response URL can reach a log.
var (
	errSocketEnvelopeMalformed   = errors.New("slack: socket envelope is malformed")
	errSocketEnvelopeIdentity    = errors.New("slack: socket envelope lacks a required identity")
	errSocketEnvelopeUnsupported = errors.New("slack: socket envelope kind is unsupported")
)

// socketEnvelope holds the facts of one received Socket Mode frame.
//
// AckID is the envelope_id that this one delivery needs acknowledged. It is not
// the identity of what was delivered: a retried event arrives in a new envelope
// with the same Event.ID, and an interaction redelivery keeps its Action.
type socketEnvelope struct {
	Kind    socketEnvelopeKind
	AckID   string          // empty for hello, which needs no ACK
	Payload json.RawMessage // opaque copy of the payload; nil for hello
	Event   socketEventFacts
	Action  socketActionIdentity
}

// socketEventFacts is set only for an events_api envelope. ID is the event
// identity for receipts; Retry describes this delivery and is not part of it.
type socketEventFacts struct {
	ID    string
	Retry socketRetry
}

// socketRetry is optional delivery metadata. HasAttempt is false when the
// envelope carried no retry_attempt.
type socketRetry struct {
	HasAttempt bool
	Attempt    int
	Reason     string
}

// socketActionIdentity is set only for an interactive envelope. The recordings
// show distinct clicks differing in trigger and action time while a redelivery
// repeats all of them, and interactive envelopes carry no retry fields.
type socketActionIdentity struct {
	Trigger string
	Block   string
	Action  string
	Time    string
}

// decodeSocketEnvelope turns the bytes of one received Socket Mode frame into
// envelope facts. It is pure: it sends no ACK, calls no sink, commits no
// receipt and opens no connection. Every failure returns the zero envelope, so
// nothing partial can be dispatched. Shapes absent from the recordings
// (disconnect, slash commands, other payload types, several actions) are
// unsupported rather than guessed. Keys match exactly, and a repeated key in
// any object read here is malformed, so no case-folded or shadowed key can
// supply an identity. A frame that is not valid UTF-8 is malformed: Go's JSON
// decoder would replace each bad byte with U+FFFD, so two different received
// identities could become one string.
func decodeSocketEnvelope(data []byte) (socketEnvelope, error) {
	if !socketText(data) {
		return socketEnvelope{}, errSocketEnvelopeMalformed
	}
	body, ok := socketObject(data)
	if !ok {
		return socketEnvelope{}, errSocketEnvelopeMalformed
	}
	kind, present, ok := socketString(body, "type")
	if !ok || !present {
		return socketEnvelope{}, errSocketEnvelopeMalformed
	}
	var env socketEnvelope
	var err error
	switch kind {
	case "hello":
		// Hello opens the connection; it is not a message and needs no ACK.
		return socketEnvelope{Kind: socketEnvelopeHello}, nil
	case "events_api":
		env, err = decodeSocketEvent(body)
	case "interactive":
		env, err = decodeSocketInteractive(body)
	default:
		return socketEnvelope{}, errSocketEnvelopeUnsupported
	}
	if err != nil {
		return socketEnvelope{}, err
	}
	return env, nil
}

func decodeSocketEvent(body map[string]json.RawMessage) (socketEnvelope, error) {
	ackID, payload, fields, err := socketDelivery(body, "event_callback")
	if err != nil {
		return socketEnvelope{}, err
	}
	id, err := socketRequired(fields, "event_id")
	if err != nil {
		return socketEnvelope{}, err
	}
	var retry socketRetry
	if raw, present := body["retry_attempt"]; present {
		if !socketInteger(raw, &retry.Attempt) || retry.Attempt < 0 {
			return socketEnvelope{}, errSocketEnvelopeMalformed
		}
		retry.HasAttempt = true
	}
	reason, _, ok := socketString(body, "retry_reason")
	if !ok {
		return socketEnvelope{}, errSocketEnvelopeMalformed
	}
	retry.Reason = reason
	return socketEnvelope{
		Kind:    socketEnvelopeEvent,
		AckID:   ackID,
		Payload: payload,
		Event:   socketEventFacts{ID: id, Retry: retry},
	}, nil
}

func decodeSocketInteractive(body map[string]json.RawMessage) (socketEnvelope, error) {
	ackID, payload, fields, err := socketDelivery(body, "block_actions")
	if err != nil {
		return socketEnvelope{}, err
	}
	var action socketActionIdentity
	if action.Trigger, err = socketRequired(fields, "trigger_id"); err != nil {
		return socketEnvelope{}, err
	}
	raw, present := fields["actions"]
	if !present {
		return socketEnvelope{}, errSocketEnvelopeIdentity
	}
	var actions []json.RawMessage
	if !bytes.HasPrefix(raw, []byte("[")) || json.Unmarshal(raw, &actions) != nil {
		return socketEnvelope{}, errSocketEnvelopeMalformed
	}
	switch len(actions) {
	case 0:
		return socketEnvelope{}, errSocketEnvelopeIdentity
	case 1:
	default:
		return socketEnvelope{}, errSocketEnvelopeUnsupported
	}
	element, ok := socketObject(actions[0])
	if !ok {
		return socketEnvelope{}, errSocketEnvelopeMalformed
	}
	for _, field := range []struct {
		key string
		to  *string
	}{
		{"block_id", &action.Block},
		{"action_id", &action.Action},
		{"action_ts", &action.Time},
	} {
		if *field.to, err = socketRequired(element, field.key); err != nil {
			return socketEnvelope{}, err
		}
	}
	return socketEnvelope{
		Kind:    socketEnvelopeInteractive,
		AckID:   ackID,
		Payload: payload,
		Action:  action,
	}, nil
}

// socketDelivery reads what every acknowledged envelope shares: its ACK ID and
// an object payload of the one recorded payload type.
func socketDelivery(body map[string]json.RawMessage, payloadType string) (string, json.RawMessage, map[string]json.RawMessage, error) {
	ackID, err := socketRequired(body, "envelope_id")
	if err != nil {
		return "", nil, nil, err
	}
	payload, present := body["payload"]
	if !present {
		return "", nil, nil, errSocketEnvelopeIdentity
	}
	fields, ok := socketObject(payload)
	if !ok {
		return "", nil, nil, errSocketEnvelopeMalformed
	}
	kind, present, ok := socketString(fields, "type")
	if !ok || !present {
		return "", nil, nil, errSocketEnvelopeMalformed
	}
	if kind != payloadType {
		return "", nil, nil, errSocketEnvelopeUnsupported
	}
	return ackID, payload, fields, nil
}

// socketText reports whether data is valid JSON made of valid UTF-8 whose
// \u escapes never leave a UTF-16 surrogate unpaired. It runs before anything
// is decoded: json.Valid accepts malformed UTF-8 and unpaired surrogate escapes
// inside a string, and decoding such a string replaces them with U+FFFD
// instead of failing, so distinct received identities could become one.
func socketText(data []byte) bool {
	return interactionFieldsEncoding(data)
}

// socketRequired returns a non-empty string identity.
func socketRequired(fields map[string]json.RawMessage, key string) (string, error) {
	s, present, ok := socketString(fields, key)
	if !ok {
		return "", errSocketEnvelopeMalformed
	}
	if !present || s == "" {
		return "", errSocketEnvelopeIdentity
	}
	return s, nil
}

// socketString reports whether key is present and, if so, whether it holds a
// JSON string. JSON null is not a string.
func socketString(fields map[string]json.RawMessage, key string) (value string, present, ok bool) {
	raw, present := fields[key]
	if !present {
		return "", false, true
	}
	if !bytes.HasPrefix(raw, []byte(`"`)) || json.Unmarshal(raw, &value) != nil {
		return "", true, false
	}
	return value, true, true
}

func socketInteger(raw json.RawMessage, to *int) bool {
	if len(raw) == 0 || (raw[0] != '-' && (raw[0] < '0' || raw[0] > '9')) {
		return false
	}
	return json.Unmarshal(raw, to) == nil
}

// socketObject splits one valid JSON object into its members, refusing a
// repeated key. Each member is a copy, independent of raw.
func socketObject(raw []byte) (map[string]json.RawMessage, bool) {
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
		if _, seen := fields[key]; seen {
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
	if _, err := dec.Token(); err == nil {
		return nil, false
	}
	return fields, true
}
