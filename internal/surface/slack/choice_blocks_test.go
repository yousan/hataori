package slack

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

func choiceInputs(n int) (choiceBlockIDs, []surface.Choice) {
	ids := choiceBlockIDs{BlockID: "message-iteration-1"}
	choices := make([]surface.Choice, n)
	for i := range choices {
		choices[i] = surface.Choice{Label: "same label", Token: fmt.Sprintf("opaque-%d", i)}
	}
	actions := n
	if n > 25 {
		actions = 1
	}
	for i := 0; i < actions; i++ {
		ids.ActionIDs = append(ids.ActionIDs, fmt.Sprintf("caller-action-%d", i))
	}
	return ids, choices
}

func TestChoiceBlockCountsAndWireShape(t *testing.T) {
	for _, n := range []int{0, 1, 25, 26, 100, 101} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			ids, choices := choiceInputs(n)
			raw, err := buildChoiceBlock(ids, choices)
			if n > 100 {
				if err == nil || raw != nil {
					t.Fatal("unsupported count accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				if raw != nil {
					t.Fatal("empty choices emitted a block")
				}
				return
			}
			var got struct {
				Type     string `json:"type"`
				BlockID  string `json:"block_id"`
				Elements []struct {
					Type     string         `json:"type"`
					ActionID string         `json:"action_id"`
					Text     *choiceText    `json:"text"`
					Value    *string        `json:"value"`
					Options  []choiceOption `json:"options"`
				} `json:"elements"`
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if got.Type != "actions" || got.BlockID != ids.BlockID {
				t.Fatalf("wrong block: %s", raw)
			}
			if n <= 25 {
				if len(got.Elements) != n {
					t.Fatalf("buttons=%d, want %d", len(got.Elements), n)
				}
				for i, e := range got.Elements {
					if e.Type != "button" || e.ActionID != ids.ActionIDs[i] || e.Text == nil || e.Text.Type != "plain_text" || e.Text.Text != choices[i].Label || e.Value == nil || *e.Value != choices[i].Token || len(e.Options) != 0 {
						t.Fatalf("button %d: %s", i, raw)
					}
				}
			} else {
				if len(got.Elements) != 1 {
					t.Fatal("menu is not one element")
				}
				e := got.Elements[0]
				if e.Type != "static_select" || e.ActionID != ids.ActionIDs[0] || e.Text != nil || e.Value != nil || len(e.Options) != n {
					t.Fatalf("wrong menu: %s", raw)
				}
				for i, o := range e.Options {
					if o.Text.Type != "plain_text" || o.Text.Text != choices[i].Label || o.Value != choices[i].Token {
						t.Fatalf("option %d changed", i)
					}
				}
			}
		})
	}
}

func TestChoiceBlockPreservesLiteralLabelsAndOpaqueTokens(t *testing.T) {
	for _, n := range []int{2, 26} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			ids, choices := choiceInputs(n)
			labels := []string{"*bold* <@person> & \"quoted\" 日本語🙂", "*bold* <@person> & \"quoted\" 日本語🙂"}
			tokens := []string{" opaque<&>\"\\\n\t零🙂 ", "different-token"}
			for i := range labels {
				choices[i] = surface.Choice{Label: labels[i], Token: tokens[i]}
			}
			before := append([]surface.Choice(nil), choices...)
			raw, err := buildChoiceBlock(ids, choices)
			if err != nil {
				t.Fatal(err)
			}
			var block choiceBlock
			if err := json.Unmarshal(raw, &block); err != nil {
				t.Fatal(err)
			}
			for i := range labels {
				var text choiceText
				var value string
				if n <= 25 {
					text = *block.Elements[i].Text
					value = block.Elements[i].Value
				} else {
					text = block.Elements[0].Options[i].Text
					value = block.Elements[0].Options[i].Value
				}
				if text.Type != "plain_text" || text.Text != labels[i] || value != tokens[i] {
					t.Fatalf("content changed: %+v %q", text, value)
				}
			}
			if !reflect.DeepEqual(before, choices) {
				t.Fatal("builder mutated choices")
			}
			edited := ids
			edited.BlockID = "caller-fresh-iteration-2"
			next, err := buildChoiceBlock(edited, choices)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(next, &block); err != nil {
				t.Fatal(err)
			}
			if block.BlockID != edited.BlockID {
				t.Fatal("caller edit identity was replaced")
			}
		})
	}
}

func TestChoiceBlockBoundsAndRefusals(t *testing.T) {
	for _, n := range []int{1, 26} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			valueLimit := 2000
			if n > 25 {
				valueLimit = 150
			}
			for _, tc := range []struct {
				name   string
				change func(*choiceBlockIDs, []surface.Choice)
				valid  bool
			}{
				{"max label", func(_ *choiceBlockIDs, c []surface.Choice) { c[0].Label = strings.Repeat("界", 75) }, true},
				{"long label", func(_ *choiceBlockIDs, c []surface.Choice) { c[0].Label = strings.Repeat("界", 76) }, false},
				{"empty label", func(_ *choiceBlockIDs, c []surface.Choice) { c[0].Label = "" }, false},
				{"invalid label", func(_ *choiceBlockIDs, c []surface.Choice) { c[0].Label = string([]byte{0xff}) }, false},
				{"max token", func(_ *choiceBlockIDs, c []surface.Choice) { c[0].Token = strings.Repeat("🙂", valueLimit) }, true},
				{"long token", func(_ *choiceBlockIDs, c []surface.Choice) { c[0].Token = strings.Repeat("🙂", valueLimit+1) }, false},
				{"empty token", func(_ *choiceBlockIDs, c []surface.Choice) { c[0].Token = "" }, false},
				{"invalid token", func(_ *choiceBlockIDs, c []surface.Choice) { c[0].Token = string([]byte{0xff}) }, false},
				{"max IDs", func(ids *choiceBlockIDs, _ []surface.Choice) {
					ids.BlockID = strings.Repeat("界", 255)
					ids.ActionIDs[0] = strings.Repeat("界", 255)
				}, true},
				{"long block ID", func(ids *choiceBlockIDs, _ []surface.Choice) { ids.BlockID = strings.Repeat("x", 256) }, false},
				{"long action ID", func(ids *choiceBlockIDs, _ []surface.Choice) { ids.ActionIDs[0] = strings.Repeat("x", 256) }, false},
				{"missing block ID", func(ids *choiceBlockIDs, _ []surface.Choice) { ids.BlockID = "" }, false},
				{"missing action IDs", func(ids *choiceBlockIDs, _ []surface.Choice) { ids.ActionIDs = nil }, false},
				{"empty action ID", func(ids *choiceBlockIDs, _ []surface.Choice) { ids.ActionIDs[0] = "" }, false},
				{"invalid identity", func(ids *choiceBlockIDs, _ []surface.Choice) { ids.BlockID = string([]byte{0xff}) }, false},
				{"extra action ID", func(ids *choiceBlockIDs, _ []surface.Choice) { ids.ActionIDs = append(ids.ActionIDs, "extra") }, false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					ids, c := choiceInputs(n)
					tc.change(&ids, c)
					raw, err := buildChoiceBlock(ids, c)
					if tc.valid {
						if err != nil || !json.Valid(raw) {
							t.Fatalf("valid boundary refused: %v", err)
						}
					} else if err == nil || raw != nil {
						t.Fatal("invalid input emitted output")
					}
				})
			}
		})
	}
	ids, c := choiceInputs(2)
	ids.ActionIDs[1] = ids.ActionIDs[0]
	if raw, err := buildChoiceBlock(ids, c); err == nil || raw != nil {
		t.Fatal("duplicate action IDs accepted")
	}
	ids, c = choiceInputs(26)
	c[1].Token = c[0].Token
	if raw, err := buildChoiceBlock(ids, c); err == nil || raw != nil {
		t.Fatal("duplicate menu values accepted")
	}
}
