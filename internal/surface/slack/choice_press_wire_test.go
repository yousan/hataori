package slack

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// choicePressRecord reads one committed capture record's body.
func choicePressRecord(t *testing.T, path, source string) json.RawMessage {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata/captures", path))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Source  string          `json:"source"`
		Request json.RawMessage `json:"request"`
		Body    json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(data, &record); err != nil || record.Source != source {
		t.Fatalf("%s: not a %s record", path, source)
	}
	if source == "http" {
		return record.Request
	}
	return record.Body
}

// choicePressPosted returns the button values sent in a captured
// chat.postMessage request, keyed by action_id.
func choicePressPosted(t *testing.T, path string) map[string]string {
	t.Helper()
	var request struct {
		Method string `json:"method"`
		Body   struct {
			Blocks []struct {
				Elements []struct {
					Type     string `json:"type"`
					ActionID string `json:"action_id"`
					Value    string `json:"value"`
				} `json:"elements"`
			} `json:"blocks"`
		} `json:"body"`
	}
	if err := json.Unmarshal(choicePressRecord(t, path, "http"), &request); err != nil || request.Method != "chat.postMessage" {
		t.Fatalf("%s: not a captured post", path)
	}
	values := map[string]string{}
	for _, block := range request.Body.Blocks {
		for _, element := range block.Elements {
			if element.Type == "button" && element.ActionID != "" && element.Value != "" {
				values[element.ActionID] = element.Value
			}
		}
	}
	if len(values) == 0 {
		t.Fatalf("%s: no posted buttons", path)
	}
	return values
}

// choicePressDeliver decodes one frame and, only when it decodes, hands the
// press to dispatchChoice. It returns every selection the sink received.
func choicePressDeliver(t *testing.T, team string, frame []byte) ([]surface.Selection, error) {
	t.Helper()
	var got []surface.Selection
	press, err := decodeChoicePressWire(team, frame)
	if err != nil {
		if !reflect.DeepEqual(press, choicePress{}) {
			t.Fatalf("refusal returned a press: %+v", press)
		}
		return got, err
	}
	dispatchChoice(context.Background(), press, func(s surface.Selection) { got = append(got, s) })
	return got, nil
}

func TestChoicePressWireCapturedPresses(t *testing.T) {
	posted := choicePressPosted(t, "person-2026-11-28/00006-person-root.json")
	for _, c := range []struct{ record, action string }{
		{"00031", "capture_twice"},
		{"00034", "capture_twice"},
		{"00037", "capture_late"},
		{"00051", "capture_late"},
	} {
		t.Run(c.record, func(t *testing.T) {
			frame := choicePressRecord(t, "person-2026-11-28/"+c.record+"-envelope.json", "socket-receive")
			got, err := choicePressDeliver(t, "T0000000022", frame)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 {
				t.Fatalf("got %d selections, want 1", len(got))
			}
			value, ok := posted[c.action]
			if !ok {
				t.Fatalf("no posted value for %s", c.action)
			}
			// The pressed message is the thread's root: no thread of its own.
			want := surface.Selection{
				Author: surface.Author{Kind: surface.Person, ID: "U0000000023"},
				Ref:    surface.MessageRef{Conv: surface.Conversation{Channel: "C0000000005"}, ID: "1000000000.527729"},
				Token:  value,
				Tokens: []string{value},
			}
			if !reflect.DeepEqual(got[0], want) {
				t.Fatalf("selection = %#v, want %#v", got[0], want)
			}
		})
	}
}

func TestChoicePressWireChannelMessageWithoutThread(t *testing.T) {
	posted := choicePressPosted(t, "ui-deadline-2026-12-02/00005-ui-post.json")
	frame := choicePressRecord(t, "ui-deadline-2026-12-02/00009-ui-delivery.json", "socket-receive")
	got, err := choicePressDeliver(t, "T0000000005", frame)
	if err != nil {
		t.Fatal(err)
	}
	want := []surface.Selection{{
		Author: surface.Author{Kind: surface.Person, ID: "U0000000006"},
		Ref:    surface.MessageRef{Conv: surface.Conversation{Channel: "C0000000003"}, ID: "1000000000.948209"},
		Token:  posted["ui_deadline_action_1"],
		Tokens: []string{posted["ui_deadline_action_1"]},
	}}
	if want[0].Token == "" || !reflect.DeepEqual(got, want) {
		t.Fatalf("selections = %#v, want %#v", got, want)
	}
}

// Synthetic, applied in memory to the committed frame: a press on a reply
// keeps the reply's thread.
func TestChoicePressWireSyntheticReplyKeepsThread(t *testing.T) {
	frame := interactionFieldsSynthetic(t, func(body map[string]any) {
		interactionFieldsAt(body, "payload.container")["message_ts"] = "1000000180.267269"
		interactionFieldsAt(body, "payload.message")["ts"] = "1000000180.267269"
	})
	got, err := choicePressDeliver(t, "T0000000022", frame)
	if err != nil {
		t.Fatal(err)
	}
	want := surface.MessageRef{
		Conv: surface.Conversation{Channel: "C0000000005", Thread: "1000000000.527729"},
		ID:   "1000000180.267269",
	}
	if len(got) != 1 || got[0].Ref != want {
		t.Fatalf("selections = %#v, want ref %#v", got, want)
	}
}

func TestChoicePressWireRefusalsReachNoSink(t *testing.T) {
	captured := choicePressRecord(t, "person-2026-11-28/00031-envelope.json", "socket-receive")
	emptyValue := interactionFieldsSynthetic(t, func(body map[string]any) {
		interactionFieldsAt(body, "payload.0")["value"] = ""
	})
	for _, c := range []struct {
		name, team string
		frame      []byte
	}{
		{"wrong workspace", "synthetic-other-workspace", captured},
		{"workspace of another capture", "T0000000005", captured},
		{"no expected workspace", "", captured},
		{"empty value", "T0000000022", emptyValue},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := choicePressDeliver(t, c.team, c.frame)
			if err == nil || len(got) != 0 {
				t.Fatalf("got %d selections, %v; want refusal", len(got), err)
			}
			for _, secret := range []string{socketSecretToken, socketSecretURL, "opaque-", "1000000", "C000000", "T000000", "U000000"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatal("error contains payload data")
				}
			}
		})
	}
}

func TestChoicePressWireDisagreeingDecoders(t *testing.T) {
	frame := choicePressRecord(t, "person-2026-11-28/00031-envelope.json", "socket-receive")
	workspace, err := decodeInteractiveWorkspaceWire("T0000000022", frame)
	if err != nil {
		t.Fatal(err)
	}
	fields, err := decodeInteractionFieldsWire(frame)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := combineChoicePress(workspace, fields); err != nil {
		t.Fatalf("agreeing decoders refused: %v", err)
	}
	for _, c := range []struct {
		name   string
		change func(*interactiveWorkspaceFacts, *interactionFieldsFacts)
		want   error
	}{
		{"ack", func(w *interactiveWorkspaceFacts, _ *interactionFieldsFacts) { w.AckID += "-other" }, errChoicePressDisagree},
		{"trigger", func(_ *interactiveWorkspaceFacts, f *interactionFieldsFacts) { f.Action.Trigger += "-other" }, errChoicePressDisagree},
		{"block", func(w *interactiveWorkspaceFacts, _ *interactionFieldsFacts) { w.Action.Block += "-other" }, errChoicePressDisagree},
		{"action", func(_ *interactiveWorkspaceFacts, f *interactionFieldsFacts) { f.Action.Action = "capture_late" }, errChoicePressDisagree},
		{"action time", func(w *interactiveWorkspaceFacts, _ *interactionFieldsFacts) { w.Action.Time = "1000000251.333897" }, errChoicePressDisagree},
		{"team", func(_ *interactiveWorkspaceFacts, f *interactionFieldsFacts) { f.TeamID = "T0000000005" }, errChoicePressDisagree},
		{"empty value", func(_ *interactiveWorkspaceFacts, f *interactionFieldsFacts) { f.Value = "" }, errChoicePressIdentity},
		{"empty user", func(_ *interactiveWorkspaceFacts, f *interactionFieldsFacts) { f.UserID = "" }, errChoicePressIdentity},
		{"empty channel", func(_ *interactiveWorkspaceFacts, f *interactionFieldsFacts) { f.ChannelID = "" }, errChoicePressIdentity},
		{"empty message", func(_ *interactiveWorkspaceFacts, f *interactionFieldsFacts) { f.MessageTS = "" }, errChoicePressIdentity},
		{"empty team", func(w *interactiveWorkspaceFacts, f *interactionFieldsFacts) { w.TeamID, f.TeamID = "", "" }, errChoicePressIdentity},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, f := workspace, fields
			c.change(&w, &f)
			press, err := combineChoicePress(w, f)
			if err != c.want || !reflect.DeepEqual(press, choicePress{}) {
				t.Fatalf("got %+v, %v; want zero press, %v", press, err, c.want)
			}
		})
	}
}
