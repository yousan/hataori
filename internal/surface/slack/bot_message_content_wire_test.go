package slack

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

const botContentCaptureRun = "testdata/captures/webhooks-2026-11-28/"

func botContentRecord(t *testing.T, file string, out any) {
	t.Helper()
	data, err := os.ReadFile(botContentCaptureRun + file)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, out); err != nil {
		t.Fatal(err)
	}
}

func botContentEnvelope(t *testing.T, file string) (messageAddressWireInput, []byte) {
	t.Helper()
	var rec struct {
		Body struct {
			Payload struct {
				TeamID string          `json:"team_id"`
				Event  json.RawMessage `json:"event"`
			} `json:"payload"`
		} `json:"body"`
	}
	botContentRecord(t, file, &rec)
	if rec.Body.Payload.TeamID != "T0000000012" || len(rec.Body.Payload.Event) == 0 {
		t.Fatal("webhook capture workspace or event changed")
	}
	return messageAddressWireInput{Workspace: rec.Body.Payload.TeamID}, rec.Body.Payload.Event
}

func TestBotMessageContentWireCapturedWebhooks(t *testing.T) {
	for _, tc := range []struct {
		name, file, text, id, root string
	}{
		{"other app channel", "00011-envelope.json", "[hataori test] other-channel", "1000000000.809769", ""},
		{"other app reply", "00015-envelope.json", "[hataori test] other-thread", "1000000001.211999", "1000000000.547539"},
		{"own app channel", "00019-envelope.json", "[hataori test] own-channel", "1000000001.698509", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, event := botContentEnvelope(t, tc.file)
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(event, &fields); err != nil {
				t.Fatal(err)
			}
			if _, present := fields["app_id"]; present {
				t.Fatal("capture now supplies app_id; recheck the missing-app evidence")
			}
			want := messageContentFacts{Text: tc.text, Address: messageAddressFacts{
				Workspace: "T0000000012", Channel: "C0000000005", ID: tc.id,
				Kind: inboundChannelPost, ChannelType: "group",
			}}
			if tc.root != "" {
				want.Address.Kind = inboundReply
				want.Address.Root = &inboundThreadRoot{Workspace: "T0000000012", Channel: "C0000000005", ID: tc.root}
			}
			for _, channel := range []string{"", "C0000000005"} {
				in.Channel = channel
				got, err := decodeBotMessageContentWire(in, event)
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("content = %+v, %v; want %+v", got, err, want)
				}
			}
			if got, err := decodeMessageContentWire(in, event); !errors.Is(err, errMessageContentUnsupported) || got != (messageContentFacts{}) {
				t.Fatal("ordinary decoder must still refuse bot_message")
			}
		})
	}
}

// Adversarial mutations of the recorded reply, not additional Slack output.
func TestBotMessageContentWireAdversarialTextDecodedOnce(t *testing.T) {
	in, event := botContentEnvelope(t, "00015-envelope.json")
	for _, tc := range []struct{ name, text, want string }{
		{"empty string", "", ""},
		{"URL entities and literal markup", "<https://example.invalid/a?x=1&amp;y=2> &amp;lt; &lt;https://example.invalid&gt; &lt;@U0000000023&gt; <https://example.invalid|label &amp; text>",
			"https://example.invalid/a?x=1&y=2 &lt; <https://example.invalid> <@U0000000023> <https://example.invalid|label &amp; text>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := messageAddressMutate(t, event, func(ev map[string]any) {
				ev["text"] = tc.text
				ev["ts"], ev["thread_ts"] = "1000000001.2119990000001", "01000000000.5475390"
			})
			got, err := decodeBotMessageContentWire(in, data)
			want := messageContentFacts{Text: tc.want, Address: messageAddressFacts{
				Workspace: "T0000000012", Channel: "C0000000005", ID: "1000000001.2119990000001",
				Root: &inboundThreadRoot{Workspace: "T0000000012", Channel: "C0000000005", ID: "01000000000.5475390"},
				Kind: inboundReply, ChannelType: "group",
			}}
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("content = %+v, %v; want %+v", got, err, want)
			}
		})
	}
}

// Synthetic author-field changes cannot turn body facts into a verdict. The
// API takes only address context and bytes, with no sink/mark/permission hook.
func TestBotMessageContentWireAdversarialAuthorFieldsDoNotGrantProvenance(t *testing.T) {
	in, event := botContentEnvelope(t, "00019-envelope.json")
	want, err := decodeBotMessageContentWire(in, event)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, app string }{
		{"own app", "A0000000001"}, {"other app", "A0000000002"}, {"empty app", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := messageAddressMutate(t, event, func(ev map[string]any) {
				ev["app_id"], ev["bot_id"], ev["user"], ev["username"] = tc.app, "unproven-bot", "unproven-user", "display-name"
			})
			got, err := decodeBotMessageContentWire(in, data)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("author fields changed body facts: %+v, %v; want %+v", got, err, want)
			}
		})
	}
}

// A recorded parent may supply address corroboration, never the reply body.
// Adding it to the recorded reply is an adversarial fixture mutation.
func TestBotMessageContentWireAdversarialRootNeverSuppliesBody(t *testing.T) {
	in, event := botContentEnvelope(t, "00015-envelope.json")
	_, parent := botContentEnvelope(t, "00008-envelope.json")
	withRoot := messageAddressMutate(t, event, func(ev map[string]any) { ev["root"] = json.RawMessage(parent) })
	got, err := decodeBotMessageContentWire(in, withRoot)
	if err != nil || got.Text != "[hataori test] other-thread" || got.Address.ID != "1000000001.211999" ||
		got.Address.Root == nil || got.Address.Root.ID != "1000000000.547539" {
		t.Fatalf("reply must keep its own body and address: %+v, %v", got, err)
	}
	botContentRefused(t, in, messageAddressMutate(t, withRoot, func(ev map[string]any) { delete(ev, "text") }), errMessageContentMalformed)
	for _, change := range []func(map[string]any){
		func(ev map[string]any) { messageAddressObject(ev, "root")["ts"] = "1000000002.000001" },
		func(ev map[string]any) { messageAddressObject(ev, "root")["channel"] = "conflicting-channel" },
		func(ev map[string]any) { messageAddressObject(ev, "root")["channel_type"] = "im" },
		func(ev map[string]any) { messageAddressObject(ev, "root")["thread_ts"] = "1000000002.000001" },
		func(ev map[string]any) { delete(ev, "thread_ts") },
	} {
		botContentRefused(t, in, messageAddressMutate(t, withRoot, change), errMessageAddressIdentity)
	}
	for _, field := range []string{`"ts":"1000000002.000001"`, `"TS":"1000000002.000001"`, `"text":"synthetic-secret"`} {
		data := strings.Replace(string(withRoot), `"root":{`, `"root":{`+field+`,`, 1)
		if data == string(withRoot) {
			t.Fatal("root mutation did not apply")
		}
		botContentRefused(t, in, []byte(data), errMessageContentMalformed)
	}
}

// Combining these recordings is an adversarial mutation: an edit/delete event
// timestamp is not the original message ID and cannot corroborate a reply root.
func TestBotMessageContentWireCapturedMutationCannotCorroborateRoot(t *testing.T) {
	in, event := botContentEnvelope(t, "00015-envelope.json")
	for _, file := range []string{"00015-envelope.json", "00018-envelope.json"} {
		t.Run(file, func(t *testing.T) {
			_, mutation := messageAddressEnvelope(t, file)
			var fields map[string]any
			if err := json.Unmarshal(mutation, &fields); err != nil {
				t.Fatal(err)
			}
			data := messageAddressMutate(t, event, func(ev map[string]any) {
				ev["root"], ev["thread_ts"] = json.RawMessage(mutation), fields["ts"]
			})
			botContentRefused(t, in, data, errMessageAddressUnsupported)
		})
	}
	_, parent := botContentEnvelope(t, "00008-envelope.json")
	for _, subtype := range []string{"channel_join", "message_changed", "message_deleted"} {
		t.Run(subtype, func(t *testing.T) {
			root := messageAddressMutate(t, parent, func(ev map[string]any) { ev["subtype"] = subtype })
			data := messageAddressMutate(t, event, func(ev map[string]any) { ev["root"] = json.RawMessage(root) })
			botContentRefused(t, in, data, errMessageAddressUnsupported)
		})
	}
}

// Every change below is explicitly synthetic and starts from captured bytes.
func TestBotMessageContentWireAdversarialRefusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
		want   error
	}{
		{"missing text", func(ev map[string]any) { delete(ev, "text") }, errMessageContentMalformed},
		{"null text", func(ev map[string]any) { ev["text"] = nil }, errMessageContentMalformed},
		{"numeric text", func(ev map[string]any) { ev["text"] = 1 }, errMessageContentMalformed},
		{"boolean text", func(ev map[string]any) { ev["text"] = false }, errMessageContentMalformed},
		{"object text", func(ev map[string]any) { ev["text"] = map[string]any{} }, errMessageContentMalformed},
		{"array text", func(ev map[string]any) { ev["text"] = []any{} }, errMessageContentMalformed},
		{"missing channel", func(ev map[string]any) { delete(ev, "channel") }, errMessageAddressInput},
		{"empty channel", func(ev map[string]any) { ev["channel"] = "" }, errMessageAddressMalformed},
		{"null channel", func(ev map[string]any) { ev["channel"] = nil }, errMessageAddressMalformed},
		{"missing timestamp", func(ev map[string]any) { delete(ev, "ts") }, errMessageAddressIdentity},
		{"numeric timestamp", func(ev map[string]any) { ev["ts"] = 1 }, errMessageAddressMalformed},
		{"zero timestamp", func(ev map[string]any) { ev["ts"] = "0.000000" }, errMessageAddressMalformed},
		{"null thread", func(ev map[string]any) { ev["thread_ts"] = nil }, errMessageAddressMalformed},
		{"ambiguous self root", func(ev map[string]any) { ev["thread_ts"] = ev["ts"].(string) + "0" }, errMessageAddressIdentity},
		{"empty channel type", func(ev map[string]any) { ev["channel_type"] = "" }, errMessageAddressMalformed},
		{"missing type", func(ev map[string]any) { delete(ev, "type") }, errMessageContentUnsupported},
		{"service type", func(ev map[string]any) { ev["type"] = "reaction_added" }, errMessageContentUnsupported},
		{"missing subtype", func(ev map[string]any) { delete(ev, "subtype") }, errMessageContentUnsupported},
		{"null subtype", func(ev map[string]any) { ev["subtype"] = nil }, errMessageContentUnsupported},
		{"empty subtype", func(ev map[string]any) { ev["subtype"] = "" }, errMessageContentUnsupported},
		{"service subtype", func(ev map[string]any) { ev["subtype"] = "channel_join" }, errMessageContentUnsupported},
		{"unknown subtype", func(ev map[string]any) { ev["subtype"] = "future-shape" }, errMessageContentUnsupported},
		{"broadcast subtype", func(ev map[string]any) { ev["subtype"] = "thread_broadcast" }, errMessageContentUnsupported},
		{"nested message body", func(ev map[string]any) { ev["message"] = map[string]any{"text": "synthetic-secret"} }, errMessageAddressUnsupported},
		{"nested previous body", func(ev map[string]any) { ev["previous_message"] = map[string]any{"text": "synthetic-secret"} }, errMessageAddressUnsupported},
		{"delete identity", func(ev map[string]any) { ev["deleted_ts"] = ev["ts"] }, errMessageAddressUnsupported},
		{"null root", func(ev map[string]any) { ev["root"] = nil }, errMessageContentMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in, event := botContentEnvelope(t, "00015-envelope.json")
			botContentRefused(t, in, messageAddressMutate(t, event, tc.change), tc.want)
		})
	}
	in, event := botContentEnvelope(t, "00015-envelope.json")
	botContentRefused(t, messageAddressWireInput{}, event, errMessageAddressInput)
	in.Channel = "conflicting-channel"
	botContentRefused(t, in, event, errMessageAddressInput)
}

func TestBotMessageContentWireCapturedMutationsAndOrdinaryMessagesRefused(t *testing.T) {
	for _, file := range []string{"00009-envelope.json", "00015-envelope.json", "00018-envelope.json", "00023-envelope.json", "00028-envelope.json"} {
		t.Run(file, func(t *testing.T) {
			workspace, event := messageAddressEnvelope(t, file)
			botContentRefused(t, messageAddressWireInput{Workspace: workspace}, event, errMessageContentUnsupported)
		})
	}
}

func TestBotMessageContentWireAdversarialJSON(t *testing.T) {
	in, event := botContentEnvelope(t, "00015-envelope.json")
	for _, data := range []string{"null", "[]", string(event[:len(event)/2]), string(event) + " {}"} {
		botContentRefused(t, in, []byte(data), errMessageContentMalformed)
	}
	for _, field := range []string{
		`"text":"synthetic-secret"`, `"te\u0078t":"synthetic-secret"`, `"Text":"synthetic-secret"`,
		`"type":"reaction_added"`, `"TYPE":"message"`, `"subtype":"message_changed"`, `"ſubtype":"bot_message"`,
		`"channel":"conflicting-channel"`, `"Channel":"conflicting-channel"`, `"ts":"1000000002.000001"`,
		`"thread_ts":"1000000002.000001"`, `"channel_type":"im"`, `"Meſſage":{}`, `"ROOT":{}`,
	} {
		t.Run(field, func(t *testing.T) {
			for _, data := range []string{
				"{" + field + "," + strings.TrimSpace(string(event))[1:],
				strings.TrimSuffix(strings.TrimSpace(string(event)), "}") + "," + field + "}",
			} {
				botContentRefused(t, in, []byte(data), errMessageContentMalformed)
			}
		})
	}
}

func botContentRefused(t *testing.T, in messageAddressWireInput, data []byte, want error) {
	t.Helper()
	got, err := decodeBotMessageContentWire(in, data)
	if !errors.Is(err, want) || got != (messageContentFacts{}) {
		t.Fatalf("content = %+v, %v; want zero facts and %v", got, err, want)
	}
	for _, private := range []string{"hataori test", "synthetic-secret", "conflicting-channel", "1000000", "T0000000", "C0000000", "U0000000", "example.invalid"} {
		if strings.Contains(err.Error(), private) {
			t.Fatalf("diagnostic leaks %q", private)
		}
	}
}
