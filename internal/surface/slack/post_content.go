package slack

import (
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/surface"
)

// postContent is one outbound text part, not a service response or a delivery
// ticket. Integration owns sending it and reconciling its caller-supplied key.
type postContent struct {
	Channel  string              `json:"channel"`
	ThreadTS string              `json:"thread_ts,omitempty"`
	Text     string              `json:"text"`
	Blocks   []postMarkdownBlock `json:"blocks"`
	Metadata json.RawMessage     `json:"metadata"`
}

type postMarkdownBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// buildPostContent assembles only the text subset of Post. Keys are opaque
// identities supplied by the caller in formatted-part order, never derived from
// content. Invalid targets or keys refuse the entire build, including empty text.
// This does not accept a general surface.Message: choices, files and delivery
// options belong to the parent integration.
func buildPostContent(conv surface.Conversation, text string, keys []string) ([]postContent, error) {
	if conv.Channel == "" {
		return nil, errors.New("slack: post content requires a channel")
	}
	// JSON replaces malformed UTF-8; refuse it rather than changing content or
	// an opaque conversation identity during serialization.
	if !utf8.ValidString(conv.Channel) || !utf8.ValidString(conv.Thread) || !utf8.ValidString(text) {
		return nil, errors.New("slack: post content requires valid UTF-8")
	}
	parts := formatMarkdown(text)
	if len(keys) != len(parts) {
		return nil, errors.New("slack: post content requires one delivery key per part")
	}
	var content []postContent
	for i, part := range parts {
		metadata, err := encodeDeliveryMetadata(keys[i])
		if err != nil {
			return nil, fmt.Errorf("slack: post content part %d: %w", i, err)
		}
		content = append(content, postContent{
			Channel:  conv.Channel,
			ThreadTS: conv.Thread,
			Text:     part.Text,
			Blocks:   []postMarkdownBlock{{Type: "markdown", Text: part.Markdown}},
			Metadata: metadata,
		})
	}
	return content, nil
}
