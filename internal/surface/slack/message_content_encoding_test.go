package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// The content-object reader refuses JSON text that encoding/json would
// silently change: malformed raw UTF-8 and unpaired UTF-16 surrogate escapes
// become U+FFFD there. Every input below is a synthetic, labelled mutation of
// an unchanged person-run capture; none is an additional Slack recording.

const (
	messageContentEncodingValueSentinel = "SYNTHETIC-ENCODING-VALUE"
	messageContentEncodingKeySentinel   = "SYNTHETIC-ENCODING-KEY"
)

// messageContentEncodingMalformed are raw JSON string bodies, inserted between
// the quotes exactly as written. Raw bytes are not valid UTF-8; escapes are
// syntactically valid JSON that does not encode a Unicode scalar value.
var messageContentEncodingMalformed = []struct{ name, raw string }{
	{"raw invalid byte", "synthetic \xff text"},
	{"raw truncated sequence", "synthetic \xe2\x82"},
	{"raw overlong slash", "synthetic \xc0\xaf text"},
	{"raw encoded surrogate", "synthetic \xed\xa0\x80 text"},
	{"lone high escape", `synthetic \ud800`},
	{"lone uppercase high escape", `synthetic \uD83D text`},
	{"high escape before text", `synthetic \ud83dx`},
	{"lone low escape", `\ude00 synthetic`},
	{"reversed pair", `synthetic \ude00\ud83d`},
	{"high escape before high escape", `synthetic \ud83d\ud83d\ude00`},
	{"high escape before scalar escape", `synthetic \ud83d\u0041`},
	{"escaped backslash then lone escape", `synthetic \\\ud800`},
}

// messageContentEncodingValid stays unchanged apart from the single
// decodeInboundText pass: a second pass would turn "&lt;" into "<".
var messageContentEncodingValid = []struct{ name, raw, want string }{
	{"paired escapes", `synthetic \ud83d\ude00 \uD83D\uDE00`, "synthetic \U0001F600 \U0001F600"},
	{"literal replacement rune", "synthetic \xef\xbf\xbd text", "synthetic \uFFFD text"},
	{"escaped replacement rune", `synthetic \ufffd text`, "synthetic \uFFFD text"},
	{"escaped backslash before surrogate-like text", `synthetic \\ud800 \\udc00`, `synthetic \ud800 \udc00`},
	{"backslash then paired escape", `synthetic \\\ud83d\ude00`, "synthetic \\\U0001F600"},
	{"raw multibyte text", "synthetic \xc3\xa9 \xf0\x9f\x98\x80", "synthetic \u00e9 \U0001F600"},
	{"decoded exactly once", `&amp;lt; \ud83d\ude00 \ufffd`, "&lt; \U0001F600 \uFFFD"},
}

// messageContentEncodingTarget names one place in one capture. object picks
// the JSON object to change; key, when set, is the value replaced there,
// otherwise a new key is inserted. edit selects decodeMessageEditWire.
type messageContentEncodingTarget struct {
	name, file string
	edit       bool
	object     func(ev map[string]any) map[string]any
	key        string
	// current reports that the value is the observation's own text.
	current bool
}

func messageContentEncodingSelf(ev map[string]any) map[string]any { return ev }

func messageContentEncodingTargets() []messageContentEncodingTarget {
	root := func(ev map[string]any) map[string]any { return messageAddressObject(ev, "root") }
	return []messageContentEncodingTarget{
		{name: "new message text", file: "00009-envelope.json", object: messageContentEncodingSelf, key: "text", current: true},
		{name: "reply text", file: "00012-envelope.json", object: messageContentEncodingSelf, key: "text", current: true},
		{name: "broadcast text", file: "00023-envelope.json", object: messageContentEncodingSelf, key: "text", current: true},
		{name: "edit nested message text", file: messageEditCapture, edit: true, object: messageEditNested, key: "text", current: true},
		{name: "broadcast embedded root text", file: "00023-envelope.json", object: root, key: "text"},
		{name: "edit previous message text", file: messageEditCapture, edit: true, object: messageEditPrevious, key: "text"},
		{name: "reply channel", file: "00012-envelope.json", object: messageContentEncodingSelf, key: "channel"},
		{name: "reply identity", file: "00012-envelope.json", object: messageContentEncodingSelf, key: "ts"},
		{name: "reply thread", file: "00012-envelope.json", object: messageContentEncodingSelf, key: "thread_ts"},
		{name: "reply channel type", file: "00012-envelope.json", object: messageContentEncodingSelf, key: "channel_type"},
		{name: "broadcast subtype", file: "00023-envelope.json", object: messageContentEncodingSelf, key: "subtype"},
		{name: "broadcast embedded root identity", file: "00023-envelope.json", object: root, key: "ts"},
		{name: "edit nested message identity", file: messageEditCapture, edit: true, object: messageEditNested, key: "ts"},
		{name: "reply unread field", file: "00012-envelope.json", object: messageContentEncodingSelf, key: "client_msg_id"},
		{name: "reply inserted key", file: "00012-envelope.json", object: messageContentEncodingSelf},
		{name: "broadcast embedded root inserted key", file: "00023-envelope.json", object: root},
		{name: "edit nested message inserted key", file: messageEditCapture, edit: true, object: messageEditNested},
		{name: "edit previous message inserted key", file: messageEditCapture, edit: true, object: messageEditPrevious},
		{name: "edit event inserted key", file: messageEditCapture, edit: true, object: messageContentEncodingSelf},
	}
}

// messageContentEncodingEvent returns the capture with one sentinel placed at
// the target and then replaced by raw, which is inserted without escaping.
// Raw keys get a recognized name after them, so an unpaired escape in front of
// "text" cannot be mistaken for a field the decoders never read.
func messageContentEncodingEvent(t *testing.T, target messageContentEncodingTarget, raw string) []byte {
	t.Helper()
	_, event := messageAddressEnvelope(t, target.file)
	sentinel, insert := messageContentEncodingValueSentinel, raw
	data := messageAddressMutate(t, event, func(ev map[string]any) {
		obj := target.object(ev)
		if target.key == "" {
			obj[messageContentEncodingKeySentinel] = "synthetic"
			sentinel, insert = messageContentEncodingKeySentinel, raw+"text"
			return
		}
		if _, ok := obj[target.key].(string); !ok {
			t.Fatalf("capture has no string %q at the target", target.key)
		}
		obj[target.key] = messageContentEncodingValueSentinel
	})
	quoted := []byte(`"` + sentinel + `"`)
	if bytes.Count(data, quoted) != 1 {
		t.Fatal("sentinel is not unique in the mutated capture")
	}
	return bytes.Replace(data, quoted, []byte(`"`+insert+`"`), 1)
}

// messageContentEncodingDecoders are the two production decoders, replaced
// by deliberately broken ones in the negative controls below.
type messageContentEncodingDecoders struct {
	content func(messageAddressWireInput, []byte) (messageContentFacts, error)
	edit    func(messageAddressWireInput, []byte) (messageEditObservation, error)
}

var messageContentEncodingProduction = messageContentEncodingDecoders{decodeMessageContentWire, decodeMessageEditWire}

// messageContentEncodingRefused reports whether the decoder for target yields
// zero facts and its fixed, payload-free malformed diagnostic.
func messageContentEncodingRefused(dec messageContentEncodingDecoders, target messageContentEncodingTarget, data []byte) error {
	in := messageAddressWireInput{Workspace: messageAddressWorkspace}
	var emitted bool
	var err, wantErr error
	if target.edit {
		var edit messageEditObservation
		edit, err = dec.edit(in, data)
		emitted, wantErr = !reflect.DeepEqual(edit, messageEditObservation{}), errMessageEditMalformed
	} else {
		var content messageContentFacts
		content, err = dec.content(in, data)
		emitted, wantErr = content != (messageContentFacts{}), errMessageContentMalformed
	}
	if emitted {
		return fmt.Errorf("facts emitted after refusal (error %v)", err)
	}
	if !errors.Is(err, wantErr) {
		return fmt.Errorf("error = %v; want %v", err, wantErr)
	}
	if strings.Contains(err.Error(), "synthetic") || strings.Contains(err.Error(), "hataori test") || strings.Contains(err.Error(), "1000000") {
		return errors.New("diagnostic leaks payload")
	}
	return nil
}

// messageContentEncodingText decodes data with the decoder for target and
// returns the observation's own text.
func messageContentEncodingText(dec messageContentEncodingDecoders, target messageContentEncodingTarget, data []byte) (string, error) {
	in := messageAddressWireInput{Workspace: messageAddressWorkspace}
	if target.edit {
		got, err := dec.edit(in, data)
		return got.Current.Text, err
	}
	got, err := dec.content(in, data)
	return got.Text, err
}

func TestMessageContentEncodingRefused(t *testing.T) {
	for _, target := range messageContentEncodingTargets() {
		for _, bad := range messageContentEncodingMalformed {
			t.Run(target.name+"/"+bad.name, func(t *testing.T) {
				if err := messageContentEncodingRefused(messageContentEncodingProduction, target, messageContentEncodingEvent(t, target, bad.raw)); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

// Valid text in the observation's own field reaches it unchanged after one
// decodeInboundText pass; the same text elsewhere leaves the captured
// observation as it was.
func TestMessageContentEncodingValidTextUnchanged(t *testing.T) {
	in := messageAddressWireInput{Workspace: messageAddressWorkspace}
	for _, target := range messageContentEncodingTargets() {
		if target.key != "text" {
			continue
		}
		_, event := messageAddressEnvelope(t, target.file)
		captured, err := messageContentEncodingText(messageContentEncodingProduction, target, event)
		if err != nil {
			t.Fatalf("%s: unchanged capture refused: %v", target.name, err)
		}
		for _, good := range messageContentEncodingValid {
			t.Run(target.name+"/"+good.name, func(t *testing.T) {
				data := messageContentEncodingEvent(t, target, good.raw)
				want := captured
				if target.current {
					want = good.want
				}
				got, err := messageContentEncodingText(messageContentEncodingProduction, target, data)
				if err != nil || got != want {
					t.Fatalf("text = %q, %v; want %q", got, err, want)
				}
				if target.edit {
					edit, _ := decodeMessageEditWire(in, data)
					wantEdit := messageEditCapturedWant()
					wantEdit.Current.Text = want
					if !reflect.DeepEqual(edit, wantEdit) {
						t.Fatalf("edit = %+v; want %+v", edit, wantEdit)
					}
				}
			})
		}
	}
}

// messageContentEncodingLossy is what encoding/json makes of data: every
// malformed sequence becomes U+FFFD. Decoding its output is the decoders
// without the encoding check.
func messageContentEncodingLossy(data []byte) []byte {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return data
	}
	out, err := json.Marshal(v)
	if err != nil {
		return data
	}
	return out
}

// messageContentEncodingBorrow decodes data again with the current text taken
// from source when the production decoder refuses it.
func messageContentEncodingBorrow(data []byte, current, source func(map[string]any) map[string]any) []byte {
	var ev map[string]any
	if json.Unmarshal(messageContentEncodingLossy(data), &ev) != nil {
		return data
	}
	from, ok := source(ev)["text"]
	if !ok {
		return data
	}
	current(ev)["text"] = from
	out, err := json.Marshal(ev)
	if err != nil {
		return data
	}
	return out
}

// The refusal checks above must reject decoders that read substituted text,
// or that fill an invalid current text from the previous message or the
// embedded root. Each broken decoder must fail every case it names.
func TestMessageContentEncodingNegativeControls(t *testing.T) {
	root := func(ev map[string]any) map[string]any { return messageAddressObject(ev, "root") }
	controls := []struct {
		name    string
		dec     messageContentEncodingDecoders
		targets func(messageContentEncodingTarget) bool
	}{
		{"encoding check removed", messageContentEncodingDecoders{
			content: func(in messageAddressWireInput, data []byte) (messageContentFacts, error) {
				return decodeMessageContentWire(in, messageContentEncodingLossy(data))
			},
			edit: func(in messageAddressWireInput, data []byte) (messageEditObservation, error) {
				return decodeMessageEditWire(in, messageContentEncodingLossy(data))
			},
		}, func(target messageContentEncodingTarget) bool {
			return target.key == "text" || target.key == "client_msg_id"
		}},
		{"current text borrowed from previous message or root", messageContentEncodingDecoders{
			content: func(in messageAddressWireInput, data []byte) (messageContentFacts, error) {
				got, err := decodeMessageContentWire(in, data)
				if err != nil {
					return decodeMessageContentWire(in, messageContentEncodingBorrow(data, messageContentEncodingSelf, root))
				}
				return got, err
			},
			edit: func(in messageAddressWireInput, data []byte) (messageEditObservation, error) {
				got, err := decodeMessageEditWire(in, data)
				if err != nil {
					return decodeMessageEditWire(in, messageContentEncodingBorrow(data, messageEditNested, messageEditPrevious))
				}
				return got, err
			},
		}, func(target messageContentEncodingTarget) bool {
			return target.current && (target.edit || target.file == "00023-envelope.json")
		}},
	}
	for _, control := range controls {
		t.Run(control.name, func(t *testing.T) {
			checked := 0
			for _, target := range messageContentEncodingTargets() {
				if !control.targets(target) {
					continue
				}
				for _, bad := range messageContentEncodingMalformed {
					data := messageContentEncodingEvent(t, target, bad.raw)
					if messageContentEncodingRefused(control.dec, target, data) == nil {
						t.Errorf("%s/%s: broken decoder passed the refusal check", target.name, bad.name)
					}
					checked++
				}
			}
			if checked == 0 {
				t.Fatal("control checked nothing")
			}
		})
	}
}
