package slack

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

func mustChoiceRequest(t *testing.T, part choicePostContent) map[string]any {
	t.Helper()
	raw, err := encodeChoicePostRequest(part)
	if err != nil {
		t.Fatal(err)
	}
	return postRequestObject(t, "choice request", raw)
}

// The elements, fallback, target and preview flags below come from committed
// request bytes, not Slack responses (which add fields). The Markdown block,
// caller block ID and canonical metadata are application-owned composition;
// these captures do not prove that whole composition or menu service behavior.
func TestChoicePostRequestCapturedButtons(t *testing.T) {
	for _, name := range []string{
		"formats-2026-11-28/00018-format-channel-buttons.json",
		"formats-2026-11-28/00030-format-thread-buttons.json",
		"person-2026-11-28/00006-person-root.json",
	} {
		t.Run(name, func(t *testing.T) {
			captured := loadPostRequestCapture(t, name)
			actions := captured["blocks"].([]any)[0].(map[string]any)
			ids := choiceBlockIDs{BlockID: "caller-iteration"}
			var choices []surface.Choice
			for _, value := range actions["elements"].([]any) {
				button := value.(map[string]any)
				ids.ActionIDs = append(ids.ActionIDs, button["action_id"].(string))
				choices = append(choices, surface.Choice{Label: button["text"].(map[string]any)["text"].(string), Token: button["value"].(string)})
			}
			thread, _ := captured["thread_ts"].(string)
			parts, err := buildChoicePostContent(surface.Conversation{Channel: captured["channel"].(string), Thread: thread}, captured["text"].(string), []string{"caller-key"}, ids, choices)
			if err != nil || len(parts) != 1 {
				t.Fatalf("build: %d, %v", len(parts), err)
			}
			got := mustChoiceRequest(t, parts[0])
			want := make(map[string]any)
			for k, v := range captured {
				want[k] = v
			}
			wantActions := map[string]any{"type": actions["type"], "block_id": ids.BlockID, "elements": actions["elements"]}
			want["blocks"] = []any{map[string]any{"type": "markdown", "text": captured["text"]}, wantActions}
			want["metadata"] = map[string]any{"event_type": deliveryEventType, "event_payload": map[string]any{"key": "caller-key"}}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %#v\nwant %#v", got, want)
			}
		})
	}
}

// Menu, size and literal-token cases are application-owned builder contracts,
// not captured service evidence. The independent expected blocks catch a
// compiling control that drops actions or changes the request target.
func TestChoicePostRequestBuiltParts(t *testing.T) {
	for _, n := range []int{0, 1, 25, 26, 100} {
		for _, thread := range []string{"", "opaque.root.000界"} {
			t.Run(fmt.Sprintf("%d/%s", n, thread), func(t *testing.T) {
				ids, choices := choiceInputs(n)
				if n > 0 {
					valueLimit := 2000
					if n > 25 {
						valueLimit = 150
					}
					ids.BlockID = strings.Repeat("界", 255)
					ids.ActionIDs[0] = strings.Repeat("🙂", 255)
					choices[0] = surface.Choice{Label: strings.Repeat("界", 75), Token: strings.Repeat("🙂", valueLimit)}
				}
				if n > 1 {
					choices[1] = surface.Choice{Label: "*literal* <@person> & 日本語", Token: " opaque<&>\"\\\n\t零🙂 "}
				}
				conv := surface.Conversation{Channel: "opaque.channel.界", Thread: thread}
				text := strings.Repeat("a<&>🙂", 4800) + "last"
				keys := []string{"caller-key-0", "caller-key-1", "caller-key-2"}
				base, err := buildPostContent(conv, text, keys)
				if err != nil {
					t.Fatal(err)
				}
				parts, err := buildChoicePostContent(conv, text, keys, ids, choices)
				if err != nil || len(parts) != len(base) {
					t.Fatalf("build: %d, %v", len(parts), err)
				}
				before, _ := json.Marshal(parts)
				var joined strings.Builder
				for i, part := range parts {
					body, err := encodeChoicePostRequest(part)
					if err != nil {
						t.Fatal(err)
					}
					got := postRequestObject(t, "part", body)
					plain, err := encodePostRequest(base[i])
					if err != nil {
						t.Fatal(err)
					}
					want := postRequestObject(t, "text baseline", plain)
					if n == 0 || i < len(parts)-1 {
						if !bytes.Equal(body, plain) {
							t.Fatalf("part %d: text-only bytes changed", i)
						}
					} else {
						var elements []any
						if n <= 25 {
							for j, c := range choices {
								elements = append(elements, map[string]any{"type": "button", "action_id": ids.ActionIDs[j], "text": map[string]any{"type": "plain_text", "text": c.Label}, "value": c.Token})
							}
						} else {
							var options []any
							for _, c := range choices {
								options = append(options, map[string]any{"text": map[string]any{"type": "plain_text", "text": c.Label}, "value": c.Token})
							}
							elements = []any{map[string]any{"type": "static_select", "action_id": ids.ActionIDs[0], "options": options}}
						}
						want["blocks"] = append(want["blocks"].([]any), map[string]any{"type": "actions", "block_id": ids.BlockID, "elements": elements})
					}
					if !reflect.DeepEqual(got, want) {
						t.Fatalf("part %d changed target, fallback, blocks, metadata or preview suppression", i)
					}
					joined.WriteString(got["blocks"].([]any)[0].(map[string]any)["text"].(string))
				}
				if joined.String() != text {
					t.Fatal("text lost or reordered")
				}
				after, _ := json.Marshal(parts)
				if !bytes.Equal(before, after) {
					t.Fatal("input mutated")
				}
			})
		}
	}
}

func choiceRequestBaseline(t *testing.T, n int) choicePostContent {
	t.Helper()
	ids, choices := choiceInputs(n)
	parts, err := buildChoicePostContent(surface.Conversation{Channel: "caller-channel", Thread: "caller-root"}, "notification <&>", []string{"caller-key"}, ids, choices)
	if err != nil {
		t.Fatal(err)
	}
	return parts[0]
}

func replaceChoiceRequestBlock(t *testing.T, part *choicePostContent, change func(*choiceBlock)) {
	t.Helper()
	var block choiceBlock
	if err := json.Unmarshal(part.Blocks[1], &block); err != nil {
		t.Fatal(err)
	}
	change(&block)
	raw, err := json.Marshal(block)
	if err != nil {
		t.Fatal(err)
	}
	part.Blocks[1] = raw
}

// All mutations below are labelled negative inputs, not service evidence.
func TestChoicePostRequestRefusals(t *testing.T) {
	cases := []struct {
		name   string
		change func(*choicePostContent)
	}{
		{"missing channel", func(p *choicePostContent) { p.Channel = "" }},
		{"invalid channel", func(p *choicePostContent) { p.Channel = "\xff" }},
		{"invalid root", func(p *choicePostContent) { p.ThreadTS = "\xff" }},
		{"missing fallback", func(p *choicePostContent) { p.Text = "" }},
		{"invalid fallback", func(p *choicePostContent) { p.Text = "\xff" }},
		{"long fallback", func(p *choicePostContent) { p.Text = strings.Repeat("🙂", notificationCharacterLimit+1) }},
		{"missing metadata", func(p *choicePostContent) { p.Metadata = nil }},
		{"foreign metadata", func(p *choicePostContent) {
			p.Metadata = json.RawMessage(`{"event_type":"other","event_payload":{"key":"caller-key"}}`)
		}},
		{"duplicate metadata", func(p *choicePostContent) {
			p.Metadata = json.RawMessage(`{"event_type":"other","event_type":"hataori_outbox","event_payload":{"key":"caller-key"}}`)
		}},
		{"missing blocks", func(p *choicePostContent) { p.Blocks = nil }},
		{"extra block", func(p *choicePostContent) { p.Blocks = append(p.Blocks, p.Blocks[1]) }},
		{"actions first", func(p *choicePostContent) { p.Blocks[0], p.Blocks[1] = p.Blocks[1], p.Blocks[0] }},
		{"two markdown blocks", func(p *choicePostContent) { p.Blocks[1] = p.Blocks[0] }},
	}
	for _, raw := range []string{
		`null`, `{`, `{} {}`, `{"type":"section","text":"x"}`, `{"type":"markdown","text":""}`,
		`{"type":"markdown","text":"x","token":"foreign"}`, `{"Type":"markdown","text":"x"}`,
		`{"type":"markdown","text":"old","text":"x"}`, `{"type":"markdown","text":"\ud800"}`,
		"{\"type\":\"markdown\",\"text\":\"\xff\"}",
		`{"type":"markdown","text":"` + strings.Repeat("界", markdownCharacterLimit+1) + `"}`,
		strings.Repeat(" ", builtPostBlockByteLimit+1),
	} {
		cases = append(cases, struct {
			name   string
			change func(*choicePostContent)
		}{fmt.Sprintf("negative markdown %d", len(cases)), func(p *choicePostContent) { p.Blocks[0] = json.RawMessage(raw) }})
	}
	for _, raw := range []string{
		`null`, `{`, `{} {}`, `{"type":"actions","block_id":"b","elements":[]}`,
		`{"type":"actions","block_id":"b","elements":null}`, `{"type":"actions","block_id":"b","block_id":"c","elements":[]}`,
		strings.Repeat(" ", builtPostBlockByteLimit+1),
	} {
		cases = append(cases, struct {
			name   string
			change func(*choicePostContent)
		}{fmt.Sprintf("negative actions %d", len(cases)), func(p *choicePostContent) { p.Blocks[1] = json.RawMessage(raw) }})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			part := choiceRequestBaseline(t, 1)
			tc.change(&part)
			body, err := encodeChoicePostRequest(part)
			if err == nil || body != nil {
				t.Fatalf("invalid input emitted request: %q, %v", body, err)
			}
			for _, secret := range []string{"caller-channel", "caller-root", "caller-key", "notification"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("error leaked input: %v", err)
				}
			}
		})
	}
}

func TestChoicePostRequestRejectsForeignAndUnboundedChoices(t *testing.T) {
	for _, n := range []int{1, 26} {
		for _, tc := range []struct {
			name   string
			change func(*choiceBlock)
		}{
			{"foreign block type", func(b *choiceBlock) { b.Type = "section" }},
			{"missing block ID", func(b *choiceBlock) { b.BlockID = "" }},
			{"long block ID", func(b *choiceBlock) { b.BlockID = strings.Repeat("界", 256) }},
			{"missing action ID", func(b *choiceBlock) { b.Elements[0].ActionID = "" }},
			{"long action ID", func(b *choiceBlock) { b.Elements[0].ActionID = strings.Repeat("🙂", 256) }},
			{"foreign element", func(b *choiceBlock) { b.Elements[0].Type = "overflow" }},
			{"mixed shapes", func(b *choiceBlock) {
				b.Elements[0].Text = &choiceText{Type: "plain_text", Text: "label"}
				b.Elements[0].Options = []choiceOption{{Text: choiceText{Type: "plain_text", Text: "label"}, Value: "value"}}
			}},
			{"too many", func(b *choiceBlock) {
				if n == 1 {
					for len(b.Elements) < 26 {
						e := b.Elements[0]
						e.ActionID = fmt.Sprint(len(b.Elements))
						b.Elements = append(b.Elements, e)
					}
				} else {
					for len(b.Elements[0].Options) < 101 {
						b.Elements[0].Options = append(b.Elements[0].Options, b.Elements[0].Options[0])
					}
				}
			}},
			{"duplicate identity or value", func(b *choiceBlock) {
				if n == 1 {
					b.Elements = append(b.Elements, b.Elements[0])
				} else {
					b.Elements[0].Options[1].Value = b.Elements[0].Options[0].Value
				}
			}},
			{"empty label", func(b *choiceBlock) {
				if n == 1 {
					b.Elements[0].Text.Text = ""
				} else {
					b.Elements[0].Options[0].Text.Text = ""
				}
			}},
			{"long label", func(b *choiceBlock) {
				if n == 1 {
					b.Elements[0].Text.Text = strings.Repeat("界", 76)
				} else {
					b.Elements[0].Options[0].Text.Text = strings.Repeat("界", 76)
				}
			}},
			{"foreign text type", func(b *choiceBlock) {
				if n == 1 {
					b.Elements[0].Text.Type = "mrkdwn"
				} else {
					b.Elements[0].Options[0].Text.Type = "mrkdwn"
				}
			}},
			{"empty token", func(b *choiceBlock) {
				if n == 1 {
					b.Elements[0].Value = ""
				} else {
					b.Elements[0].Options[0].Value = ""
				}
			}},
			{"long token", func(b *choiceBlock) {
				if n == 1 {
					b.Elements[0].Value = strings.Repeat("🙂", 2001)
				} else {
					b.Elements[0].Options[0].Value = strings.Repeat("🙂", 151)
				}
			}},
			{"undersized menu or missing button text", func(b *choiceBlock) {
				if n == 1 {
					b.Elements[0].Text = nil
				} else {
					b.Elements[0].Options = b.Elements[0].Options[:25]
				}
			}},
		} {
			t.Run(fmt.Sprintf("%d/%s", n, tc.name), func(t *testing.T) {
				part := choiceRequestBaseline(t, n)
				replaceChoiceRequestBlock(t, &part, tc.change)
				if body, err := encodeChoicePostRequest(part); err == nil || body != nil {
					t.Fatalf("invalid choices emitted request: %q, %v", body, err)
				}
			})
		}
		for _, mutation := range []func(string) string{
			func(s string) string {
				return strings.Replace(s, `"type":"actions"`, `"type":"foreign","type":"actions"`, 1)
			},
			func(s string) string { return strings.Replace(s, `"action_id":`, `"Action_ID":`, 1) },
			func(s string) string { return strings.Replace(s, `"elements":`, `"foreign":true,"elements":`, 1) },
			func(s string) string {
				return strings.Replace(s, `"type":"plain_text"`, `"type":"plain_text","emoji":true`, 1)
			},
			func(s string) string {
				return strings.Replace(s, `"value":`, `"url":"https://example.invalid/","value":`, 1)
			},
			func(s string) string { return strings.Replace(s, `"text":"same label"`, `"text":"\ud800"`, 1) },
			func(s string) string { return s + `{}` },
		} {
			part := choiceRequestBaseline(t, n)
			part.Blocks[1] = json.RawMessage(mutation(string(part.Blocks[1])))
			if body, err := encodeChoicePostRequest(part); err == nil || body != nil {
				t.Fatalf("foreign/ambiguous choices emitted request: %q, %v", body, err)
			}
		}
	}
}
