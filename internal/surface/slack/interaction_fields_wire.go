package slack

import (
	"encoding/json"
	"errors"
	"strings"
)

// interactionFieldsFacts are observations from one block_actions button frame.
// AppID is api_app_id; UserID is the clicking user, never the message author.
// ThreadTS is the exact observed thread_ts (including a parent's self-reference),
// or empty when neither target object has one. No payload, token, response URL
// or message text is retained. These facts grant no identity verdict, access,
// Choice dispatch, receipt/deduplication or ACK timing guarantee.
type interactionFieldsFacts struct {
	AckID     string
	Action    socketActionIdentity
	TeamID    string
	AppID     string
	UserID    string
	ChannelID string
	MessageTS string
	ThreadTS  string
	Value     string
}

var (
	errInteractionFieldsMalformed   = errors.New("slack: malformed interaction fields")
	errInteractionFieldsIdentity    = errors.New("slack: missing or conflicting interaction identity")
	errInteractionFieldsUnsupported = errors.New("slack: unsupported interaction shape")
)

// decodeInteractionFieldsWire reads a complete Socket Mode frame so the ACK,
// action identity, target and value necessarily come from the same payload.
// Only the captured message-container, single-button shape is supported. The
// container and channel object must both identify the channel; the container
// and message object must both identify the message. Optional message.channel
// and either thread_ts must agree wherever jointly present. Team and app are
// payload observations, not inferred from the message author or user.team_id.
// Any failure returns zero facts and a fixed diagnostic.
func decodeInteractionFieldsWire(data []byte) (interactionFieldsFacts, error) {
	body, ok := interactionFieldsObject(data, "type", "envelope_id", "payload")
	if !ok {
		return interactionFieldsFacts{}, errInteractionFieldsMalformed
	}
	env, err := decodeSocketEnvelope(data)
	if err != nil {
		return interactionFieldsFacts{}, err
	}
	if env.Kind != socketEnvelopeInteractive {
		return interactionFieldsFacts{}, errInteractionFieldsUnsupported
	}
	payload, ok := interactionFieldsObject(body["payload"], "type", "trigger_id", "actions",
		"team", "api_app_id", "user", "container", "channel", "message")
	if !ok {
		return interactionFieldsFacts{}, errInteractionFieldsMalformed
	}
	team, teamOK := interactionFieldsObject(payload["team"], "id")
	user, userOK := interactionFieldsObject(payload["user"], "id")
	container, containerOK := interactionFieldsObject(payload["container"], "type", "channel_id", "message_ts", "thread_ts")
	channel, channelOK := interactionFieldsObject(payload["channel"], "id")
	message, messageOK := interactionFieldsObject(payload["message"], "type", "channel", "ts", "thread_ts")
	if !teamOK || !userOK || !containerOK || !channelOK || !messageOK {
		return interactionFieldsFacts{}, errInteractionFieldsMalformed
	}
	// The envelope decoder already requires exactly one action. Re-read that
	// same action to validate its type/value; message.blocks is never inspected.
	var actions []json.RawMessage
	if json.Unmarshal(payload["actions"], &actions) != nil || len(actions) != 1 {
		return interactionFieldsFacts{}, errInteractionFieldsUnsupported
	}
	action, ok := interactionFieldsObject(actions[0], "type", "block_id", "action_id", "action_ts", "value")
	if !ok {
		return interactionFieldsFacts{}, errInteractionFieldsMalformed
	}
	for _, shape := range []struct {
		fields map[string]json.RawMessage
		kind   string
	}{{container, "message"}, {message, "message"}, {action, "button"}} {
		kind, err := socketRequired(shape.fields, "type")
		if err != nil {
			return interactionFieldsFacts{}, errInteractionFieldsIdentity
		}
		if kind != shape.kind {
			return interactionFieldsFacts{}, errInteractionFieldsUnsupported
		}
	}
	facts := interactionFieldsFacts{AckID: env.AckID, Action: env.Action}
	for _, field := range []struct {
		fields map[string]json.RawMessage
		key    string
		to     *string
	}{
		{team, "id", &facts.TeamID},
		{payload, "api_app_id", &facts.AppID},
		{user, "id", &facts.UserID},
		{channel, "id", &facts.ChannelID},
		{message, "ts", &facts.MessageTS},
		{action, "value", &facts.Value},
	} {
		if *field.to, err = socketRequired(field.fields, field.key); err != nil {
			return interactionFieldsFacts{}, errInteractionFieldsIdentity
		}
	}
	containerChannel, err := socketRequired(container, "channel_id")
	if err != nil || containerChannel != facts.ChannelID {
		return interactionFieldsFacts{}, errInteractionFieldsIdentity
	}
	containerTS, err := socketRequired(container, "message_ts")
	if err != nil || containerTS != facts.MessageTS {
		return interactionFieldsFacts{}, errInteractionFieldsIdentity
	}
	if v, present, ok := socketString(message, "channel"); !ok || (present && v != facts.ChannelID) {
		return interactionFieldsFacts{}, errInteractionFieldsIdentity
	}
	for _, target := range []map[string]json.RawMessage{container, message} {
		root, present, ok := socketString(target, "thread_ts")
		if !ok || (present && (!interactionFieldsStamp(root) || (facts.ThreadTS != "" && facts.ThreadTS != root))) {
			return interactionFieldsFacts{}, errInteractionFieldsIdentity
		}
		if present {
			facts.ThreadTS = root
		}
	}
	if !interactionFieldsStamp(facts.MessageTS) || !interactionFieldsStamp(facts.Action.Time) {
		return interactionFieldsFacts{}, errInteractionFieldsMalformed
	}
	return facts, nil
}

// Objects are exact-keyed and reject duplicates, including escaped duplicates.
// Reject case aliases even alongside a canonical key instead of ignoring them.
// Unread objects (notably message.blocks) cannot contribute any target facts.
func interactionFieldsObject(data []byte, keys ...string) (map[string]json.RawMessage, bool) {
	fields, ok := decodeAuthTestObject(data)
	if !ok {
		return nil, false
	}
	for key := range fields {
		for _, canonical := range keys {
			if key != canonical && strings.EqualFold(key, canonical) {
				return nil, false
			}
		}
	}
	return fields, true
}

func interactionFieldsStamp(value string) bool {
	_, err := messageAddressStamp(messageAddressWireString{set: true, value: value})
	return err == nil
}
