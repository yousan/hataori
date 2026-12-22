package slack

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

func choicePostJSON(t *testing.T, value any) map[string]json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

func TestBuildChoicePostContent(t *testing.T) {
	// Normalized domain inputs and our outgoing JSON, not service captures.
	for _, n := range []int{0, 1, 25, 26, 100} {
		for _, size := range []int{1, 3999, 4000, 4001, 11999, 12000, 12001, 24001} {
			for _, thread := range []string{"", "opaque.thread.界"} {
				t.Run(fmt.Sprintf("choices=%d/runes=%d/thread=%s", n, size, thread), func(t *testing.T) {
					text := strings.Repeat("🙂", size-1) + "界"
					conv := surface.Conversation{Channel: "opaque.channel.界", Thread: thread}
					keys := make([]string, (size+11999)/12000)
					for i := range keys {
						keys[i] = fmt.Sprintf("caller-key-%d-鍵\"\\", i)
					}
					ids, choices := choiceInputs(n)
					if n > 0 {
						limit := 2000
						if n > 25 {
							limit = 150
						}
						choices[0] = surface.Choice{Label: strings.Repeat("界", 75), Token: strings.Repeat("🙂", limit)}
						ids.BlockID = strings.Repeat("界", 255)
						ids.ActionIDs[0] = strings.Repeat("🙂", 255)
					}
					if n > 1 {
						choices[1] = surface.Choice{Label: "*literal* <@person> 日本語", Token: " opaque<&>\"\\\n\t零🙂 "}
					}
					before, _ := json.Marshal(struct {
						IDs     choiceBlockIDs
						Choices []surface.Choice
						Keys    []string
					}{ids, choices, keys})
					base, err := buildPostContent(conv, text, keys)
					if err != nil {
						t.Fatal(err)
					}
					choice, err := buildChoiceBlock(ids, choices)
					if err != nil {
						t.Fatal(err)
					}
					got, err := buildChoicePostContent(conv, text, keys, ids, choices)
					if err != nil || len(got) != len(base) {
						t.Fatalf("got %d parts, want %d: %v", len(got), len(base), err)
					}
					for i, part := range got {
						wantFields := choicePostJSON(t, base[i])
						gotFields := choicePostJSON(t, part)
						var blocks []json.RawMessage
						if err := json.Unmarshal(wantFields["blocks"], &blocks); err != nil {
							t.Fatal(err)
						}
						if i == len(got)-1 && n > 0 {
							blocks = append(blocks, choice)
							var decoded choiceBlock
							if err := json.Unmarshal(part.Blocks[len(part.Blocks)-1], &decoded); err != nil {
								t.Fatal(err)
							}
							for j, c := range choices {
								var token string
								if n <= 25 {
									token = decoded.Elements[j].Value
								} else {
									token = decoded.Elements[0].Options[j].Value
								}
								if token != c.Token {
									t.Fatalf("choice %d token changed", j)
								}
							}
						}
						wantFields["blocks"], err = json.Marshal(blocks)
						if err != nil {
							t.Fatal(err)
						}
						if !reflect.DeepEqual(gotFields, wantFields) {
							t.Fatalf("part %d changed text, Markdown, target, metadata or final-only choices", i)
						}
					}
					after, _ := json.Marshal(struct {
						IDs     choiceBlockIDs
						Choices []surface.Choice
						Keys    []string
					}{ids, choices, keys})
					if string(before) != string(after) {
						t.Fatal("caller inputs were mutated")
					}
				})
			}
		}
	}
}

func TestBuildChoicePostContentEmptyText(t *testing.T) {
	conv := surface.Conversation{Channel: "channel"}
	base, err := buildPostContent(conv, "", nil)
	if err != nil || base != nil {
		t.Fatalf("text builder empty contract changed: %v, %v", base, err)
	}
	got, err := buildChoicePostContent(conv, "", nil, choiceBlockIDs{}, nil)
	if err != nil || got != nil {
		t.Fatalf("empty text and choices should preserve nil output: %v, %v", got, err)
	}
	ids, choices := choiceInputs(1)
	for _, keys := range [][]string{nil, {"caller-key"}} {
		if got, err := buildChoicePostContent(conv, "", keys, ids, choices); err == nil || got != nil {
			t.Fatal("empty text must not drop choices or invent a delivery identity")
		}
	}
}

func TestBuildChoicePostContentRefusesWholeRequest(t *testing.T) {
	type request struct {
		conv    surface.Conversation
		text    string
		keys    []string
		ids     choiceBlockIDs
		choices []surface.Choice
	}
	cases := []struct {
		name   string
		change func(*request)
	}{
		{"missing channel", func(r *request) { r.conv.Channel = "" }},
		{"invalid channel UTF-8", func(r *request) { r.conv.Channel = "\xff" }},
		{"invalid thread UTF-8", func(r *request) { r.conv.Thread = "\xff" }},
		{"invalid text UTF-8", func(r *request) { r.text += "\xff" }},
		{"missing later key", func(r *request) { r.keys = r.keys[:1] }},
		{"extra key", func(r *request) { r.keys = append(r.keys, "extra") }},
		{"empty later key", func(r *request) { r.keys[1] = "" }},
		{"invalid later key UTF-8", func(r *request) { r.keys[1] = "\xff" }},
		{"excess choices", func(r *request) { r.ids, r.choices = choiceInputs(101) }},
		{"missing block ID", func(r *request) { r.ids.BlockID = "" }},
		{"invalid block ID UTF-8", func(r *request) { r.ids.BlockID = "\xff" }},
		{"long block ID", func(r *request) { r.ids.BlockID = strings.Repeat("界", 256) }},
		{"missing action ID", func(r *request) { r.ids.ActionIDs = nil }},
		{"extra action ID", func(r *request) { r.ids.ActionIDs = append(r.ids.ActionIDs, "extra") }},
		{"empty action ID", func(r *request) { r.ids.ActionIDs[0] = "" }},
		{"invalid action ID UTF-8", func(r *request) { r.ids.ActionIDs[0] = "\xff" }},
		{"long action ID", func(r *request) { r.ids.ActionIDs[0] = strings.Repeat("🙂", 256) }},
		{"empty later label", func(r *request) { r.choices[len(r.choices)-1].Label = "" }},
		{"long later label", func(r *request) { r.choices[len(r.choices)-1].Label = strings.Repeat("界", 76) }},
		{"invalid later label UTF-8", func(r *request) { r.choices[len(r.choices)-1].Label = "\xff" }},
		{"empty later token", func(r *request) { r.choices[len(r.choices)-1].Token = "" }},
		{"invalid later token UTF-8", func(r *request) { r.choices[len(r.choices)-1].Token = "\xff" }},
		{"long later token", func(r *request) {
			limit := 2000
			if len(r.choices) > 25 {
				limit = 150
			}
			r.choices[len(r.choices)-1].Token = strings.Repeat("🙂", limit+1)
		}},
	}
	for _, n := range []int{2, 26} {
		for _, tc := range cases {
			t.Run(fmt.Sprintf("choices=%d/%s", n, tc.name), func(t *testing.T) {
				ids, choices := choiceInputs(n)
				r := request{
					conv: surface.Conversation{Channel: "channel", Thread: "root"},
					text: strings.Repeat("界", 12000) + "🙂", keys: []string{"first", "second"},
					ids: ids, choices: choices,
				}
				tc.change(&r)
				got, err := buildChoicePostContent(r.conv, r.text, r.keys, r.ids, r.choices)
				if err == nil || got != nil {
					t.Fatalf("invalid request returned %d parts: %v", len(got), err)
				}
			})
		}
	}
	for _, n := range []int{2, 26} {
		ids, choices := choiceInputs(n)
		if n == 2 {
			ids.ActionIDs[1] = ids.ActionIDs[0]
		} else {
			choices[1].Token = choices[0].Token
		}
		if got, err := buildChoicePostContent(surface.Conversation{Channel: "channel"}, "text", []string{"key"}, ids, choices); err == nil || got != nil {
			t.Fatal("duplicate action IDs or menu tokens accepted")
		}
	}
}
