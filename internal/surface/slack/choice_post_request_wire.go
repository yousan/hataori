package slack

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/surface"
)

// encodeChoicePostRequest encodes one part from buildChoicePostContent. The
// builder owns ordering: only its final part carries actions. This function
// neither posts nor allocates keys, authorizes choices or retries delivery.
// Raw blocks must be byte-for-byte builder output, rejecting extra, repeated,
// case-folded or otherwise ambiguous fields before producing any request.
func encodeChoicePostRequest(content choicePostContent) ([]byte, error) {
	if len(content.Blocks) < 1 || len(content.Blocks) > 2 {
		return nil, errPostRequestContent
	}
	var markdown postMarkdownBlock
	if !decodeBuiltPostBlock(content.Blocks[0], &markdown) {
		return nil, errPostRequestContent
	}
	base := content.postContent
	base.Blocks = []postMarkdownBlock{markdown}
	textBody, err := encodePostRequest(base)
	if err != nil {
		return nil, err
	}
	if len(content.Blocks) == 1 {
		return textBody, nil
	}
	actions, ok := decodeBuiltChoiceBlock(content.Blocks[1])
	if !ok {
		return nil, errPostRequestContent
	}
	// Embedding retains the text encoder's fixed envelope; only blocks changes.
	var wire postRequestWire
	if json.Unmarshal(textBody, &wire) != nil {
		return nil, errPostRequestContent
	}
	request := struct {
		postRequestWire
		Blocks []any `json:"blocks"`
	}{wire, []any{markdown, actions}}
	var body bytes.Buffer
	enc := json.NewEncoder(&body)
	enc.SetEscapeHTML(false)
	if enc.Encode(request) != nil {
		return nil, errPostRequestContent
	}
	return bytes.TrimSuffix(body.Bytes(), []byte("\n")), nil
}

// All builder blocks fit below this conservative bound even if every allowed
// character requires six JSON bytes. Bound allocation before decoding input.
const builtPostBlockByteLimit = 1 << 20

func decodeBuiltPostBlock(raw json.RawMessage, out any) bool {
	if len(raw) > builtPostBlockByteLimit || !utf8.Valid(raw) || json.Unmarshal(raw, out) != nil {
		return false
	}
	canonical, err := json.Marshal(out)
	return err == nil && bytes.Equal(raw, canonical)
}

func decodeBuiltChoiceBlock(raw json.RawMessage) (choiceBlock, bool) {
	var block choiceBlock
	if !decodeBuiltPostBlock(raw, &block) || block.Type != "actions" || len(block.Elements) == 0 || len(block.Elements) > 25 {
		return choiceBlock{}, false
	}
	ids := choiceBlockIDs{BlockID: block.BlockID}
	var choices []surface.Choice
	if len(block.Elements) == 1 && block.Elements[0].Type == "static_select" {
		menu := block.Elements[0]
		if menu.Text != nil || menu.Value != "" || len(menu.Options) <= 25 || len(menu.Options) > 100 {
			return choiceBlock{}, false
		}
		ids.ActionIDs = []string{menu.ActionID}
		for _, option := range menu.Options {
			if option.Text.Type != "plain_text" {
				return choiceBlock{}, false
			}
			choices = append(choices, surface.Choice{Label: option.Text.Text, Token: option.Value})
		}
	} else {
		for _, button := range block.Elements {
			if button.Type != "button" || button.Text == nil || button.Text.Type != "plain_text" || len(button.Options) != 0 {
				return choiceBlock{}, false
			}
			ids.ActionIDs = append(ids.ActionIDs, button.ActionID)
			choices = append(choices, surface.Choice{Label: button.Text.Text, Token: button.Value})
		}
	}
	canonical, err := buildChoiceBlock(ids, choices)
	return block, err == nil && bytes.Equal(raw, canonical)
}
