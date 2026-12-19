package slack

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestMessageContentWireCapturedMessages(t *testing.T) {
	root := messageAddressCapturedRoot(messageAddressWorkspace, messageAddressCapturedChannel)
	for _, tc := range []struct {
		name, file, text string
		address          messageAddressFacts
	}{
		{"URL entities symbols and code", "00009-envelope.json", inboundTextCapturedDecoded,
			messageAddressFacts{Channel: messageAddressCapturedChannel, ID: "1000000070.324339", Kind: inboundChannelPost, ChannelType: "group"}},
		{"exact reply root", "00012-envelope.json", "[hataori test] reply",
			messageAddressFacts{Channel: messageAddressCapturedChannel, ID: messageAddressReplyTS, Root: root, Kind: inboundReply, ChannelType: "group"}},
		{"broadcast uses own text and exact root", "00023-envelope.json", "[hataori test] broadcast",
			messageAddressFacts{Channel: messageAddressCapturedChannel, ID: "1000000180.267269", Root: root, Kind: inboundReplyBroadcast, ChannelType: "group"}},
		{"direct message", "00028-envelope.json", "[hataori test] DM",
			messageAddressFacts{Channel: "D0000000007", ID: "1000000206.369789", Kind: inboundChannelPost, ChannelType: "im", Direct: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			workspace, event := messageAddressEnvelope(t, tc.file)
			if workspace != messageAddressWorkspace {
				t.Fatal("capture workspace changed")
			}
			want := messageContentFacts{Address: tc.address, Text: tc.text}
			want.Address.Workspace = messageAddressWorkspace
			for _, channel := range []string{"", tc.address.Channel} {
				got, err := decodeMessageContentWire(messageAddressWireInput{Workspace: workspace, Channel: channel}, event)
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("content = %+v, %v; want %+v", got, err, want)
				}
			}
		})
	}
}

// The person-run broadcast includes a recorded parent with thread_ts == ts.
// It has bot fields but no subtype; accepting content proves nothing about its
// author. Channel context stands in for facts supplied outside this object.
func TestMessageContentWireCapturedParentIsChannelMessage(t *testing.T) {
	workspace, event := messageAddressEnvelope(t, "00023-envelope.json")
	var broadcast struct {
		Root json.RawMessage `json:"root"`
	}
	if err := json.Unmarshal(event, &broadcast); err != nil || len(broadcast.Root) == 0 {
		t.Fatalf("missing captured root: %v", err)
	}
	want := messageContentFacts{
		Address: messageAddressFacts{Workspace: messageAddressWorkspace, Channel: messageAddressCapturedChannel,
			ID: messageAddressRootTS, Kind: inboundChannelPost},
		Text: "[hataori test] operator scenario root; use its thread",
	}
	got, err := decodeMessageContentWire(messageAddressWireInput{Workspace: workspace, Channel: messageAddressCapturedChannel}, broadcast.Root)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("parent = %+v, %v; want %+v", got, err, want)
	}
}

// These are synthetic fixture mutations, not additional Slack recordings.
func TestMessageContentWireSyntheticTextAndExactTimestamps(t *testing.T) {
	workspace, event := messageAddressEnvelope(t, "00012-envelope.json")
	const id, rootID = "1000000109.1000590000001", "01000000000.5277290"
	for _, tc := range []struct{ name, wire, want string }{
		{"empty string preserved", "", ""},
		{"decode once without resolving markup", "&amp;lt; &lt;@U0000000023&gt; <https://example.invalid/a|label &amp; text>",
			"&lt; <@U0000000023> <https://example.invalid/a|label &amp; text>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := messageAddressMutate(t, event, func(ev map[string]any) {
				ev["text"], ev["ts"], ev["thread_ts"] = tc.wire, id, rootID
			})
			want := messageContentFacts{
				Address: messageAddressFacts{Workspace: workspace, Channel: messageAddressCapturedChannel, ID: id,
					Root: &inboundThreadRoot{Workspace: workspace, Channel: messageAddressCapturedChannel, ID: rootID},
					Kind: inboundReply, ChannelType: "group"},
				Text: tc.want,
			}
			got, err := decodeMessageContentWire(messageAddressWireInput{Workspace: workspace}, data)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("synthetic content = %+v, %v; want %+v", got, err, want)
			}
		})
	}
}

func TestMessageContentWireCapturedMutationsAndWebhooksUnsupported(t *testing.T) {
	for _, file := range []string{"00015-envelope.json", "00018-envelope.json", "00040-envelope.json", "00044-envelope.json", "00048-envelope.json"} {
		t.Run(file, func(t *testing.T) {
			workspace, event := messageAddressEnvelope(t, file)
			got, err := decodeMessageContentWire(messageAddressWireInput{Workspace: workspace}, event)
			if !errors.Is(err, errMessageContentUnsupported) || got != (messageContentFacts{}) {
				t.Fatalf("content = %+v, %v; want unsupported and zero facts", got, err)
			}
		})
	}
}

// Every corruption below is an adversarial fixture mutation, not a recording.
// Each starts from an unchanged supported capture and must leave no usable
// partial text or address. Diagnostics must remain fixed, payload-free errors.
func TestMessageContentWireAdversarialRecordings(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		change     func(map[string]any)
		in         *messageAddressWireInput
		wantErr    error
	}{
		{name: "missing text", change: func(ev map[string]any) { delete(ev, "text") }, wantErr: errMessageContentMalformed},
		{name: "null text", change: func(ev map[string]any) { ev["text"] = nil }, wantErr: errMessageContentMalformed},
		{name: "numeric text", change: func(ev map[string]any) { ev["text"] = 1 }, wantErr: errMessageContentMalformed},
		{name: "boolean text", change: func(ev map[string]any) { ev["text"] = true }, wantErr: errMessageContentMalformed},
		{name: "object text", change: func(ev map[string]any) { ev["text"] = map[string]any{} }, wantErr: errMessageContentMalformed},
		{name: "array text", change: func(ev map[string]any) { ev["text"] = []any{} }, wantErr: errMessageContentMalformed},
		{name: "no workspace", in: &messageAddressWireInput{}, wantErr: errMessageAddressInput},
		{name: "channel conflict", in: &messageAddressWireInput{Workspace: messageAddressWorkspace, Channel: "conflicting-channel"}, wantErr: errMessageAddressInput},
		{name: "missing channel", change: func(ev map[string]any) { delete(ev, "channel") }, wantErr: errMessageAddressInput},
		{name: "missing identity", change: func(ev map[string]any) { delete(ev, "ts") }, wantErr: errMessageAddressIdentity},
		{name: "numeric identity", change: func(ev map[string]any) { ev["ts"] = 1000000109.100059 }, wantErr: errMessageAddressMalformed},
		{name: "ambiguous self root", change: func(ev map[string]any) { ev["thread_ts"] = ev["ts"].(string) + "0" }, wantErr: errMessageAddressIdentity},
		{name: "no type", change: func(ev map[string]any) { delete(ev, "type") }, wantErr: errMessageContentUnsupported},
		{name: "unknown type", change: func(ev map[string]any) { ev["type"] = "reaction_added" }, wantErr: errMessageContentUnsupported},
		{name: "service subtype", change: func(ev map[string]any) { ev["subtype"] = "channel_join" }, wantErr: errMessageContentUnsupported},
		{name: "bot subtype", change: func(ev map[string]any) { ev["subtype"] = "bot_message" }, wantErr: errMessageContentUnsupported},
		{name: "unknown subtype", change: func(ev map[string]any) { ev["subtype"] = "future-shape" }, wantErr: errMessageContentUnsupported},
		{name: "empty subtype", change: func(ev map[string]any) { ev["subtype"] = "" }, wantErr: errMessageContentUnsupported},
		{name: "null subtype", change: func(ev map[string]any) { ev["subtype"] = nil }, wantErr: errMessageContentMalformed},
		{name: "nested mutation message", change: func(ev map[string]any) { ev["message"] = map[string]any{"text": "synthetic-secret"} }, wantErr: errMessageAddressUnsupported},
		{name: "previous message", change: func(ev map[string]any) { ev["previous_message"] = map[string]any{"text": "synthetic-secret"} }, wantErr: errMessageAddressUnsupported},
		{name: "deleted identity", change: func(ev map[string]any) { ev["deleted_ts"] = ev["ts"] }, wantErr: errMessageAddressUnsupported},
		{name: "broadcast missing own text", file: "00023-envelope.json", change: func(ev map[string]any) { delete(ev, "text") }, wantErr: errMessageContentMalformed},
		{name: "broadcast mismatched root", file: "00023-envelope.json", change: func(ev map[string]any) { messageAddressObject(ev, "root")["ts"] = "1000000001.000000" }, wantErr: errMessageAddressIdentity},
		{name: "broadcast root channel conflict", file: "00023-envelope.json", change: func(ev map[string]any) { messageAddressObject(ev, "root")["channel"] = "conflicting-channel" }, wantErr: errMessageAddressIdentity},
		{name: "broadcast missing thread", file: "00023-envelope.json", change: func(ev map[string]any) { delete(ev, "thread_ts") }, wantErr: errMessageAddressIdentity},
		{name: "broadcast null root", file: "00023-envelope.json", change: func(ev map[string]any) { ev["root"] = nil }, wantErr: errMessageContentMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := tc.file
			if file == "" {
				file = "00012-envelope.json"
			}
			workspace, event := messageAddressEnvelope(t, file)
			in := messageAddressWireInput{Workspace: workspace}
			if _, err := decodeMessageContentWire(in, event); err != nil {
				t.Fatalf("unchanged capture refused: %v", err)
			}
			if tc.change != nil {
				event = messageAddressMutate(t, event, tc.change)
			}
			if tc.in != nil {
				in = *tc.in
			}
			messageContentRefused(t, in, event, tc.wantErr)
		})
	}
}

func TestMessageContentWireAdversarialJSON(t *testing.T) {
	workspace, event := messageAddressEnvelope(t, "00023-envelope.json")
	in := messageAddressWireInput{Workspace: workspace}
	for _, tc := range []struct{ name, data string }{
		{"null", "null"},
		{"array", "[]"},
		{"truncated", string(event[:len(event)/2])},
		{"trailing value", string(event) + " {}"},
		{"duplicate root timestamp", strings.Replace(string(event), `"root": {`, `"root": {"ts":"1000000001.000000",`, 1)},
		{"case alias root timestamp", strings.Replace(string(event), `"root": {`, `"root": {"TS":"1000000001.000000",`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) { messageContentRefused(t, in, []byte(tc.data), errMessageContentMalformed) })
	}
	for _, field := range []string{
		`"text":"synthetic-secret"`, `"te\u0078t":"synthetic-secret"`, `"Text":"synthetic-secret"`,
		`"type":"reaction_added"`, `"Type":"reaction_added"`, `"subtype":"bot_message"`,
		`"ſubtype":"bot_message"`, `"Meſſage":{}`, `"ROOT":{}`,
		`"channel":"conflicting-channel"`, `"Channel":"conflicting-channel"`, `"ts":"1000000001.000000"`,
		`"thread_ts":"1000000001.000000"`, `"channel_type":"im"`, `"root":{}`, `"unknown":1,"unknown":2`,
	} {
		t.Run("ambiguous fields "+field, func(t *testing.T) {
			// Both orderings must fail; accepting the first or last field is
			// equally unsafe. Escaped key spellings also count as duplicates.
			for _, data := range []string{
				"{" + field + "," + strings.TrimSpace(string(event))[1:],
				strings.TrimSuffix(strings.TrimSpace(string(event)), "}") + "," + field + "}",
			} {
				messageContentRefused(t, in, []byte(data), errMessageContentMalformed)
			}
		})
	}
}

func messageContentRefused(t *testing.T, in messageAddressWireInput, data []byte, wantErr error) {
	t.Helper()
	got, err := decodeMessageContentWire(in, data)
	if !errors.Is(err, wantErr) || got != (messageContentFacts{}) {
		t.Fatalf("content = %+v, %v; want zero facts and %v", got, err, wantErr)
	}
	for _, private := range []string{"hataori test", "synthetic-secret", "conflicting-channel", "1000000", "T0000000", "C0000000", "D0000000", "U0000000", "example.invalid"} {
		if strings.Contains(err.Error(), private) {
			t.Fatalf("diagnostic leaks %q", private)
		}
	}
}
