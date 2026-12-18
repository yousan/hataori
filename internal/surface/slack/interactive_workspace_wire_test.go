package slack

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func interactiveWorkspaceCapture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata/captures/person-2026-11-28", name+"-envelope.json"))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Source string          `json:"source"`
		Body   json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(data, &record); err != nil || record.Source != "socket-receive" || len(record.Body) == 0 {
		t.Fatal("not a captured socket frame")
	}
	return record.Body
}

func interactiveWorkspaceObject(t *testing.T, data []byte) map[string]json.RawMessage {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		t.Fatal("test input is not an object")
	}
	return fields
}

func interactiveWorkspaceJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func interactiveWorkspaceReject(t *testing.T, expectedTeam string, data []byte) {
	t.Helper()
	got, err := decodeInteractiveWorkspaceWire(expectedTeam, data)
	if err == nil || !reflect.DeepEqual(got, interactiveWorkspaceFacts{}) {
		t.Fatalf("refusal must return zero facts: %+v, %v", got, err)
	}
	// Require the exact fixed diagnostic, never a wrapped JSON error or any
	// response_url, token, text, received ID or expected-workspace value.
	for _, fixed := range []error{
		errInteractiveWorkspaceRejected, errInteractiveWorkspaceMalformed, errInteractiveWorkspaceKind,
		errSocketEnvelopeMalformed, errSocketEnvelopeIdentity, errSocketEnvelopeUnsupported,
	} {
		if err == fixed && err.Error() == fixed.Error() {
			return
		}
	}
	t.Fatalf("unexpected diagnostic: %v", err)
}

func TestInteractiveWorkspaceWireCapturedActions(t *testing.T) {
	// Expected identities are normalized facts from the committed recordings.
	// The expected workspace is supplied independently, never read from input.
	for _, tt := range []struct {
		name, ack, trigger, action, time string
	}{
		{"00031", "00000000-0000-0000-0000-000000000014", "opaque-10", "capture_twice", "1000000224.892057"},
		{"00034", "00000000-0000-0000-0000-000000000015", "opaque-11", "capture_twice", "1000000233.808489"},
		{"00037", "00000000-0000-0000-0000-000000000016", "opaque-12", "capture_late", "1000000251.333897"},
		{"00051", "00000000-0000-0000-0000-000000000016", "opaque-12", "capture_late", "1000000251.333897"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			frame := interactiveWorkspaceCapture(t, tt.name)
			want := interactiveWorkspaceFacts{
				AckID: tt.ack, TeamID: "T0000000022",
				Action:  socketActionIdentity{Trigger: tt.trigger, Block: "opaque-2", Action: tt.action, Time: tt.time},
				Payload: interactiveWorkspaceObject(t, frame)["payload"],
			}
			got, err := decodeInteractiveWorkspaceWire("T0000000022", frame)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("captured action facts: %+v, %v", got, err)
			}
			// Negative control on every actual captured action/redelivery.
			interactiveWorkspaceReject(t, "synthetic-other-workspace", frame)
			interactiveWorkspaceReject(t, strings.ToLower(want.TeamID), frame)
			interactiveWorkspaceReject(t, want.TeamID+" ", frame)
			interactiveWorkspaceReject(t, "", frame)
			for i := range frame {
				frame[i] = ' '
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatal("retained facts alias caller's buffer")
			}
			got.Payload[0] = '['
			again, err := decodeInteractiveWorkspaceWire("T0000000022", interactiveWorkspaceCapture(t, tt.name))
			if err != nil || !reflect.DeepEqual(again, want) {
				t.Fatal("payload mutation affected another decode")
			}
		})
	}
}

func TestInteractiveWorkspaceWireSyntheticWorkspaceRefusals(t *testing.T) {
	base := interactiveWorkspaceCapture(t, "00031")
	// Every variant is a labelled adversarial mutation of the real recording.
	for _, layer := range []string{"frame", "payload", "team"} {
		keys := []string{"type", "envelope_id", "payload"}
		if layer == "payload" {
			keys = []string{"type", "trigger_id", "actions", "team"}
		} else if layer == "team" {
			keys = []string{"id"}
		}
		for _, key := range keys {
			for _, change := range []string{"missing", "null", "empty", "number", "boolean", "array", "object", "duplicate", "escaped-duplicate", "alias-only", "alias-same", "alias-conflict"} {
				t.Run(layer+"/"+key+"/"+change, func(t *testing.T) {
					frame := interactiveWorkspaceObject(t, base)
					payload := interactiveWorkspaceObject(t, frame["payload"])
					team := interactiveWorkspaceObject(t, payload["team"])
					fields := map[string]map[string]json.RawMessage{"frame": frame, "payload": payload, "team": team}[layer]
					var raw []byte
					switch change {
					case "missing":
						delete(fields, key)
					case "duplicate", "escaped-duplicate":
						encoded := interactiveWorkspaceJSON(t, fields)
						encodedKey := interactiveWorkspaceJSON(t, key)
						if change == "escaped-duplicate" {
							encodedKey = []byte(fmt.Sprintf(`"\u%04x%s"`, key[0], key[1:]))
						}
						raw = append([]byte("{"+string(encodedKey)+":"+string(fields[key])+","), encoded[1:]...)
					case "alias-only", "alias-same", "alias-conflict":
						fields[strings.ToUpper(key)] = fields[key]
						if change == "alias-only" {
							delete(fields, key)
						} else if change == "alias-conflict" {
							fields[strings.ToUpper(key)] = json.RawMessage(`"synthetic-conflicting-secret"`)
						}
					default:
						fields[key] = json.RawMessage(map[string]string{"null": `null`, "empty": `""`, "number": `42`, "boolean": `true`, "array": `[]`, "object": `{}`}[change])
					}
					if raw == nil {
						raw = interactiveWorkspaceJSON(t, fields)
					}
					if layer == "team" {
						payload["team"] = raw
						raw = interactiveWorkspaceJSON(t, payload)
					}
					if layer != "frame" {
						frame["payload"] = raw
						raw = interactiveWorkspaceJSON(t, frame)
					}
					if !json.Valid(raw) {
						t.Fatal("adversarial variant must be valid JSON")
					}
					interactiveWorkspaceReject(t, "T0000000022", raw)
				})
			}
		}
	}
}

func TestInteractiveWorkspaceWireSyntheticHintsStayOpaque(t *testing.T) {
	frame := interactiveWorkspaceObject(t, interactiveWorkspaceCapture(t, "00031"))
	payload := interactiveWorkspaceObject(t, frame["payload"])
	// Synthetic contradictory hints neither replace nor veto the enclosing ID.
	for _, key := range []string{"team_id", "context_team_id", "api_app_id"} {
		payload[key] = interactiveWorkspaceJSON(t, "synthetic-other-workspace")
	}
	for _, key := range []string{"user", "channel", "message", "container"} {
		payload[key] = json.RawMessage(`{"id":"synthetic-other-workspace","team":"synthetic-other-workspace","team_id":"synthetic-other-workspace"}`)
	}
	frame["payload"] = interactiveWorkspaceJSON(t, payload)
	got, err := decodeInteractiveWorkspaceWire("T0000000022", interactiveWorkspaceJSON(t, frame))
	if err != nil || got.TeamID != "T0000000022" || !bytes.Equal(got.Payload, frame["payload"]) {
		t.Fatalf("opaque hints changed workspace or payload: %+v, %v", got, err)
	}
	interactiveWorkspaceReject(t, "synthetic-other-workspace", interactiveWorkspaceJSON(t, frame))
	delete(payload, "team")
	frame["payload"] = interactiveWorkspaceJSON(t, payload)
	interactiveWorkspaceReject(t, "synthetic-other-workspace", interactiveWorkspaceJSON(t, frame))
	payload["team"] = json.RawMessage(`{"domain":"synthetic-other-workspace"}`)
	frame["payload"] = interactiveWorkspaceJSON(t, payload)
	interactiveWorkspaceReject(t, "synthetic-other-workspace", interactiveWorkspaceJSON(t, frame))
	// Mutating only the enclosing ID must also exercise the comparison.
	payload["team"] = json.RawMessage(`{"id":"synthetic-other-workspace"}`)
	frame["payload"] = interactiveWorkspaceJSON(t, payload)
	interactiveWorkspaceReject(t, "T0000000022", interactiveWorkspaceJSON(t, frame))
}

func TestInteractiveWorkspaceWireRejectsOtherKindsAndMalformedFrames(t *testing.T) {
	for _, name := range []string{"00005", "00007"} {
		interactiveWorkspaceReject(t, "T0000000022", interactiveWorkspaceCapture(t, name))
	}
	base := interactiveWorkspaceCapture(t, "00031")
	for _, data := range [][]byte{nil, base[:len(base)-1], append(bytes.Clone(base), []byte(` {}`)...), []byte(`null`), []byte(`[]`)} {
		interactiveWorkspaceReject(t, "T0000000022", data)
	}
	for _, layer := range []string{"frame", "payload"} {
		frame := interactiveWorkspaceObject(t, base)
		fields := frame
		if layer == "payload" {
			fields = interactiveWorkspaceObject(t, frame["payload"])
		}
		fields["type"] = json.RawMessage(`"synthetic-unsupported-kind"`)
		if layer == "payload" {
			frame["payload"] = interactiveWorkspaceJSON(t, fields)
		}
		interactiveWorkspaceReject(t, "T0000000022", interactiveWorkspaceJSON(t, frame))
	}
}
