package slack

import (
	"errors"

	"github.com/yousan/hataori/internal/surface"
)

// Diagnostics never include received identifiers, credentials or payloads.
var (
	errChoicePressDisagree = errors.New("slack: interactive decoders disagree")
	errChoicePressIdentity = errors.New("slack: incomplete choice press")
)

// decodeChoicePressWire builds one choicePress from one received block_actions
// frame. expectedTeamID must be established independently of the frame, as
// for decodeInteractiveWorkspaceWire. Both interactive decoders read the same
// bytes; their shared identities must agree or the press is refused.
//
// The author is the clicking user, a person; the target is the message that
// carries the button; the token is the clicked button's value, unchanged. A
// thread equal to the message itself, or no thread, is a channel message.
// This sends no ACK, suppresses no redelivery and calls no sink. Every failure
// returns a zero press and a fixed diagnostic.
func decodeChoicePressWire(expectedTeamID string, data []byte) (choicePress, error) {
	workspace, err := decodeInteractiveWorkspaceWire(expectedTeamID, data)
	if err != nil {
		return choicePress{}, err
	}
	fields, err := decodeInteractionFieldsWire(data)
	if err != nil {
		return choicePress{}, err
	}
	return combineChoicePress(workspace, fields)
}

func combineChoicePress(workspace interactiveWorkspaceFacts, fields interactionFieldsFacts) (choicePress, error) {
	if workspace.AckID != fields.AckID || workspace.Action != fields.Action || workspace.TeamID != fields.TeamID {
		return choicePress{}, errChoicePressDisagree
	}
	if workspace.TeamID == "" || fields.UserID == "" || fields.ChannelID == "" || fields.MessageTS == "" || fields.Value == "" {
		return choicePress{}, errChoicePressIdentity
	}
	conv := surface.Conversation{Channel: fields.ChannelID}
	if fields.ThreadTS != "" && fields.ThreadTS != fields.MessageTS {
		conv.Thread = fields.ThreadTS
	}
	return choicePress{
		Author: surface.Author{Kind: surface.Person, ID: fields.UserID},
		Ref:    surface.MessageRef{Conv: conv, ID: fields.MessageTS},
		Token:  fields.Value,
	}, nil
}
