package slack

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFormatMarkdown(t *testing.T) {
	// Pure outbound text, not simulated Slack responses or request captures.
	cases := []struct {
		name string
		text string
	}{
		{"empty", ""},
		{"short", "hello"},
		{"multibyte", strings.Repeat("界🙂é", 9001)},
		{"combining", strings.Repeat("e\u0301", 12001)},
		{"multiline", strings.Repeat("first line\nsecond line\r\n", 1500)},
		{"code fence across boundary", "```go\n" + strings.Repeat("fmt.Println(\"界🙂\")\n", 1500) + "```\n"},
		{"fence at boundary", strings.Repeat("a", 11999) + "```\ncode\n```"},
		{"ordered distinct parts", strings.Repeat("a", 12000) + strings.Repeat("界", 12000) + "last🙂"},
	}
	for _, size := range []int{3999, 4000, 4001, 11999, 12000, 12001, 23999, 24000, 24001} {
		cases = append(cases, struct {
			name string
			text string
		}{fmt.Sprintf("boundary %d", size), strings.Repeat("🙂", size)})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parts := formatMarkdown(tc.text)
			wantCount := (utf8.RuneCountInString(tc.text) + 11999) / 12000
			if len(parts) != wantCount {
				t.Fatalf("got %d parts, want %d", len(parts), wantCount)
			}
			var content strings.Builder
			for i, part := range parts {
				characters := utf8.RuneCountInString(part.Markdown)
				if !utf8.ValidString(part.Markdown) || characters == 0 || characters > 12000 {
					t.Errorf("part %d: invalid Markdown or size %d", i, characters)
				}
				if !utf8.ValidString(part.Text) || utf8.RuneCountInString(part.Text) > 4000 {
					t.Errorf("part %d: invalid or oversized notification", i)
				}
				wantText := []rune(part.Markdown)
				if len(wantText) > 4000 {
					wantText = wantText[:4000]
				}
				if part.Text != string(wantText) {
					t.Errorf("part %d: notification is not the bounded content prefix", i)
				}
				content.WriteString(part.Markdown)
			}
			if content.String() != tc.text {
				t.Error("concatenated Markdown changed or reordered the original text")
			}
		})
	}
}
