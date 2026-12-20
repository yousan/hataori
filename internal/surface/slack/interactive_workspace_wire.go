package slack

import (
	"encoding/json"
	"errors"
	"strings"
)

// interactiveWorkspaceFacts binds a captured action's delivery identities to
// its enclosing workspace. Payload is an owned opaque copy. TeamID is an
// observation checked against the caller's expectation, not user permission
// or a choice target.
type interactiveWorkspaceFacts struct {
	AckID   string
	Action  socketActionIdentity
	TeamID  string
	Payload json.RawMessage
}

// Diagnostics never include received identifiers, credentials or payloads.
var (
	errInteractiveWorkspaceRejected  = errors.New("slack: interactive workspace rejected")
	errInteractiveWorkspaceMalformed = errors.New("slack: malformed interactive workspace")
	errInteractiveWorkspaceKind      = errors.New("slack: interactive frame required")
)

// decodeInteractiveWorkspaceWire reads only the enclosing payload.team.id of
// a block_actions frame. expectedTeamID must be established independently of
// the frame. User, channel, app and message fields remain opaque and cannot
// supply the workspace. This sends no ACK and performs no admission, callback
// or dispatch. Every failure returns zero facts.
func decodeInteractiveWorkspaceWire(expectedTeamID string, data []byte) (interactiveWorkspaceFacts, error) {
	if expectedTeamID == "" {
		return interactiveWorkspaceFacts{}, errInteractiveWorkspaceRejected
	}
	env, err := decodeSocketEnvelope(data)
	if err != nil {
		return interactiveWorkspaceFacts{}, err
	}
	if env.Kind != socketEnvelopeInteractive {
		return interactiveWorkspaceFacts{}, errInteractiveWorkspaceKind
	}
	frame, ok := socketObject(data)
	if !ok || !interactiveWorkspaceExactKeys(frame, "type", "envelope_id", "payload") {
		return interactiveWorkspaceFacts{}, errInteractiveWorkspaceMalformed
	}
	fields, ok := socketObject(env.Payload)
	if !ok || !interactiveWorkspaceExactKeys(fields, "type", "trigger_id", "actions", "team") {
		return interactiveWorkspaceFacts{}, errInteractiveWorkspaceMalformed
	}
	team, ok := socketObject(fields["team"])
	if !ok || !interactiveWorkspaceExactKeys(team, "id") {
		return interactiveWorkspaceFacts{}, errInteractiveWorkspaceMalformed
	}
	teamID, err := socketRequired(team, "id")
	if err != nil {
		return interactiveWorkspaceFacts{}, err
	}
	if teamID != expectedTeamID {
		return interactiveWorkspaceFacts{}, errInteractiveWorkspaceRejected
	}
	return interactiveWorkspaceFacts{
		AckID: env.AckID, Action: env.Action, TeamID: teamID, Payload: env.Payload,
	}, nil
}

// Reject case aliases even beside a canonical key; leave other fields opaque.
func interactiveWorkspaceExactKeys(fields map[string]json.RawMessage, names ...string) bool {
	for key := range fields {
		for _, name := range names {
			if key != name && strings.EqualFold(key, name) {
				return false
			}
		}
	}
	return true
}
