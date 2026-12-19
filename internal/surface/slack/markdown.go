package slack

const (
	markdownCharacterLimit     = 12000
	notificationCharacterLimit = 4000
)

// markdownPart holds one message's Markdown content and its notification prefix.
// These are text values only, not Slack request payloads.
type markdownPart struct {
	Markdown string
	Text     string
}

// formatMarkdown partitions text in Unicode code points, preserving every byte
// in order. Empty text produces no parts. Each notification is independently
// bounded; shortening it never removes content from Markdown.
//
// Splits are literal: newlines and code fences are neither rewritten nor
// balanced across parts, since adding delimiters would change the source text.
func formatMarkdown(text string) []markdownPart {
	var parts []markdownPart
	start, characters := 0, 0
	for offset := range text {
		if characters == markdownCharacterLimit {
			parts = append(parts, newMarkdownPart(text[start:offset]))
			start, characters = offset, 0
		}
		characters++
	}
	if start < len(text) {
		parts = append(parts, newMarkdownPart(text[start:]))
	}
	return parts
}

func newMarkdownPart(text string) markdownPart {
	notification := text
	characters := 0
	for offset := range text {
		if characters == notificationCharacterLimit {
			notification = text[:offset]
			break
		}
		characters++
	}
	return markdownPart{Markdown: text, Text: notification}
}
