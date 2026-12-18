package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

// eventCallbackFacts binds the opaque event object to the identities of the
// frame that carried it. Event is an owned copy, not a decoded message. TeamID
// is the observed enclosing workspace, checked against the caller's expectation;
// it is not an author identity or an authorization decision.
type eventCallbackFacts struct {
	AckID   string
	EventID string
	TeamID  string
	Event   json.RawMessage
}

// Diagnostics never include received values, payload text or decoder errors.
var (
	errEventCallbackWorkspace = errors.New("slack: event callback workspace rejected")
	errEventCallbackMalformed = errors.New("slack: malformed event callback")
	errEventCallbackKind      = errors.New("slack: event callback frame required")
)

// decodeEventCallbackWire reads one events_api frame through the existing outer
// decoder. expectedTeamID must be established by the caller independently of
// this frame. The enclosing team_id is required; context_team_id, when present,
// must agree. Nested event/message teams and event times never supply either
// enclosing identity. This does no ACK, dispatch, author or content decoding.
// Every failure returns zero facts.
func decodeEventCallbackWire(expectedTeamID string, data []byte) (eventCallbackFacts, error) {
	if expectedTeamID == "" {
		return eventCallbackFacts{}, errEventCallbackWorkspace
	}
	env, err := decodeSocketEnvelope(data)
	if err != nil {
		return eventCallbackFacts{}, err
	}
	if env.Kind != socketEnvelopeEvent {
		return eventCallbackFacts{}, errEventCallbackKind
	}
	// The outer decoder requires exact keys and refuses duplicates. Also refuse
	// aliases beside the canonical keys, rather than silently ignoring them.
	frame, ok := socketObject(data)
	if !ok || !eventCallbackExactKeys(frame, "type", "envelope_id", "payload") {
		return eventCallbackFacts{}, errEventCallbackMalformed
	}
	fields, ok := socketObject(env.Payload)
	if !ok || !eventCallbackExactKeys(fields, "type", "event_id", "team_id", "context_team_id", "event") {
		return eventCallbackFacts{}, errEventCallbackMalformed
	}
	team, err := socketRequired(fields, "team_id")
	if err != nil {
		return eventCallbackFacts{}, err
	}
	if team != expectedTeamID {
		return eventCallbackFacts{}, errEventCallbackWorkspace
	}
	if _, present := fields["context_team_id"]; present {
		contextTeam, err := socketRequired(fields, "context_team_id")
		if err != nil {
			return eventCallbackFacts{}, err
		}
		if contextTeam != team {
			return eventCallbackFacts{}, errEventCallbackWorkspace
		}
	}
	event := fields["event"]
	// The outer decoder already validated the complete JSON. Check only that
	// this value is an object; leave all of its message/author fields opaque.
	if !bytes.HasPrefix(bytes.TrimSpace(event), []byte("{")) {
		return eventCallbackFacts{}, errEventCallbackMalformed
	}
	return eventCallbackFacts{
		AckID: env.AckID, EventID: env.Event.ID, TeamID: team, Event: event,
	}, nil
}

// eventCallbackExactKeys refuses case aliases of the enclosing fields we read,
// even if a canonical spelling is also present. Other fields remain opaque.
func eventCallbackExactKeys(fields map[string]json.RawMessage, names ...string) bool {
	for key := range fields {
		for _, name := range names {
			if key != name && strings.EqualFold(key, name) {
				return false
			}
		}
	}
	return true
}
