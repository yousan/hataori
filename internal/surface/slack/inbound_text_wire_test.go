package slack

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const inboundTextCapture = "testdata/captures/person-2026-11-28/00009-envelope.json"

// inboundTextCaptured is the part of the recorded person message these tests
// read. The capture file is read in place and never written.
type inboundTextCaptured struct {
	Text  string
	Link  string
	Mixed string
	Code  string
}

func loadInboundTextCapture(t *testing.T) inboundTextCaptured {
	t.Helper()
	data, err := os.ReadFile(filepath.FromSlash(inboundTextCapture))
	if err != nil {
		t.Fatal(err)
	}
	type element struct {
		Type     string    `json:"type"`
		Text     string    `json:"text"`
		URL      string    `json:"url"`
		Elements []element `json:"elements"`
	}
	var envelope struct {
		Body struct {
			Payload struct {
				Event struct {
					Type   string    `json:"type"`
					Text   string    `json:"text"`
					Blocks []element `json:"blocks"`
				} `json:"event"`
			} `json:"payload"`
		} `json:"body"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		t.Fatal(err)
	}
	event := envelope.Body.Payload.Event
	if event.Type != "message" || event.Text == "" || len(event.Blocks) != 1 {
		t.Fatalf("capture is not the recorded person message: type=%q blocks=%d", event.Type, len(event.Blocks))
	}
	got := inboundTextCaptured{Text: event.Text}
	for _, part := range event.Blocks[0].Elements {
		for _, e := range part.Elements {
			switch {
			case e.Type == "link":
				got.Link = e.URL
			case e.Type == "text" && part.Type == "rich_text_section" && strings.Contains(e.Text, "&"):
				got.Mixed = e.Text
			case e.Type == "text" && part.Type == "rich_text_preformatted":
				got.Code = e.Text
			}
		}
	}
	if got.Link == "" || got.Mixed == "" || got.Code == "" {
		t.Fatalf("capture lacks its link, symbol text or preformatted elements: %+v", got)
	}
	return got
}

const (
	inboundTextCapturedWire    = "[hataori test] URL <https://example.invalid/redacted-url-5> <@U0000000023>  &amp; &lt; &gt;\n```code```"
	inboundTextCapturedDecoded = "[hataori test] URL https://example.invalid/redacted-url-5 <@U0000000023>  & < >\n```code```"
)

// The expected result is literal. The capture's own rich_text elements, which
// Slack sent already decoded, corroborate it independently of this decoder.
func TestDecodeInboundTextCapture(t *testing.T) {
	c := loadInboundTextCapture(t)
	if c.Text != inboundTextCapturedWire {
		t.Fatalf("captured text = %q; want %q", c.Text, inboundTextCapturedWire)
	}
	got := decodeInboundText(c.Text)
	if got != inboundTextCapturedDecoded {
		t.Fatalf("decodeInboundText(capture) = %q; want %q", got, inboundTextCapturedDecoded)
	}
	for _, part := range []string{"URL " + c.Link + " ", c.Mixed, "```" + c.Code + "```"} {
		if !strings.Contains(got, part) {
			t.Fatalf("decoded capture %q lacks the rich_text content %q", got, part)
		}
	}
}

// Every wire value below is a fixture-derived mutation: a fragment of the
// recorded text, replaced in place. None of them is an observation of what
// Slack sends. Expected results are written out literally.
func TestDecodeInboundTextMutations(t *testing.T) {
	c := loadInboundTextCapture(t)
	type fragment struct{ wire, decoded string }
	var (
		url     = fragment{"<https://example.invalid/redacted-url-5>", "https://example.invalid/redacted-url-5"}
		symbols = fragment{"&amp; &lt; &gt;", "& < >"}
		code    = fragment{"```code```", "```code```"}
	)
	for _, tc := range []struct {
		name       string
		from       fragment
		wire, want string
	}{
		{"mutation: double-escaped entities decode once", symbols,
			"&amp;amp; &amp;lt; &amp;gt; &amp;amp;amp;",
			"&amp; &lt; &gt; &amp;amp;"},
		{"mutation: escaped mention and link stay literal text", symbols,
			"&lt;@U0000000023&gt; &lt;https://example.invalid/redacted-url-5&gt; &lt;!here&gt;",
			"<@U0000000023> <https://example.invalid/redacted-url-5> <!here>"},
		{"mutation: escaped entity next to a wrapper is not reinterpreted", symbols,
			"&lt;&lt;@U0000000023&gt;&gt; &amp;lt;@U0000000023&amp;gt;",
			"<<@U0000000023>> &lt;@U0000000023&gt;"},
		{"mutation: entities inside the URL decode once", url,
			"<https://example.invalid/redacted-url-5?a=1&amp;b=2&amp;amp;c=&lt;>",
			"https://example.invalid/redacted-url-5?a=1&b=2&amp;c=<"},
		{"mutation: http scheme", url,
			"<http://example.invalid/redacted-url-5>",
			"http://example.invalid/redacted-url-5"},
		{"mutation: code span", code,
			"`&lt;b&gt; &amp;amp; <@U0000000023>`",
			"`<b> &amp; <@U0000000023>`"},
		{"mutation: code fence with wrapper and escapes", code,
			"```\n<https://example.invalid/redacted-url-5> &lt;@U0000000023&gt; &amp;lt;\n```",
			"```\nhttps://example.invalid/redacted-url-5 <@U0000000023> &lt;\n```"},
		{"mutation: unclosed wrapper", url,
			"<https://example.invalid/redacted-url-5 &amp; tail",
			"<https://example.invalid/redacted-url-5 & tail"},
		{"mutation: nested wrapper opener", url,
			"<<https://example.invalid/redacted-url-5>",
			"<https://example.invalid/redacted-url-5"},
		{"mutation: stray closer", url,
			"&gt;https://example.invalid/redacted-url-5>",
			">https://example.invalid/redacted-url-5>"},
		{"mutation: empty and scheme-only wrappers", url,
			"<> <https://> <http://>",
			"<> <https://> <http://>"},
		{"mutation: URL with whitespace or line break", url,
			"<https://example.invalid/a b> <https://example.invalid/a\nb>",
			"<https://example.invalid/a b> <https://example.invalid/a\nb>"},
		{"mutation: labelled link stays literal", url,
			"<https://example.invalid/redacted-url-5|label &amp; more>",
			"<https://example.invalid/redacted-url-5|label &amp; more>"},
		{"mutation: other wrappers stay literal", url,
			"<mailto:a@example.invalid> <HTTPS://example.invalid/x> <#C0000000005|general> <!subteam^S0000000001> <@U0000000023|name>",
			"<mailto:a@example.invalid> <HTTPS://example.invalid/x> <#C0000000005|general> <!subteam^S0000000001> <@U0000000023|name>"},
		{"mutation: other entities stay literal", symbols,
			"&quot; &#60; &#x3c; &amp &lt &AMP; & ;",
			"&quot; &#60; &#x3c; &amp &lt &AMP; & ;"},
		{"mutation: Unicode, invalid UTF-8 and line breaks are preserved", symbols,
			"日本語 ✓ &amp; é\xff\r\n\ttab",
			"日本語 ✓ & é\xff\r\n\ttab"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if strings.Count(c.Text, tc.from.wire) != 1 || strings.Count(inboundTextCapturedDecoded, tc.from.decoded) != 1 {
				t.Fatalf("capture does not contain %q exactly once", tc.from.wire)
			}
			wire := strings.Replace(c.Text, tc.from.wire, tc.wire, 1)
			want := strings.Replace(inboundTextCapturedDecoded, tc.from.decoded, tc.want, 1)
			if got := decodeInboundText(wire); got != want {
				t.Fatalf("decodeInboundText(%q)\n got %q\nwant %q", wire, got, want)
			}
		})
	}
}
