package slack

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// messageObserver is observeMessageWire's shape, so the checks below can also
// run against deliberately broken observers (the negative controls).
type messageObserver func(messageAddressWireInput, []byte) ([]messageObservation, error)

// messageObservationExpect reports whether obs yields exactly one observation
// equal to want.
func messageObservationExpect(obs messageObserver, in messageAddressWireInput, data []byte, want messageObservation) error {
	got, err := obs(in, data)
	if err != nil {
		return fmt.Errorf("refused: %v", err)
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		return fmt.Errorf("observations = %+v; want one %+v", got, want)
	}
	return nil
}

// messageObservationRefusal reports whether obs yields no observation and the
// wanted fixed, payload-free diagnostic.
func messageObservationRefusal(obs messageObserver, in messageAddressWireInput, data []byte, wantErr error) error {
	got, err := obs(in, data)
	if len(got) != 0 {
		return fmt.Errorf("observations = %+v after refusal; want none", got)
	}
	if !errors.Is(err, wantErr) {
		return fmt.Errorf("error = %v; want %v", err, wantErr)
	}
	for _, private := range []string{"hataori test", "synthetic-secret", "conflicting-channel", "1000000", "T0000000", "C0000000", "D0000000", "U0000000", "B0000000", "A0000000"} {
		if strings.Contains(err.Error(), private) {
			return fmt.Errorf("diagnostic leaks %q", private)
		}
	}
	return nil
}

// messageObservationRoot returns the root object embedded in a captured
// broadcast, exactly as recorded.
func messageObservationRoot(t *testing.T, event []byte) []byte {
	t.Helper()
	var broadcast struct {
		Root json.RawMessage `json:"root"`
	}
	if err := json.Unmarshal(event, &broadcast); err != nil || len(broadcast.Root) == 0 {
		t.Fatalf("missing captured root: %v", err)
	}
	return broadcast.Root
}

// The own Web API bot's captured author fields, which the broadcast's embedded
// root also carries.
func messageObservationOwnBotAuthor() messageAuthorFields {
	return messageAuthorFields{
		User:            authorPresent(authorFieldsBotUser),
		BotID:           authorPresent(authorFieldsBotID),
		AppID:           authorPresent(authorFieldsAppID),
		BotProfile:      true,
		BotProfileID:    authorPresent(authorFieldsBotID),
		BotProfileAppID: authorPresent(authorFieldsAppID),
	}
}

func messageObservationPerson() messageAuthorFields {
	return messageAuthorFields{User: authorPresent(authorFieldsPerson)}
}

type messageObservationCase struct {
	name, file string
	want       messageObservation
}

func messageObservationCapturedCases() []messageObservationCase {
	root := messageAddressCapturedRoot(messageAddressWorkspace, messageAddressCapturedChannel)
	address := func(a messageAddressFacts) messageAddressFacts {
		a.Workspace = messageAddressWorkspace
		return a
	}
	return []messageObservationCase{
		{"person channel message", "00009-envelope.json", messageObservation{
			Content: messageContentFacts{Text: inboundTextCapturedDecoded, Address: address(messageAddressFacts{
				Channel: messageAddressCapturedChannel, ID: "1000000070.324339", Kind: inboundChannelPost, ChannelType: "group"})},
			Author: messageObservationPerson(),
		}},
		{"person reply keeps exact root", "00012-envelope.json", messageObservation{
			Content: messageContentFacts{Text: "[hataori test] reply", Address: address(messageAddressFacts{
				Channel: messageAddressCapturedChannel, ID: messageAddressReplyTS, Root: root, Kind: inboundReply, ChannelType: "group"})},
			Author: messageObservationPerson(),
		}},
		// The embedded root is the own bot's post with user, bot_id, app_id
		// and bot_profile; none of it reaches the broadcast's observation.
		{"person broadcast uses its own text and author", "00023-envelope.json", messageObservation{
			Content: messageContentFacts{Text: "[hataori test] broadcast", Address: address(messageAddressFacts{
				Channel: messageAddressCapturedChannel, ID: "1000000180.267269", Root: root, Kind: inboundReplyBroadcast, ChannelType: "group"})},
			Author: messageAuthorFields{Subtype: authorPresent("thread_broadcast"), User: authorPresent(authorFieldsPerson)},
		}},
		{"person direct message", "00028-envelope.json", messageObservation{
			Content: messageContentFacts{Text: "[hataori test] DM", Address: address(messageAddressFacts{
				Channel: "D0000000007", ID: "1000000206.369789", Kind: inboundChannelPost, ChannelType: "im", Direct: true})},
			Author: messageObservationPerson(),
		}},
		// A Web API post has no subtype, so it is observed with its bot
		// fields as they are; classifying it is left to admission.
		{"own Web API bot channel message", authorFieldsWebAPIRoot, messageObservation{
			Content: messageContentFacts{Text: "[hataori test] operator scenario root; use its thread", Address: address(messageAddressFacts{
				Channel: messageAddressCapturedChannel, ID: messageAddressRootTS, Kind: inboundChannelPost, ChannelType: "group"})},
			Author: messageObservationOwnBotAuthor(),
		}},
	}
}

func TestMessageObservationCaptured(t *testing.T) {
	for _, tc := range messageObservationCapturedCases() {
		t.Run(tc.name, func(t *testing.T) {
			workspace, event := messageAddressEnvelope(t, tc.file)
			if workspace != messageAddressWorkspace {
				t.Fatal("capture workspace changed")
			}
			for _, channel := range []string{"", tc.want.Content.Address.Channel} {
				in := messageAddressWireInput{Workspace: workspace, Channel: channel}
				if err := messageObservationExpect(observeMessageWire, in, event, tc.want); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// The broadcast's recorded root has thread_ts == ts: observed on its own it is
// a channel message, with its own text and the own bot's author fields.
func TestMessageObservationCapturedParentIsChannelMessage(t *testing.T) {
	workspace, event := messageAddressEnvelope(t, "00023-envelope.json")
	parent := messageObservationRoot(t, event)
	var ids struct {
		TS       string `json:"ts"`
		ThreadTS string `json:"thread_ts"`
	}
	if err := json.Unmarshal(parent, &ids); err != nil || ids.TS != messageAddressRootTS || ids.ThreadTS != ids.TS {
		t.Fatalf("captured parent is not its own thread: %+v, %v", ids, err)
	}
	want := messageObservation{
		Content: messageContentFacts{Text: "[hataori test] operator scenario root; use its thread", Address: messageAddressFacts{
			Workspace: messageAddressWorkspace, Channel: messageAddressCapturedChannel, ID: messageAddressRootTS, Kind: inboundChannelPost}},
		Author: messageObservationOwnBotAuthor(),
	}
	in := messageAddressWireInput{Workspace: workspace, Channel: messageAddressCapturedChannel}
	if err := messageObservationExpect(observeMessageWire, in, parent, want); err != nil {
		t.Fatal(err)
	}
}

// These are fixture mutations of captured events, not additional recordings.
func TestMessageObservationNestedObjectsSupplyNothing(t *testing.T) {
	workspace, broadcast := messageAddressEnvelope(t, "00023-envelope.json")
	in := messageAddressWireInput{Workspace: workspace}
	want := messageObservationCapturedCases()[2].want

	t.Run("broadcast without its own user", func(t *testing.T) {
		data := messageAddressMutate(t, broadcast, func(ev map[string]any) { delete(ev, "user") })
		w := want
		w.Author.User = authorWireField{}
		if err := messageObservationExpect(observeMessageWire, in, data, w); err != nil {
			t.Fatal(err)
		}
	})
	for _, tc := range []struct {
		name    string
		change  func(ev map[string]any)
		wantErr error
	}{
		{"broadcast without its own text", func(ev map[string]any) { delete(ev, "text") }, errMessageContentMalformed},
		{"previous message author and body", func(ev map[string]any) {
			ev["previous_message"] = map[string]any{"user": authorFieldsBotUser, "text": "synthetic-secret"}
		}, errMessageAddressUnsupported},
		{"nested message author and body", func(ev map[string]any) {
			ev["message"] = map[string]any{"user": authorFieldsBotUser, "text": "synthetic-secret"}
		}, errMessageAddressUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := messageAddressMutate(t, broadcast, tc.change)
			if _, err := decodeMessageAuthorFields(data); err != nil {
				t.Fatalf("control: author fields refused: %v", err)
			}
			if err := messageObservationRefusal(observeMessageWire, in, data, tc.wantErr); err != nil {
				t.Fatal(err)
			}
		})
	}

	// An app_id that is absent on the object stays unknown, even when an
	// embedded root or the bot_profile could be read as naming one.
	t.Run("unknown app identity stays unknown", func(t *testing.T) {
		_, own := messageAddressEnvelope(t, authorFieldsWebAPIRoot)
		data := messageAddressMutate(t, own, func(ev map[string]any) {
			delete(ev, "app_id")
			delete(messageAddressObject(ev, "bot_profile"), "app_id")
		})
		w := messageObservationCapturedCases()[4].want
		w.Author.AppID, w.Author.BotProfileAppID = authorWireField{}, authorWireField{}
		if err := messageObservationExpect(observeMessageWire, in, data, w); err != nil {
			t.Fatal(err)
		}
		if err := messageObservationExpect(observeMessageWire, in, broadcast, want); err != nil || want.Author.AppID.Present {
			t.Fatalf("broadcast gained an app identity: %v", err)
		}
	})
}

// Fixture mutation: text is the content decoder's single decoding, and the
// opaque timestamps and IDs are the exact wire strings.
func TestMessageObservationTextDecodedOnceAndIDsUnchanged(t *testing.T) {
	workspace, event := messageAddressEnvelope(t, "00012-envelope.json")
	const id, rootID = "1000000109.1000590000001", "01000000000.5277290"
	data := messageAddressMutate(t, event, func(ev map[string]any) {
		ev["text"] = "&amp;lt; &lt;@U0000000023&gt;"
		ev["ts"], ev["thread_ts"] = id, rootID
	})
	want := messageObservation{
		Content: messageContentFacts{Text: "&lt; <@U0000000023>", Address: messageAddressFacts{
			Workspace: workspace, Channel: messageAddressCapturedChannel, ID: id,
			Root: &inboundThreadRoot{Workspace: workspace, Channel: messageAddressCapturedChannel, ID: rootID},
			Kind: inboundReply, ChannelType: "group"}},
		Author: messageObservationPerson(),
	}
	if err := messageObservationExpect(observeMessageWire, messageAddressWireInput{Workspace: workspace}, data, want); err != nil {
		t.Fatal(err)
	}
}

type messageObservationRefusalCase struct {
	name, file string
	change     func(ev map[string]any)
	raw        func(event string) string
	in         *messageAddressWireInput
	// contentValid marks author-only corruptions: the content decoder alone
	// still accepts the object, so refusing it proves author data gates it.
	contentValid bool
	wantErr      error
}

func messageObservationRefusalCases() []messageObservationRefusalCase {
	set := func(key string, v any) func(ev map[string]any) { return func(ev map[string]any) { ev[key] = v } }
	setProfile := func(key string, v any) func(ev map[string]any) {
		return func(ev map[string]any) { messageAddressObject(ev, "bot_profile")[key] = v }
	}
	add := func(field string) func(event string) string {
		return func(event string) string { return strings.Replace(event, `{`, `{`+field+`,`, 1) }
	}
	addProfile := func(field string) func(event string) string {
		return func(event string) string {
			return strings.Replace(event, `"bot_profile":{`, `"bot_profile":{`+field+`,`, 1)
		}
	}
	return []messageObservationRefusalCase{
		// Author data refused while the content is otherwise valid.
		{name: "user null", change: set("user", nil), contentValid: true, wantErr: errAuthorFieldsMalformed},
		{name: "user number", change: set("user", 23), contentValid: true, wantErr: errAuthorFieldsMalformed},
		{name: "user empty", change: set("user", ""), contentValid: true, wantErr: errAuthorFieldsMalformed},
		{name: "app_id null", change: set("app_id", nil), contentValid: true, wantErr: errAuthorFieldsMalformed},
		{name: "bot_profile string", change: set("bot_profile", authorFieldsBotID), contentValid: true, wantErr: errAuthorFieldsMalformed},
		{name: "broadcast user array", file: "00023-envelope.json", change: set("user", []any{authorFieldsPerson}), contentValid: true, wantErr: errAuthorFieldsMalformed},
		{name: "profile id conflict", file: authorFieldsWebAPIRoot, change: setProfile("id", authorFieldsOtherHook), contentValid: true, wantErr: errAuthorFieldsConflict},
		{name: "profile app_id conflict", file: authorFieldsWebAPIRoot, change: setProfile("app_id", "A0000000002"), contentValid: true, wantErr: errAuthorFieldsConflict},
		{name: "profile without bot_id", file: authorFieldsWebAPIRoot, change: func(ev map[string]any) { delete(ev, "bot_id") }, contentValid: true, wantErr: errAuthorFieldsConflict},
		{name: "case alias user", raw: add(`"User":"U0000000099"`), contentValid: true, wantErr: errAuthorFieldsMalformed},
		{name: "case alias bot_id", raw: add(`"BOT_ID":"B0000000099"`), contentValid: true, wantErr: errAuthorFieldsMalformed},
		{name: "case alias app_id", raw: add(`"App_Id":"A0000000099"`), contentValid: true, wantErr: errAuthorFieldsMalformed},
		{name: "case alias bot_profile", raw: add(`"Bot_Profile":{}`), contentValid: true, wantErr: errAuthorFieldsMalformed},
		{name: "case alias profile id", file: authorFieldsWebAPIRoot, raw: addProfile(`"ID":"B0000000099"`), contentValid: true, wantErr: errAuthorFieldsMalformed},
		{name: "case alias profile app_id", file: authorFieldsWebAPIRoot, raw: addProfile(`"APP_ID":"A0000000099"`), contentValid: true, wantErr: errAuthorFieldsMalformed},

		// Content refused; its author fields are not kept either.
		{name: "missing text", change: func(ev map[string]any) { delete(ev, "text") }, wantErr: errMessageContentMalformed},
		{name: "bot subtype", change: set("subtype", "bot_message"), wantErr: errMessageContentUnsupported},
		{name: "broadcast mismatched root", file: "00023-envelope.json", change: func(ev map[string]any) { messageAddressObject(ev, "root")["ts"] = "1000000001.000000" }, wantErr: errMessageAddressIdentity},
		{name: "no workspace", in: &messageAddressWireInput{}, wantErr: errMessageAddressInput},
		{name: "duplicate user", raw: add(`"user":"U0000000099"`), wantErr: errMessageContentMalformed},
	}
}

// Every refusal starts from an unchanged capture that is observed, and leaves
// no observation: neither the content nor the author fields survive.
func TestMessageObservationRefusals(t *testing.T) {
	for _, tc := range messageObservationRefusalCases() {
		t.Run(tc.name, func(t *testing.T) {
			in, data := messageObservationRefusalInput(t, tc)
			if _, err := decodeMessageContentWire(in, data); (err == nil) != tc.contentValid {
				t.Fatalf("control: content decoder error = %v; content valid = %v", err, tc.contentValid)
			}
			if err := messageObservationRefusal(observeMessageWire, in, data, tc.wantErr); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func messageObservationRefusalInput(t *testing.T, tc messageObservationRefusalCase) (messageAddressWireInput, []byte) {
	t.Helper()
	file := tc.file
	if file == "" {
		file = "00012-envelope.json"
	}
	workspace, event := messageAddressEnvelope(t, file)
	in := messageAddressWireInput{Workspace: workspace}
	if got, err := observeMessageWire(in, event); err != nil || len(got) != 1 {
		t.Fatalf("unchanged capture: %+v, %v", got, err)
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

// Captured edits, deletes and webhook posts are outside the supported shapes:
// their author fields decode, but no observation is made.
func TestMessageObservationCapturedUnsupportedShapes(t *testing.T) {
	for _, file := range []string{"00015-envelope.json", "00018-envelope.json", "00040-envelope.json", "00044-envelope.json", "00048-envelope.json"} {
		t.Run(file, func(t *testing.T) {
			workspace, event := messageAddressEnvelope(t, file)
			if _, err := decodeMessageAuthorFields(event); err != nil {
				t.Fatalf("control: author fields refused: %v", err)
			}
			if err := messageObservationRefusal(observeMessageWire, messageAddressWireInput{Workspace: workspace}, event, errMessageContentUnsupported); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// The checks above must reject observers that bind facts from another object
// or keep partial facts after a refusal. Each broken observer runs against the
// same captures and corruptions, and the check must fail for it.
func TestMessageObservationNegativeControls(t *testing.T) {
	embedded := func(data []byte) []byte {
		var ev struct {
			Root json.RawMessage `json:"root"`
		}
		if json.Unmarshal(data, &ev) != nil || len(ev.Root) == 0 {
			return data
		}
		return ev.Root
	}
	rootAuthor := func(in messageAddressWireInput, data []byte) ([]messageObservation, error) {
		content, err := decodeMessageContentWire(in, data)
		if err != nil {
			return nil, err
		}
		author, err := decodeMessageAuthorFields(embedded(data))
		if err != nil {
			return nil, err
		}
		return []messageObservation{{Content: content, Author: author}}, nil
	}
	rootBody := func(in messageAddressWireInput, data []byte) ([]messageObservation, error) {
		got, err := observeMessageWire(in, data)
		if err != nil {
			return nil, err
		}
		var root struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(embedded(data), &root) == nil {
			got[0].Content.Text = decodeInboundText(root.Text)
		}
		return got, nil
	}
	partial := func(in messageAddressWireInput, data []byte) ([]messageObservation, error) {
		content, err := decodeMessageContentWire(in, data)
		if err != nil {
			return nil, err
		}
		author, err := decodeMessageAuthorFields(data)
		if err != nil {
			return []messageObservation{{Content: content}}, err
		}
		return []messageObservation{{Content: content, Author: author}}, nil
	}
	contentOnly := func(in messageAddressWireInput, data []byte) ([]messageObservation, error) {
		content, err := decodeMessageContentWire(in, data)
		if err != nil {
			return nil, err
		}
		author, _ := decodeMessageAuthorFields(data)
		return []messageObservation{{Content: content, Author: author}}, nil
	}

	broadcast := messageObservationCapturedCases()[2]
	workspace, event := messageAddressEnvelope(t, broadcast.file)
	in := messageAddressWireInput{Workspace: workspace}
	if err := messageObservationExpect(observeMessageWire, in, event, broadcast.want); err != nil {
		t.Fatal(err)
	}
	for name, obs := range map[string]messageObserver{"embedded root author": rootAuthor, "embedded root body": rootBody} {
		t.Run(name, func(t *testing.T) {
			if messageObservationExpect(obs, in, event, broadcast.want) == nil {
				t.Fatal("broadcast check accepts facts from the embedded root")
			}
		})
	}

	for name, obs := range map[string]messageObserver{"partial facts after refusal": partial, "author refusal ignored": contentOnly} {
		t.Run(name, func(t *testing.T) {
			caught := 0
			for _, tc := range messageObservationRefusalCases() {
				if !tc.contentValid {
					continue
				}
				in, data := messageObservationRefusalInput(t, tc)
				if messageObservationRefusal(obs, in, data, tc.wantErr) != nil {
					caught++
				}
			}
			if caught == 0 {
				t.Fatal("refusal checks accept an observer that keeps content after an author refusal")
			}
		})
	}
}

// The observation is evidence only: it holds the two decoders' facts and no
// author verdict, permission or delivery status, and it cannot stand in for
// the verified inboundAuthorProvenance.
func TestMessageObservationGrantsNothing(t *testing.T) {
	typ := reflect.TypeOf(messageObservation{})
	want := map[string]reflect.Type{
		"Content": reflect.TypeOf(messageContentFacts{}),
		"Author":  reflect.TypeOf(messageAuthorFields{}),
	}
	if typ.NumField() != len(want) {
		t.Fatalf("observation has %d fields; want only %v", typ.NumField(), want)
	}
	for i := range typ.NumField() {
		f := typ.Field(i)
		if want[f.Name] != f.Type {
			t.Fatalf("field %s %v is not observed content or author fields", f.Name, f.Type)
		}
	}
	if typ.ConvertibleTo(reflect.TypeOf(inboundAuthorProvenance{})) {
		t.Fatal("observation converts to verified provenance")
	}
	fn := reflect.TypeOf(observeMessageWire)
	if fn.NumOut() != 2 || fn.Out(0) != reflect.TypeOf([]messageObservation(nil)) || fn.Out(1) != reflect.TypeOf((*error)(nil)).Elem() {
		t.Fatalf("observer signature %v", fn)
	}
}
