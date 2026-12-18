package slack

import (
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/surface"
)

// choiceBlockIDs belongs to the caller: each message edit must supply a fresh
// BlockID. Buttons require one distinct ActionID per choice; a menu requires
// exactly one. These identifiers carry no authorization or request semantics.
type choiceBlockIDs struct {
	BlockID   string
	ActionIDs []string
}

type choiceBlock struct {
	Type     string          `json:"type"`
	BlockID  string          `json:"block_id"`
	Elements []choiceElement `json:"elements"`
}

type choiceElement struct {
	Type     string         `json:"type"`
	ActionID string         `json:"action_id"`
	Text     *choiceText    `json:"text,omitempty"`
	Value    string         `json:"value,omitempty"`
	Options  []choiceOption `json:"options,omitempty"`
}

type choiceText struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type choiceOption struct {
	Text  choiceText `json:"text"`
	Value string     `json:"value"`
}

// buildChoiceBlock constructs only outgoing JSON, with no SDK, posting,
// decoding or sink. An empty choice list returns nil (no block). The caller
// supplies fresh message-iteration identity; this pure builder cannot prove
// freshness or authorize a press.
//
// Slack limits: actions blocks have 25 elements, static selects 100 options,
// labels 75 characters, button values 2000, option values 150, IDs 255.
// https://docs.slack.dev/reference/block-kit/blocks/actions-block/
// https://docs.slack.dev/reference/block-kit/block-elements/button-element/
// https://docs.slack.dev/reference/block-kit/block-elements/select-menu-element/
// https://docs.slack.dev/reference/block-kit/composition-objects/option-object/
func buildChoiceBlock(ids choiceBlockIDs, choices []surface.Choice) ([]byte, error) {
	if len(choices) == 0 {
		return nil, nil
	}
	if len(choices) > 100 {
		return nil, errors.New("slack: too many choices")
	}
	menu := len(choices) > 25
	actions := len(choices)
	valueLimit := 2000
	if menu {
		actions = 1
		valueLimit = 150
	}
	if !validChoiceString(ids.BlockID, 255) || len(ids.ActionIDs) != actions {
		return nil, errors.New("slack: invalid choice block identity")
	}
	seenIDs := make(map[string]bool, actions)
	for _, id := range ids.ActionIDs {
		if !validChoiceString(id, 255) || seenIDs[id] {
			return nil, errors.New("slack: invalid or duplicate choice action identity")
		}
		seenIDs[id] = true
	}
	block := choiceBlock{Type: "actions", BlockID: ids.BlockID}
	var options []choiceOption
	seenValues := make(map[string]bool, len(choices))
	for i, choice := range choices {
		if !validChoiceString(choice.Label, 75) || !validChoiceString(choice.Token, valueLimit) {
			return nil, errors.New("slack: invalid choice label or token size")
		}
		text := choiceText{Type: "plain_text", Text: choice.Label}
		if menu {
			if seenValues[choice.Token] {
				return nil, errors.New("slack: duplicate choice option value")
			}
			seenValues[choice.Token] = true
			options = append(options, choiceOption{Text: text, Value: choice.Token})
		} else {
			block.Elements = append(block.Elements, choiceElement{Type: "button", ActionID: ids.ActionIDs[i], Text: &text, Value: choice.Token})
		}
	}
	if menu {
		block.Elements = []choiceElement{{Type: "static_select", ActionID: ids.ActionIDs[0], Options: options}}
	}
	return json.Marshal(block)
}

// Validate UTF-8 before encoding/json can replace invalid bytes. Limits count
// Unicode code points; no label, identity or opaque token is ever truncated.
func validChoiceString(s string, limit int) bool {
	return s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= limit
}
