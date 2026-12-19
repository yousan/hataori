package slack

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/surface"
)

func TestBuildPostContent(t *testing.T) {
	// Domain inputs and our outbound JSON, not invented service captures.
	cases := []struct {
		name string
		text string
	}{
		{"empty", ""},
		{"short", "hello <world> & \"quotes\"\\\n"},
		{"Japanese and emoji", strings.Repeat("日本語🙂", 7001)},
		{"multiline", strings.Repeat("first\nsecond\r\n```go\n界🙂\n```\n", 1500)},
		{"ordered distinct parts", strings.Repeat("a", 12000) + strings.Repeat("界", 12000) + "last🙂"},
	}
	for _, size := range []int{3999, 4000, 4001, 11999, 12000, 12001, 23999, 24000, 24001} {
		cases = append(cases, struct {
			name string
			text string
		}{fmt.Sprintf("boundary %d", size), strings.Repeat("🙂", size)})
	}
	for _, tc := range cases {
		for _, thread := range []string{"", "opaque.root"} {
			t.Run(tc.name+"/thread="+thread, func(t *testing.T) {
				conv := surface.Conversation{Channel: "opaque.channel", Thread: thread}
				wantCount := (utf8.RuneCountInString(tc.text) + 11999) / 12000
				keys := make([]string, wantCount)
				for i := range keys {
					keys[i] = fmt.Sprintf("opaque-鍵-%d-\"\\", i)
				}
				content, err := buildPostContent(conv, tc.text, keys)
				if err != nil {
					t.Fatal(err)
				}
				if len(content) != wantCount {
					t.Fatalf("got %d parts, want %d", len(content), wantCount)
				}
				var joined strings.Builder
				for i, part := range content {
					if part.Channel != conv.Channel || part.ThreadTS != conv.Thread {
						t.Fatalf("part %d: wrong conversation", i)
					}
					if len(part.Blocks) != 1 || part.Blocks[0].Type != "markdown" {
						t.Fatalf("part %d: expected one markdown block", i)
					}
					markdown := part.Blocks[0].Text
					if !utf8.ValidString(markdown) || utf8.RuneCountInString(markdown) == 0 || utf8.RuneCountInString(markdown) > 12000 {
						t.Fatalf("part %d: invalid or unbounded Markdown", i)
					}
					notification := []rune(markdown)
					if len(notification) > 4000 {
						notification = notification[:4000]
					}
					if part.Text != string(notification) {
						t.Fatalf("part %d: notification is not the bounded prefix", i)
					}
					wantMetadata, err := encodeDeliveryMetadata(keys[i])
					if err != nil {
						t.Fatal(err)
					}
					if string(part.Metadata) != string(wantMetadata) {
						t.Fatalf("part %d: metadata is not the exact supplied key envelope", i)
					}
					encoded, err := json.Marshal(part)
					if err != nil {
						t.Fatal(err)
					}
					var decoded map[string]any
					if err := json.Unmarshal(encoded, &decoded); err != nil {
						t.Fatal(err)
					}
					want := map[string]any{
						"channel": conv.Channel,
						"text":    string(notification),
						"blocks":  []any{map[string]any{"type": "markdown", "text": markdown}},
						"metadata": map[string]any{
							"event_type":    "hataori_outbox",
							"event_payload": map[string]any{"key": keys[i]},
						},
					}
					if thread != "" {
						want["thread_ts"] = thread
					}
					if !reflect.DeepEqual(decoded, want) {
						t.Fatalf("part %d: outbound JSON differs from exact content, target and key envelope", i)
					}
					joined.WriteString(markdown)
				}
				if joined.String() != tc.text {
					t.Fatal("Markdown lost, duplicated or reordered input bytes")
				}
			})
		}
	}
}

func TestBuildPostContentRefusesWholeBuild(t *testing.T) {
	multipart := strings.Repeat("界", 12000) + "🙂"
	cases := []struct {
		name string
		conv surface.Conversation
		text string
		keys []string
	}{
		{"no channel", surface.Conversation{}, "text", []string{"key"}},
		{"thread without channel", surface.Conversation{Thread: "root"}, "text", []string{"key"}},
		{"empty without channel", surface.Conversation{}, "", nil},
		{"invalid channel UTF-8", surface.Conversation{Channel: "\xff"}, "text", []string{"key"}},
		{"invalid thread UTF-8", surface.Conversation{Channel: "channel", Thread: "\xff"}, "text", []string{"key"}},
		{"invalid text UTF-8", surface.Conversation{Channel: "channel"}, "\xff", []string{"key"}},
		{"missing key", surface.Conversation{Channel: "channel"}, "text", nil},
		{"missing later key", surface.Conversation{Channel: "channel"}, multipart, []string{"first"}},
		{"extra key", surface.Conversation{Channel: "channel"}, "text", []string{"first", "extra"}},
		{"key for empty text", surface.Conversation{Channel: "channel"}, "", []string{"extra"}},
		{"empty first key", surface.Conversation{Channel: "channel"}, multipart, []string{"", "second"}},
		{"empty later key", surface.Conversation{Channel: "channel"}, multipart, []string{"first", ""}},
		{"invalid UTF-8 first key", surface.Conversation{Channel: "channel"}, multipart, []string{"\xff", "second"}},
		{"invalid UTF-8 later key", surface.Conversation{Channel: "channel"}, multipart, []string{"first", "\xff"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			content, err := buildPostContent(tc.conv, tc.text, tc.keys)
			if err == nil || content != nil {
				t.Fatalf("expected refusal without sendable output, got %d parts, error %v", len(content), err)
			}
			if err != nil && (strings.Contains(err.Error(), tc.text) && tc.text != "" || strings.Contains(err.Error(), "first")) {
				t.Fatal("error disclosed content or a supplied key")
			}
		})
	}
}
