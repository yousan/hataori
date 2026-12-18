package slack

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// The recorded person edit of a reply: the nested message, its previous
// message and the event's own time, repeated here so the expectations below do
// not agree with a decoder that drifts from the recording.
const (
	messageEditCapture      = "00015-envelope.json"
	messageEditCapturedText = "[hataori test] reply edited"
	messageEditPreviousText = "[hataori test] reply"
	messageEditEventTS      = "1000000135.005100"
)

// messageEditDecoder is decodeMessageEditWire's shape, so the checks below can
// also run against deliberately broken decoders (the negative controls).
type messageEditDecoder func(messageAddressWireInput, []byte) (messageEditObservation, error)

// messageEditExpect reports whether dec yields exactly want.
func messageEditExpect(dec messageEditDecoder, in messageAddressWireInput, data []byte, want messageEditObservation) error {
	got, err := dec(in, data)
	if err != nil {
		return fmt.Errorf("refused: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		return fmt.Errorf("edit = %+v (root %+v); want %+v (root %+v)", got, got.Current.Address.Root, want, want.Current.Address.Root)
	}
	return nil
}

// messageEditRefusal reports whether dec yields zero facts and the wanted
// fixed, payload-free diagnostic.
func messageEditRefusal(dec messageEditDecoder, in messageAddressWireInput, data []byte, wantErr error) error {
	got, err := dec(in, data)
	if !reflect.DeepEqual(got, messageEditObservation{}) {
		return fmt.Errorf("edit = %+v after refusal; want zero facts", got)
	}
	if !errors.Is(err, wantErr) {
		return fmt.Errorf("error = %v; want %v", err, wantErr)
	}
	for _, private := range []string{"hataori test", "synthetic-secret", "conflicting-channel", "1000000", "T0000000", "C0000000", "U0000000", "B0000000", "A0000000"} {
		if strings.Contains(err.Error(), private) {
			return fmt.Errorf("diagnostic leaks %q", private)
		}
	}
	return nil
}

// messageEditCapturedWant is the unchanged capture's edit: the reply's own
// identity and exact root, the nested message's text and its person author.
func messageEditCapturedWant() messageEditObservation {
	return messageEditObservation{
		Current: messageContentFacts{
			Address: messageAddressFacts{Workspace: messageAddressWorkspace, Channel: messageAddressCapturedChannel,
				ID: messageAddressReplyTS, Root: messageAddressCapturedRoot(messageAddressWorkspace, messageAddressCapturedChannel),
				Kind: inboundEdit, ChannelType: "group"},
			Text: messageEditCapturedText,
		},
		Author: messageAuthorFields{User: authorPresent(authorFieldsPerson)},
	}
}

func messageEditNested(ev map[string]any) map[string]any { return messageAddressObject(ev, "message") }
func messageEditPrevious(ev map[string]any) map[string]any {
	return messageAddressObject(ev, "previous_message")
}

// messageEditOwnBotFields are the own Web API bot's captured author fields.
func messageEditOwnBotFields() map[string]any {
	return map[string]any{
		"user": authorFieldsBotUser, "bot_id": authorFieldsBotID, "app_id": authorFieldsAppID,
		"bot_profile": map[string]any{"id": authorFieldsBotID, "app_id": authorFieldsAppID},
	}
}

type messageEditExpectCase struct {
	name  string
	event func(t *testing.T) []byte
	want  func() messageEditObservation
}

// messageEditExpectCases are the accepted inputs: the unchanged capture and
// synthetic mutations of it, each labelled as such.
func messageEditExpectCases() []messageEditExpectCase {
	mutate := func(change func(ev map[string]any)) func(t *testing.T) []byte {
		return func(t *testing.T) []byte {
			_, event := messageAddressEnvelope(t, messageEditCapture)
			return messageAddressMutate(t, event, change)
		}
	}
	return []messageEditExpectCase{
		{"captured edit uses nested message", func(t *testing.T) []byte {
			_, event := messageAddressEnvelope(t, messageEditCapture)
			return event
		}, messageEditCapturedWant},

		// Synthetic: the previous message was written by another author. The
		// recording has the same person on both, so only this mutation tells
		// the nested author apart from the previous one.
		{"synthetic previous bot author is not borrowed", mutate(func(ev map[string]any) {
			prev := messageEditPrevious(ev)
			for k, v := range messageEditOwnBotFields() {
				prev[k] = v
			}
			prev["subtype"] = "bot_message"
		}), messageEditCapturedWant},

		// Synthetic: the nested message has no user of its own. The previous
		// message's user must not fill it in.
		{"synthetic missing current user stays absent", mutate(func(ev map[string]any) {
			delete(messageEditNested(ev), "user")
		}), func() messageEditObservation {
			w := messageEditCapturedWant()
			w.Author = messageAuthorFields{}
			return w
		}},

		// Synthetic: bot fields on the nested message are observed as they
		// are, while the previous message keeps the person's.
		{"synthetic current bot author is observed", mutate(func(ev map[string]any) {
			for k, v := range messageEditOwnBotFields() {
				messageEditNested(ev)[k] = v
			}
		}), func() messageEditObservation {
			w := messageEditCapturedWant()
			w.Author = messageObservationOwnBotAuthor()
			return w
		}},

		// Synthetic: text and author fields on the outer event cannot stand in
		// for the nested message.
		{"synthetic outer event fields are not read", mutate(func(ev map[string]any) {
			ev["text"], ev["user"], ev["bot_id"] = "synthetic-secret outer", authorFieldsBotUser, authorFieldsBotID
		}), messageEditCapturedWant},

		// Synthetic: entities are decoded exactly once, markup is not resolved,
		// and the timestamps are the exact wire strings.
		{"synthetic text decoded once with exact timestamps", mutate(func(ev map[string]any) {
			const id, rootID = "1000000109.1000590000001", "01000000000.5277290"
			for _, obj := range []map[string]any{messageEditNested(ev), messageEditPrevious(ev)} {
				obj["ts"], obj["thread_ts"] = id, rootID
			}
			messageEditNested(ev)["text"] = "&amp;lt; &lt;@U0000000023&gt; <https://example.invalid/a|label &amp; text>"
		}), func() messageEditObservation {
			w := messageEditCapturedWant()
			w.Current.Address.ID = "1000000109.1000590000001"
			w.Current.Address.Root = &inboundThreadRoot{Workspace: messageAddressWorkspace, Channel: messageAddressCapturedChannel, ID: "01000000000.5277290"}
			w.Current.Text = "&lt; <@U0000000023> <https://example.invalid/a|label &amp; text>"
			return w
		}},

		// Synthetic: an edited broadcast whose nested message embeds its root.
		// The root's text and author are not included.
		{"synthetic embedded root supplies nothing", mutate(func(ev map[string]any) {
			nested := messageEditNested(ev)
			nested["subtype"] = "thread_broadcast"
			root := messageEditOwnBotFields()
			root["ts"], root["thread_ts"], root["text"] = messageAddressRootTS, messageAddressRootTS, "synthetic-secret root"
			nested["root"] = root
		}), func() messageEditObservation {
			w := messageEditCapturedWant()
			w.Author.Subtype = authorPresent("thread_broadcast")
			return w
		}},

		// Synthetic: an empty current text is a present, valid string.
		{"synthetic empty current text", mutate(func(ev map[string]any) {
			messageEditNested(ev)["text"] = ""
		}), func() messageEditObservation {
			w := messageEditCapturedWant()
			w.Current.Text = ""
			return w
		}},
	}
}

func TestMessageEditWireAccepted(t *testing.T) {
	for _, tc := range messageEditExpectCases() {
		t.Run(tc.name, func(t *testing.T) {
			event := tc.event(t)
			want := tc.want()
			for _, channel := range []string{"", messageAddressCapturedChannel} {
				in := messageAddressWireInput{Workspace: messageAddressWorkspace, Channel: channel}
				if err := messageEditExpect(decodeMessageEditWire, in, event, want); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// The recording itself tells the edit apart from its previous message and from
// the event's own time; without that the negative controls would prove nothing.
func TestMessageEditWireCaptureDistinguishesSources(t *testing.T) {
	workspace, event := messageAddressEnvelope(t, messageEditCapture)
	if workspace != messageAddressWorkspace {
		t.Fatal("capture workspace changed")
	}
	var ev struct {
		Subtype string `json:"subtype"`
		TS      string `json:"ts"`
		Message struct {
			TS   string `json:"ts"`
			Text string `json:"text"`
		} `json:"message"`
		Previous struct {
			TS   string `json:"ts"`
			Text string `json:"text"`
		} `json:"previous_message"`
	}
	if err := json.Unmarshal(event, &ev); err != nil {
		t.Fatal(err)
	}
	if ev.Subtype != "message_changed" || ev.TS != messageEditEventTS || ev.Message.TS != messageAddressReplyTS ||
		ev.Previous.TS != messageAddressReplyTS || ev.Message.Text != messageEditCapturedText || ev.Previous.Text != messageEditPreviousText {
		t.Fatalf("capture changed: %+v", ev)
	}
}

type messageEditRefusalCase struct {
	name    string
	change  func(ev map[string]any)
	raw     func(event string) string
	in      *messageAddressWireInput
	wantErr error
}

// Every case is a synthetic mutation of the unchanged capture, which is
// accepted first. Raw cases insert one field into the compact JSON.
func messageEditRefusalCases() []messageEditRefusalCase {
	nested := func(change func(m map[string]any)) func(ev map[string]any) {
		return func(ev map[string]any) { change(messageEditNested(ev)) }
	}
	previous := func(change func(m map[string]any)) func(ev map[string]any) {
		return func(ev map[string]any) { change(messageEditPrevious(ev)) }
	}
	set := func(key string, v any) func(m map[string]any) { return func(m map[string]any) { m[key] = v } }
	addAt := func(at, field string) func(event string) string {
		return func(event string) string { return strings.Replace(event, at, at+field+",", 1) }
	}
	add := func(field string) func(event string) string { return addAt("{", field) }
	addNested := func(field string) func(event string) string { return addAt(`"message":{`, field) }
	addPrevious := func(field string) func(event string) string { return addAt(`"previous_message":{`, field) }
	withRoot := nested(func(m map[string]any) {
		m["subtype"] = "thread_broadcast"
		m["root"] = map[string]any{"ts": messageAddressRootTS, "text": "synthetic-secret root"}
	})
	return []messageEditRefusalCase{
		// Contradictory previous and current identity.
		{name: "previous names another message", change: previous(set("ts", "1000000001.000000")), wantErr: errMessageAddressIdentity},
		{name: "previous ambiguous spelling", change: previous(set("ts", messageAddressReplyTS+"0")), wantErr: errMessageAddressIdentity},
		{name: "previous in another thread", change: previous(set("thread_ts", "1000000001.000000")), wantErr: errMessageAddressIdentity},
		{name: "previous outside the thread", change: previous(func(m map[string]any) { delete(m, "thread_ts") }), wantErr: errMessageAddressIdentity},
		{name: "previous in another channel", change: previous(set("channel", "conflicting-channel")), wantErr: errMessageAddressIdentity},
		{name: "previous without ts", change: previous(func(m map[string]any) { delete(m, "ts") }), wantErr: errMessageAddressIdentity},
		{name: "current in another channel", change: nested(set("channel", "conflicting-channel")), wantErr: errMessageAddressIdentity},
		{name: "embedded root names another thread", change: func(ev map[string]any) {
			withRoot(ev)
			messageAddressObject(messageEditNested(ev), "root")["ts"] = "1000000001.000000"
		}, wantErr: errMessageAddressIdentity},

		// Missing or malformed current content.
		{name: "missing current message", change: func(ev map[string]any) { delete(ev, "message") }, wantErr: errMessageAddressIdentity},
		{name: "null current message", change: set("message", nil), wantErr: errMessageEditMalformed},
		{name: "string current message", change: set("message", "synthetic-secret"), wantErr: errMessageEditMalformed},
		{name: "missing current text", change: nested(func(m map[string]any) { delete(m, "text") }), wantErr: errMessageEditMalformed},
		{name: "null current text", change: nested(set("text", nil)), wantErr: errMessageEditMalformed},
		{name: "numeric current text", change: nested(set("text", 1)), wantErr: errMessageEditMalformed},
		{name: "object current text", change: nested(set("text", map[string]any{})), wantErr: errMessageEditMalformed},
		{name: "missing current ts", change: nested(func(m map[string]any) { delete(m, "ts") }), wantErr: errMessageAddressIdentity},
		{name: "numeric current ts", change: nested(set("ts", 1000000109.100059)), wantErr: errMessageAddressMalformed},
		{name: "null previous message", change: set("previous_message", nil), wantErr: errMessageEditMalformed},

		// Malformed or conflicting current author fields.
		{name: "current user null", change: nested(set("user", nil)), wantErr: errAuthorFieldsMalformed},
		{name: "current user empty", change: nested(set("user", "")), wantErr: errAuthorFieldsMalformed},
		{name: "current app_id number", change: nested(set("app_id", 1)), wantErr: errAuthorFieldsMalformed},
		{name: "current profile id conflict", change: nested(func(m map[string]any) {
			for k, v := range messageEditOwnBotFields() {
				m[k] = v
			}
			messageAddressObject(m, "bot_profile")["id"] = authorFieldsOtherHook
		}), wantErr: errAuthorFieldsConflict},

		// Unsupported shapes.
		{name: "no type", change: func(ev map[string]any) { delete(ev, "type") }, wantErr: errMessageEditUnsupported},
		{name: "other type", change: set("type", "reaction_added"), wantErr: errMessageEditUnsupported},
		{name: "no subtype", change: func(ev map[string]any) { delete(ev, "subtype") }, wantErr: errMessageEditUnsupported},
		{name: "null subtype", change: set("subtype", nil), wantErr: errMessageEditMalformed},
		{name: "delete subtype", change: set("subtype", "message_deleted"), wantErr: errMessageEditUnsupported},
		{name: "broadcast subtype", change: set("subtype", "thread_broadcast"), wantErr: errMessageEditUnsupported},
		{name: "current bot subtype", change: nested(set("subtype", "bot_message")), wantErr: errMessageAddressUnsupported},
		{name: "current other type", change: nested(set("type", "reaction_added")), wantErr: errMessageEditUnsupported},
		{name: "current nested edit", change: nested(set("message", map[string]any{"text": "synthetic-secret"})), wantErr: errMessageAddressUnsupported},
		{name: "current previous message", change: nested(set("previous_message", map[string]any{"text": "synthetic-secret"})), wantErr: errMessageAddressUnsupported},
		{name: "deleted ts", change: set("deleted_ts", messageAddressReplyTS), wantErr: errMessageAddressIdentity},
		{name: "malformed event time", change: set("ts", "later"), wantErr: errMessageAddressMalformed},
		{name: "no workspace", in: &messageAddressWireInput{}, wantErr: errMessageAddressInput},
		{name: "channel conflict", in: &messageAddressWireInput{Workspace: messageAddressWorkspace, Channel: "conflicting-channel"}, wantErr: errMessageAddressInput},

		// Duplicate and case-aliased read fields.
		{name: "duplicate current message", raw: add(`"message":{"ts":"1000000001.000000","text":"synthetic-secret"}`), wantErr: errMessageEditMalformed},
		{name: "case alias current message", raw: add(`"Message":{"ts":"1000000001.000000","text":"synthetic-secret"}`), wantErr: errMessageEditMalformed},
		{name: "case alias previous message", raw: add(`"Previous_Message":{"ts":"1000000001.000000"}`), wantErr: errMessageEditMalformed},
		{name: "case alias subtype", raw: add(`"SubType":"message_deleted"`), wantErr: errMessageEditMalformed},
		{name: "case alias event ts", raw: add(`"TS":"1000000001.000000"`), wantErr: errMessageEditMalformed},
		{name: "duplicate current text", raw: addNested(`"text":"synthetic-secret"`), wantErr: errMessageEditMalformed},
		{name: "case alias current text", raw: addNested(`"Text":"synthetic-secret"`), wantErr: errMessageEditMalformed},
		{name: "duplicate current ts", raw: addNested(`"ts":"1000000001.000000"`), wantErr: errMessageEditMalformed},
		{name: "case alias current ts", raw: addNested(`"Ts":"1000000001.000000"`), wantErr: errMessageEditMalformed},
		{name: "case alias current thread", raw: addNested(`"THREAD_TS":"1000000001.000000"`), wantErr: errMessageEditMalformed},
		{name: "duplicate current user", raw: addNested(`"user":"U0000000099"`), wantErr: errMessageEditMalformed},
		{name: "case alias current user", raw: addNested(`"User":"U0000000099"`), wantErr: errMessageEditMalformed},
		{name: "case alias current bot_id", raw: addNested(`"Bot_ID":"B0000000099"`), wantErr: errMessageEditMalformed},
		{name: "case alias current bot_profile", raw: addNested(`"BOT_PROFILE":{}`), wantErr: errMessageEditMalformed},
		{name: "duplicate previous ts", raw: addPrevious(`"ts":"1000000001.000000"`), wantErr: errMessageEditMalformed},
		{name: "case alias previous thread", raw: addPrevious(`"Thread_Ts":"1000000001.000000"`), wantErr: errMessageEditMalformed},
		{name: "case alias embedded root ts", change: withRoot, raw: addAt(`"root":{`, `"TS":"1000000001.000000"`), wantErr: errMessageEditMalformed},
		{name: "truncated", raw: func(event string) string { return event[:len(event)/2] }, wantErr: errMessageEditMalformed},
		{name: "trailing value", raw: func(event string) string { return event + " {}" }, wantErr: errMessageEditMalformed},
		{name: "array", raw: func(string) string { return "[]" }, wantErr: errMessageEditMalformed},
	}
}

func messageEditRefusalInput(t *testing.T, tc messageEditRefusalCase) (messageAddressWireInput, []byte) {
	t.Helper()
	workspace, event := messageAddressEnvelope(t, messageEditCapture)
	in := messageAddressWireInput{Workspace: workspace}
	if err := messageEditExpect(decodeMessageEditWire, in, event, messageEditCapturedWant()); err != nil {
		t.Fatalf("unchanged capture: %v", err)
	}
	if tc.change != nil {
		event = messageAddressMutate(t, event, tc.change)
	}
	if tc.raw != nil {
		compact := string(messageAddressMutate(t, event, func(map[string]any) {}))
		event = []byte(tc.raw(compact))
		if string(event) == compact {
			t.Fatal("control: corruption changed nothing")
		}
	}
	if tc.in != nil {
		in = *tc.in
	}
	return in, event
}

func TestMessageEditWireRefusals(t *testing.T) {
	for _, tc := range messageEditRefusalCases() {
		t.Run(tc.name, func(t *testing.T) {
			in, data := messageEditRefusalInput(t, tc)
			if err := messageEditRefusal(decodeMessageEditWire, in, data, tc.wantErr); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Ordinary messages, replies, broadcasts, deletes and webhook posts are not
// edits: the edit reader refuses every other captured shape.
func TestMessageEditWireCapturedOtherShapesRefused(t *testing.T) {
	for _, file := range []string{"00009-envelope.json", "00012-envelope.json", "00018-envelope.json", "00023-envelope.json", "00028-envelope.json", "00040-envelope.json", "00048-envelope.json"} {
		t.Run(file, func(t *testing.T) {
			workspace, event := messageAddressEnvelope(t, file)
			if err := messageEditRefusal(decodeMessageEditWire, messageAddressWireInput{Workspace: workspace}, event, errMessageEditUnsupported); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The checks above must reject decoders that take the edit's text or author
// from previous_message, or its identity from the event's own time. Each
// broken decoder wraps the production one and must fail the named check.
func TestMessageEditWireNegativeControls(t *testing.T) {
	previousRaw := func(data []byte) json.RawMessage {
		var ev struct {
			Previous json.RawMessage `json:"previous_message"`
		}
		_ = json.Unmarshal(data, &ev)
		return ev.Previous
	}
	type control struct {
		mustFail string
		dec      messageEditDecoder
	}
	controls := map[string]control{
		"text from previous_message": {"captured edit uses nested message", func(in messageAddressWireInput, data []byte) (messageEditObservation, error) {
			got, err := decodeMessageEditWire(in, data)
			var prev struct {
				Text string `json:"text"`
			}
			if err == nil && json.Unmarshal(previousRaw(data), &prev) == nil {
				got.Current.Text = decodeInboundText(prev.Text)
			}
			return got, err
		}},
		"author from previous_message": {"synthetic previous bot author is not borrowed", func(in messageAddressWireInput, data []byte) (messageEditObservation, error) {
			got, err := decodeMessageEditWire(in, data)
			if err == nil {
				if author, aerr := decodeMessageAuthorFields(previousRaw(data)); aerr == nil {
					got.Author = author
				}
			}
			return got, err
		}},
		"absent author filled from previous_message": {"synthetic missing current user stays absent", func(in messageAddressWireInput, data []byte) (messageEditObservation, error) {
			got, err := decodeMessageEditWire(in, data)
			if err == nil && !got.Author.User.Present {
				if author, aerr := decodeMessageAuthorFields(previousRaw(data)); aerr == nil {
					got.Author.User = author.User
				}
			}
			return got, err
		}},
		"identity from event ts": {"captured edit uses nested message", func(in messageAddressWireInput, data []byte) (messageEditObservation, error) {
			got, err := decodeMessageEditWire(in, data)
			var ev struct {
				TS string `json:"ts"`
			}
			if err == nil && json.Unmarshal(data, &ev) == nil {
				got.Current.Address.ID = ev.TS
			}
			return got, err
		}},
		"text decoded twice": {"synthetic text decoded once with exact timestamps", func(in messageAddressWireInput, data []byte) (messageEditObservation, error) {
			got, err := decodeMessageEditWire(in, data)
			got.Current.Text = decodeInboundText(got.Current.Text)
			return got, err
		}},
		"embedded root text included": {"synthetic embedded root supplies nothing", func(in messageAddressWireInput, data []byte) (messageEditObservation, error) {
			got, err := decodeMessageEditWire(in, data)
			var ev struct {
				Message struct {
					Root *struct {
						Text string `json:"text"`
					} `json:"root"`
				} `json:"message"`
			}
			if err == nil && json.Unmarshal(data, &ev) == nil && ev.Message.Root != nil {
				got.Current.Text += "\n" + decodeInboundText(ev.Message.Root.Text)
			}
			return got, err
		}},
		"partial facts after refusal": {"current user null", func(in messageAddressWireInput, data []byte) (messageEditObservation, error) {
			got, err := decodeMessageEditWire(in, data)
			if err != nil {
				got.Current.Address, _ = decodeMessageAddressWire(in, data)
			}
			return got, err
		}},
	}
	for name, c := range controls {
		t.Run(name, func(t *testing.T) {
			found := false
			for _, tc := range messageEditExpectCases() {
				if tc.name != c.mustFail {
					continue
				}
				found = true
				event := tc.event(t)
				in := messageAddressWireInput{Workspace: messageAddressWorkspace}
				if messageEditExpect(decodeMessageEditWire, in, event, tc.want()) != nil {
					t.Fatal("control: production decoder fails the check")
				}
				if messageEditExpect(c.dec, in, event, tc.want()) == nil {
					t.Fatalf("check %q accepts this broken decoder", tc.name)
				}
			}
			for _, tc := range messageEditRefusalCases() {
				if tc.name != c.mustFail {
					continue
				}
				found = true
				in, data := messageEditRefusalInput(t, tc)
				if messageEditRefusal(decodeMessageEditWire, in, data, tc.wantErr) != nil {
					t.Fatal("control: production decoder fails the check")
				}
				if messageEditRefusal(c.dec, in, data, tc.wantErr) == nil {
					t.Fatalf("check %q accepts this broken decoder", tc.name)
				}
			}
			if !found {
				t.Fatalf("no check named %q", c.mustFail)
			}
		})
	}
}

// The edit is evidence only: it holds the decoders' facts and no author
// verdict, permission, call or delivery status. It cannot be converted into a
// new message's observation, the verified author provenance or an inbound
// surface message, and it has no methods that could act on it.
func TestMessageEditWireGrantsNothing(t *testing.T) {
	typ := reflect.TypeOf(messageEditObservation{})
	want := map[string]reflect.Type{
		"Current": reflect.TypeOf(messageContentFacts{}),
		"Author":  reflect.TypeOf(messageAuthorFields{}),
	}
	if typ.NumField() != len(want) {
		t.Fatalf("edit has %d fields; want only %v", typ.NumField(), want)
	}
	for i := range typ.NumField() {
		f := typ.Field(i)
		if want[f.Name] != f.Type {
			t.Fatalf("field %s %v is not observed content or author fields", f.Name, f.Type)
		}
	}
	for _, other := range []reflect.Type{
		reflect.TypeOf(messageObservation{}),
		reflect.TypeOf(inboundAuthorProvenance{}),
		reflect.TypeOf(surface.Inbound{}),
	} {
		if typ.ConvertibleTo(other) {
			t.Fatalf("edit converts to %v", other)
		}
	}
	if typ.NumMethod() != 0 || reflect.PointerTo(typ).NumMethod() != 0 {
		t.Fatal("edit has methods")
	}
	fn := reflect.TypeOf(decodeMessageEditWire)
	if fn.NumOut() != 2 || fn.Out(0) != typ || fn.Out(1) != reflect.TypeOf((*error)(nil)).Elem() {
		t.Fatalf("edit decoder signature %v", fn)
	}
}
