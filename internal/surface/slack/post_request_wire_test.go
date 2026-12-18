package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// postRequestObject decodes one JSON object with numbers kept as json.Number,
// refusing trailing data, so request bodies compare as decoded objects.
func postRequestObject(t *testing.T, label string, body []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var object map[string]any
	if err := dec.Decode(&object); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	if dec.More() {
		t.Fatalf("%s: trailing data after the request object", label)
	}
	return object
}

// loadPostRequestCapture returns the recorded chat.postMessage request body of
// one capture file, decoded and otherwise unchanged.
func loadPostRequestCapture(t *testing.T, name string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "captures", name))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Request struct {
			Method string          `json:"method"`
			Body   json.RawMessage `json:"body"`
		} `json:"request"`
	}
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if record.Request.Method != "chat.postMessage" || len(record.Request.Body) == 0 {
		t.Fatalf("%s is not a recorded chat.postMessage request", name)
	}
	return postRequestObject(t, name, record.Request.Body)
}

func mustEncodePostRequest(t *testing.T, label string, content postContent) map[string]any {
	t.Helper()
	body, err := encodePostRequest(content)
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	return postRequestObject(t, label, body)
}

func postRequestMetadata(t *testing.T, key string) json.RawMessage {
	t.Helper()
	metadata, err := encodeDeliveryMetadata(key)
	if err != nil {
		t.Fatal(err)
	}
	return metadata
}

// No captured request carries both a markdown block and metadata, so each case
// pairs a markdown capture with a metadata capture recorded for the same target.
var postRequestCapturePairs = []struct{ markdown, metadata string }{
	{"bot-2026-11-28/00009-post-markdown.json", "bot-2026-11-28/00012-post-metadata.json"},
	{"formats-2026-11-28/00012-format-channel-markdown.json", "formats-2026-11-28/00015-format-channel-metadata.json"},
	{"formats-2026-11-28/00024-format-thread-markdown.json", "formats-2026-11-28/00027-format-thread-metadata.json"},
}

// The captures' channel, thread_ts, text, blocks and preview fields are copied
// as explicit inputs and expected values. Their metadata is labelled
// fixture-derived: the recorder used its own test event type, so the expected
// envelope substitutes our event type and keeps the captured key as an
// explicit input. This does not claim the production envelope was captured.
func TestPostRequestMatchesCapturedShapes(t *testing.T) {
	for _, pair := range postRequestCapturePairs {
		markdown := loadPostRequestCapture(t, pair.markdown)
		metadata := loadPostRequestCapture(t, pair.metadata)
		for _, field := range []string{"channel", "thread_ts", "unfurl_links", "unfurl_media"} {
			if !reflect.DeepEqual(markdown[field], metadata[field]) {
				t.Fatalf("%s and %s disagree on %s", pair.markdown, pair.metadata, field)
			}
		}
		if _, ok := markdown["metadata"]; ok {
			t.Fatalf("%s unexpectedly carries metadata", pair.markdown)
		}
		if _, ok := metadata["blocks"]; ok {
			t.Fatalf("%s unexpectedly carries blocks", pair.metadata)
		}
		capturedEnvelope := metadata["metadata"].(map[string]any)
		key := capturedEnvelope["event_payload"].(map[string]any)["key"].(string)

		blocks := markdown["blocks"].([]any)
		block := blocks[0].(map[string]any)
		thread, _ := markdown["thread_ts"].(string)
		content := postContent{
			Channel:  markdown["channel"].(string),
			ThreadTS: thread,
			Text:     markdown["text"].(string),
			Blocks:   []postMarkdownBlock{{Type: block["type"].(string), Text: block["text"].(string)}},
			Metadata: postRequestMetadata(t, key),
		}
		got := mustEncodePostRequest(t, pair.markdown, content)

		want := make(map[string]any, len(markdown)+1)
		for field, value := range markdown {
			want[field] = value
		}
		want["metadata"] = map[string]any{
			"event_type":    deliveryEventType, // fixture-derived: captured "hataori_test"
			"event_payload": capturedEnvelope["event_payload"],
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s:\n got %#v\nwant %#v", pair.markdown, got, want)
		}
	}
}

// Regression for target preservation: the channel and the reply root are
// copied as exact strings, and a channel post carries no thread_ts at all.
func TestPostRequestPreservesTarget(t *testing.T) {
	captured := loadPostRequestCapture(t, "bot-2026-11-28/00015-post-thread-0.json")
	channel, root := captured["channel"].(string), captured["thread_ts"].(string)
	for _, c := range []struct{ label, channel, thread string }{
		{"captured channel post", channel, ""},
		{"captured reply", channel, root},
		{"trailing zeros stay", channel, "1000000002.464500"},
		{"opaque identity", "opaque.channel", "opaque.root"},
	} {
		got := mustEncodePostRequest(t, c.label, postContent{
			Channel:  c.channel,
			ThreadTS: c.thread,
			Text:     "x",
			Blocks:   []postMarkdownBlock{{Type: "markdown", Text: "x"}},
			Metadata: postRequestMetadata(t, "k"),
		})
		if got["channel"] != c.channel {
			t.Fatalf("%s: channel %#v, want %q", c.label, got["channel"], c.channel)
		}
		thread, present := got["thread_ts"]
		if c.thread == "" && present {
			t.Fatalf("%s: channel post carries thread_ts %#v", c.label, thread)
		}
		if c.thread != "" && thread != c.thread {
			t.Fatalf("%s: thread_ts %#v, want exact string %q", c.label, thread, c.thread)
		}
	}
}

// Regression for preview suppression: every request carries literal false for
// both unfurl fields, as every recorded post did, and nothing else beyond the
// fixed fields: no token and no caller-chosen field.
func TestPostRequestSuppressesPreviewsAndHasFixedFields(t *testing.T) {
	for _, pair := range postRequestCapturePairs {
		for _, name := range []string{pair.markdown, pair.metadata} {
			captured := loadPostRequestCapture(t, name)
			if captured["unfurl_links"] != false || captured["unfurl_media"] != false {
				t.Fatalf("%s does not record suppressed previews", name)
			}
		}
	}
	for _, thread := range []string{"", "1000000002.464549"} {
		got := mustEncodePostRequest(t, "thread="+thread, postContent{
			Channel:  "C0000000004",
			ThreadTS: thread,
			Text:     "see https://example.invalid/",
			Blocks:   []postMarkdownBlock{{Type: "markdown", Text: "see https://example.invalid/"}},
			Metadata: postRequestMetadata(t, "k"),
		})
		if got["unfurl_links"] != false || got["unfurl_media"] != false {
			t.Fatalf("thread=%q: previews not suppressed: %#v", thread, got)
		}
		fields := []string{"blocks", "channel", "metadata", "text", "unfurl_links", "unfurl_media"}
		if thread != "" {
			fields = append(fields, "thread_ts")
		}
		var keys []string
		for key := range got {
			keys = append(keys, key)
		}
		if len(keys) != len(fields) {
			t.Fatalf("thread=%q: fields %v, want exactly %v", thread, keys, fields)
		}
		for _, field := range fields {
			if _, ok := got[field]; !ok {
				t.Fatalf("thread=%q: missing %s in %v", thread, field, keys)
			}
		}
	}
}

// Every part buildPostContent produces encodes to exactly one request with its
// own target, content and key; the encoder neither splits nor merges parts.
func TestPostRequestEncodesEachBuiltPart(t *testing.T) {
	conv := surface.Conversation{Channel: "C0000000004", Thread: "1000000002.464549"}
	text := strings.Repeat("a<b>&", 2400) + strings.Repeat("界🙂", 3000) + "last"
	keys := []string{"part-0", "part-1"}
	parts, err := buildPostContent(conv, text, keys)
	if err != nil || len(parts) != len(keys) {
		t.Fatalf("built %d parts, %v", len(parts), err)
	}
	var joined strings.Builder
	for i, part := range parts {
		label := fmt.Sprintf("part %d", i)
		got := mustEncodePostRequest(t, label, part)
		block := got["blocks"].([]any)
		if len(block) != 1 {
			t.Fatalf("%s: %d blocks", label, len(block))
		}
		markdown := block[0].(map[string]any)
		if markdown["type"] != "markdown" || markdown["text"] != part.Blocks[0].Text || got["text"] != part.Text {
			t.Fatalf("%s: content not retained", label)
		}
		if got["channel"] != conv.Channel || got["thread_ts"] != conv.Thread {
			t.Fatalf("%s: target not retained", label)
		}
		want := map[string]any{"event_type": deliveryEventType, "event_payload": map[string]any{"key": keys[i]}}
		if !reflect.DeepEqual(got["metadata"], want) {
			t.Fatalf("%s: metadata %#v", label, got["metadata"])
		}
		joined.WriteString(markdown["text"].(string))
	}
	if joined.String() != text {
		t.Fatal("encoded parts do not reproduce the text in order")
	}
}

func TestPostRequestRefusesInvalidInput(t *testing.T) {
	valid := func() postContent {
		return postContent{
			Channel:  "C0000000004",
			ThreadTS: "1000000002.464549",
			Text:     "notification",
			Blocks:   []postMarkdownBlock{{Type: "markdown", Text: "**markdown**"}},
			Metadata: postRequestMetadata(t, "key-0"),
		}
	}
	if _, err := encodePostRequest(valid()); err != nil {
		t.Fatalf("valid baseline refused: %v", err)
	}
	cases := []struct {
		label  string
		want   error
		change func(*postContent)
	}{
		{"empty channel", errPostRequestTarget, func(c *postContent) { c.Channel = "" }},
		{"invalid UTF-8 channel", errPostRequestTarget, func(c *postContent) { c.Channel = "C\xff" }},
		{"invalid UTF-8 thread", errPostRequestTarget, func(c *postContent) { c.ThreadTS = "1\xff" }},
		{"empty text", errPostRequestContent, func(c *postContent) { c.Text = "" }},
		{"invalid UTF-8 text", errPostRequestContent, func(c *postContent) { c.Text = "n\xff" }},
		{"text over notification limit", errPostRequestContent, func(c *postContent) { c.Text = strings.Repeat("🙂", notificationCharacterLimit+1) }},
		{"no blocks", errPostRequestContent, func(c *postContent) { c.Blocks = nil }},
		{"two blocks", errPostRequestContent, func(c *postContent) { c.Blocks = append(c.Blocks, c.Blocks[0]) }},
		{"non-markdown block", errPostRequestContent, func(c *postContent) { c.Blocks[0].Type = "section" }},
		{"empty markdown", errPostRequestContent, func(c *postContent) { c.Blocks[0].Text = "" }},
		{"invalid UTF-8 markdown", errPostRequestContent, func(c *postContent) { c.Blocks[0].Text = "m\xff" }},
		{"markdown over formatter limit", errPostRequestContent, func(c *postContent) { c.Blocks[0].Text = strings.Repeat("界", markdownCharacterLimit+1) }},
	}
	// Regression for metadata validation: only the exact envelope of a valid
	// key is accepted; nothing caller-supplied rides along in metadata.
	for _, raw := range []struct{ label, raw string }{
		{"missing metadata", ""},
		{"null metadata", `null`},
		{"foreign event type", `{"event_type":"hataori_test","event_payload":{"key":"key-0"}}`},
		{"empty key", `{"event_type":"hataori_outbox","event_payload":{"key":""}}`},
		{"extra payload field", `{"event_type":"hataori_outbox","event_payload":{"key":"key-0","token":"x"}}`},
		{"extra top-level field", `{"event_type":"hataori_outbox","event_payload":{"key":"key-0"},"token":"x"}`},
		{"repeated event type", `{"event_type":"other","event_type":"hataori_outbox","event_payload":{"key":"key-0"}}`},
		{"other key case", `{"Event_Type":"hataori_outbox","event_payload":{"key":"key-0"}}`},
		{"whitespace", `{"event_type": "hataori_outbox","event_payload":{"key":"key-0"}}`},
		{"trailing data", `{"event_type":"hataori_outbox","event_payload":{"key":"key-0"}}{}`},
		{"invalid UTF-8 key", "{\"event_type\":\"hataori_outbox\",\"event_payload\":{\"key\":\"k\xff\"}}"},
		{"not JSON", `{`},
	} {
		raw := raw
		cases = append(cases, struct {
			label  string
			want   error
			change func(*postContent)
		}{raw.label, errPostRequestMetadata, func(c *postContent) { c.Metadata = json.RawMessage(raw.raw) }})
	}
	for _, c := range cases {
		content := valid()
		c.change(&content)
		body, err := encodePostRequest(content)
		if !errors.Is(err, c.want) || body != nil {
			t.Fatalf("%s: got %q, %v; want no request and %v", c.label, body, err, c.want)
		}
		for _, leak := range []string{"C0000000004", "1000000002.464549", "notification", "markdown**", "key-0"} {
			if strings.Contains(err.Error(), leak) {
				t.Fatalf("%s: error %q echoes %q", c.label, err, leak)
			}
		}
	}
}

// The formatter's exact limits are accepted; one more code point is refused.
func TestPostRequestAcceptsFormatterLimits(t *testing.T) {
	content := postContent{
		Channel:  "C0000000004",
		Text:     strings.Repeat("🙂", notificationCharacterLimit),
		Blocks:   []postMarkdownBlock{{Type: "markdown", Text: strings.Repeat("🙂", markdownCharacterLimit)}},
		Metadata: postRequestMetadata(t, "k"),
	}
	got := mustEncodePostRequest(t, "at limits", content)
	if got["text"] != content.Text || got["blocks"].([]any)[0].(map[string]any)["text"] != content.Blocks[0].Text {
		t.Fatal("content at the limits was not retained")
	}
}
