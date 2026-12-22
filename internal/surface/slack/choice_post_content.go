package slack

import (
	"encoding/json"
	"errors"

	"github.com/yousan/hataori/internal/surface"
)

// choicePostContent preserves the text builder's fields while replacing its
// Markdown-only blocks array with one that can also hold an actions block.
// The outer Blocks field takes precedence over postContent.Blocks in JSON.
type choicePostContent struct {
	postContent
	Blocks []json.RawMessage `json:"blocks"`
}

// buildChoicePostContent composes the existing outbound builders before any
// transport. Choices appear only after the final text part's Markdown block.
// Empty text without choices preserves the text builder's empty result; empty
// text with choices refuses because there is no final part or delivery key.
// Keys and block/action IDs remain caller-owned; this proves no service behavior.
func buildChoicePostContent(conv surface.Conversation, text string, keys []string, ids choiceBlockIDs, choices []surface.Choice) ([]choicePostContent, error) {
	textParts, err := buildPostContent(conv, text, keys)
	if err != nil {
		return nil, err
	}
	choice, err := buildChoiceBlock(ids, choices)
	if err != nil {
		return nil, err
	}
	if len(textParts) == 0 && len(choice) != 0 {
		return nil, errors.New("slack: choices require a nonempty text part")
	}
	var content []choicePostContent
	for i, part := range textParts {
		out := choicePostContent{postContent: part}
		for _, block := range part.Blocks {
			raw, err := json.Marshal(block)
			if err != nil {
				return nil, err
			}
			out.Blocks = append(out.Blocks, raw)
		}
		if i == len(textParts)-1 && len(choice) != 0 {
			out.Blocks = append(out.Blocks, json.RawMessage(choice))
		}
		content = append(content, out)
	}
	return content, nil
}
