package slack

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const (
	fileShareWorkspace = "T0000000058"
	fileShareChannel   = "C0000000004"
	fileShareTS        = "1000000028.841359"
	fileShareRootTS    = "1000000002.464549"
	fileShareUser      = "U0000000060"
)

func fileShareCapturedEvent(t *testing.T) []byte {
	t.Helper()
	frame := eventCallbackCapture(t, "bot-2026-11-28/00160-envelope.json")
	var envelope struct {
		Payload struct {
			TeamID string          `json:"team_id"`
			Event  json.RawMessage `json:"event"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(frame, &envelope); err != nil || envelope.Payload.TeamID != fileShareWorkspace || len(envelope.Payload.Event) == 0 {
		t.Fatalf("not the captured file-share event: %v", err)
	}
	return envelope.Payload.Event
}

// Expectations repeat the recording's values, rather than deriving them from
// the decoder. In particular its empty text differs from the file's preview.
func fileShareCapturedWant() messageObservation {
	return messageObservation{
		Content: messageContentFacts{Address: messageAddressFacts{
			Workspace: fileShareWorkspace, Channel: fileShareChannel, ID: fileShareTS,
			Root: &inboundThreadRoot{Workspace: fileShareWorkspace, Channel: fileShareChannel, ID: fileShareRootTS},
			Kind: inboundReply, ChannelType: "group",
		}},
		Author: messageAuthorFields{
			Subtype: authorPresent("file_share"), User: authorPresent(fileShareUser),
			BotID: authorPresent("B0000000002"), AppID: authorPresent("A0000000001"),
		},
	}
}

func fileShareFile(ev map[string]any) map[string]any {
	return ev["files"].([]any)[0].(map[string]any)
}

func TestFileShareMessageWireCaptured(t *testing.T) {
	event := fileShareCapturedEvent(t)
	for _, channel := range []string{"", fileShareChannel} {
		in := messageAddressWireInput{Workspace: fileShareWorkspace, Channel: channel}
		if err := messageObservationExpect(observeFileShareMessageWire, in, event, fileShareCapturedWant()); err != nil {
			t.Fatal(err)
		}
	}
	// The dedicated observer must not broaden either generic decoder.
	if got, err := decodeMessageContentWire(messageAddressWireInput{Workspace: fileShareWorkspace}, event); err != errMessageContentUnsupported || !reflect.DeepEqual(got, messageContentFacts{}) {
		t.Fatalf("generic content accepted file_share: %+v, %v", got, err)
	}
	if err := messageObservationRefusal(observeMessageWire, messageAddressWireInput{Workspace: fileShareWorkspace}, event, errMessageContentUnsupported); err != nil {
		t.Fatal(err)
	}
}

func TestFileShareMessageWireSyntheticMutations(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
		want   func(*messageObservation)
	}{
		{"synthetic file fields never supply text or author", func(ev map[string]any) {
			file := fileShareFile(ev)
			file["user"], file["text"], file["preview"] = "synthetic-file-author", "synthetic-file-text", "synthetic-file-preview"
			file["bot_id"], file["app_id"] = "synthetic-file-bot", "synthetic-file-app"
			delete(ev, "user")
			delete(ev, "bot_id")
			delete(ev, "app_id")
		}, func(w *messageObservation) { w.Author = messageAuthorFields{Subtype: authorPresent("file_share")} }},
		{"synthetic files absent", func(ev map[string]any) { delete(ev, "files") }, nil},
		{"synthetic file internals are opaque", func(ev map[string]any) {
			ev["files"] = "synthetic unread file data"
		}, nil},
		{"synthetic own text decoded once", func(ev map[string]any) {
			ev["text"] = "&amp;lt; &lt;@U0000000023&gt; <https://example.invalid/a|label &amp; text>"
		}, func(w *messageObservation) {
			w.Content.Text = "&lt; <@U0000000023> <https://example.invalid/a|label &amp; text>"
		}},
		{"synthetic exact timestamps", func(ev map[string]any) {
			ev["ts"], ev["thread_ts"] = "1000000028.8413590000001", "01000000002.4645490"
		}, func(w *messageObservation) {
			w.Content.Address.ID, w.Content.Address.Root.ID = "1000000028.8413590000001", "01000000002.4645490"
		}},
		{"synthetic channel post", func(ev map[string]any) { delete(ev, "thread_ts") }, func(w *messageObservation) {
			w.Content.Address.Root, w.Content.Address.Kind = nil, inboundChannelPost
		}},
		{"synthetic thread parent", func(ev map[string]any) { ev["thread_ts"] = fileShareTS }, func(w *messageObservation) {
			w.Content.Address.Root, w.Content.Address.Kind = nil, inboundChannelPost
		}},
		{"synthetic caller supplies missing channel", func(ev map[string]any) { delete(ev, "channel") }, nil},
		{"synthetic embedded root supplies no text or author", func(ev map[string]any) {
			ev["root"] = map[string]any{"ts": fileShareRootTS, "thread_ts": fileShareRootTS,
				"text": "synthetic root text", "user": "synthetic-root-author"}
		}, nil},
		{"synthetic missing app stays unknown", func(ev map[string]any) { delete(ev, "app_id") }, func(w *messageObservation) {
			w.Author.AppID = authorWireField{}
		}},
		{"synthetic same-object profile observed", func(ev map[string]any) {
			ev["bot_profile"] = map[string]any{"id": "B0000000002", "app_id": "A0000000001"}
		}, func(w *messageObservation) {
			w.Author.BotProfile = true
			w.Author.BotProfileID, w.Author.BotProfileAppID = w.Author.BotID, w.Author.AppID
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			event := messageAddressMutate(t, fileShareCapturedEvent(t), tc.change)
			want := fileShareCapturedWant()
			if tc.want != nil {
				tc.want(&want)
			}
			in := messageAddressWireInput{Workspace: fileShareWorkspace, Channel: fileShareChannel}
			if err := messageObservationExpect(observeFileShareMessageWire, in, event, want); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestFileShareMessageWireRefusesSyntheticMutations(t *testing.T) {
	base := fileShareCapturedEvent(t)
	in := messageAddressWireInput{Workspace: fileShareWorkspace, Channel: fileShareChannel}
	reject := func(t *testing.T, input messageAddressWireInput, event []byte) {
		t.Helper()
		got, err := observeFileShareMessageWire(input, event)
		if err == nil || len(got) != 0 {
			t.Fatalf("refusal = %+v, %v; want no observation and an error", got, err)
		}
		for _, private := range []string{"synthetic", fileShareWorkspace, fileShareChannel, fileShareTS, fileShareUser, "F0000000057", "redacted-url", "hataori test"} {
			if strings.Contains(err.Error(), private) {
				t.Fatalf("diagnostic contains payload: %v", err)
			}
		}
	}
	for _, key := range []string{"type", "subtype", "ts", "text"} {
		t.Run("synthetic missing "+key, func(t *testing.T) {
			reject(t, in, messageAddressMutate(t, base, func(ev map[string]any) { delete(ev, key) }))
		})
	}
	for _, key := range []string{"type", "subtype", "channel", "channel_type", "ts", "thread_ts", "text", "user", "bot_id", "app_id", "bot_profile"} {
		for _, value := range []any{nil, 42, true, []any{}} {
			t.Run(fmt.Sprintf("synthetic invalid %s %v", key, value), func(t *testing.T) {
				reject(t, in, messageAddressMutate(t, base, func(ev map[string]any) { ev[key] = value }))
			})
		}
		if key != "text" {
			t.Run("synthetic empty "+key, func(t *testing.T) {
				reject(t, in, messageAddressMutate(t, base, func(ev map[string]any) { ev[key] = "" }))
			})
		}
		// Duplicate even an identical value: choosing first/last is ambiguous.
		t.Run("synthetic duplicate "+key, func(t *testing.T) {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(base, &fields); err != nil {
				t.Fatal(err)
			}
			value, ok := fields[key]
			if !ok {
				value = json.RawMessage(`{}`) // synthetic bot_profile
			}
			event := append([]byte(nil), base[:len(base)-1]...)
			if !ok {
				event = append(event, []byte(fmt.Sprintf(",%q:%s", key, value))...)
			}
			event = append(event, []byte(fmt.Sprintf(",%q:%s}", key, value))...)
			reject(t, in, event)
		})
		t.Run("synthetic noncanonical "+key, func(t *testing.T) {
			reject(t, in, messageAddressMutate(t, base, func(ev map[string]any) { ev[strings.ToUpper(key)] = ev[key] }))
		})
	}
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
	}{
		{"wrong type", func(ev map[string]any) { ev["type"] = "file_shared" }},
		{"wrong subtype", func(ev map[string]any) { ev["subtype"] = "bot_message" }},
		{"zero timestamp", func(ev map[string]any) { ev["ts"] = "0.000000" }},
		{"file ID is not timestamp", func(ev map[string]any) { ev["ts"] = fileShareFile(ev)["id"] }},
		{"file ID is not root", func(ev map[string]any) { ev["thread_ts"] = fileShareFile(ev)["id"] }},
		{"ambiguous self root", func(ev map[string]any) { ev["thread_ts"] = fileShareTS + "0" }},
		{"mismatched channel", func(ev map[string]any) { ev["channel"] = "synthetic-other-channel" }},
		{"nested message", func(ev map[string]any) { ev["message"] = map[string]any{"ts": fileShareTS, "text": "synthetic"} }},
		{"previous message", func(ev map[string]any) { ev["previous_message"] = map[string]any{"ts": fileShareTS} }},
		{"deleted timestamp", func(ev map[string]any) { ev["deleted_ts"] = fileShareTS }},
		{"mismatched root", func(ev map[string]any) { ev["root"] = map[string]any{"ts": fileShareTS} }},
		{"mismatched root channel", func(ev map[string]any) {
			ev["root"] = map[string]any{"ts": fileShareRootTS, "channel": "synthetic-other-channel"}
		}},
		{"conflicting profile", func(ev map[string]any) { ev["bot_profile"] = map[string]any{"id": "synthetic-other-bot"} }},
		{"noncanonical profile ID", func(ev map[string]any) { ev["bot_profile"] = map[string]any{"ID": "B0000000002"} }},
		{"noncanonical profile app", func(ev map[string]any) { ev["bot_profile"] = map[string]any{"APP_ID": "A0000000001"} }},
	} {
		t.Run("synthetic "+tc.name, func(t *testing.T) {
			reject(t, in, messageAddressMutate(t, base, tc.change))
		})
	}
	t.Run("synthetic missing workspace", func(t *testing.T) {
		reject(t, messageAddressWireInput{Channel: fileShareChannel}, base)
	})
	t.Run("synthetic missing both channels", func(t *testing.T) {
		reject(t, messageAddressWireInput{Workspace: fileShareWorkspace}, messageAddressMutate(t, base, func(ev map[string]any) { delete(ev, "channel") }))
	})
	// Raw mutations are needed because a map cannot represent repeated keys.
	for _, tc := range []struct{ name, key, value string }{
		{"duplicate root timestamp", "root", `{"ts":"1000000002.464549","ts":"1000000002.464549"}`},
		{"noncanonical root timestamp", "root", `{"ts":"1000000002.464549","TS":"1000000002.464549"}`},
		{"duplicate profile ID", "bot_profile", `{"id":"B0000000002","id":"B0000000002"}`},
		{"duplicate profile app", "bot_profile", `{"app_id":"A0000000001","app_id":"A0000000001"}`},
	} {
		t.Run("synthetic "+tc.name, func(t *testing.T) {
			event := append([]byte(nil), base[:len(base)-1]...)
			event = append(event, []byte(fmt.Sprintf(",%q:%s}", tc.key, tc.value))...)
			reject(t, in, event)
		})
	}
}
