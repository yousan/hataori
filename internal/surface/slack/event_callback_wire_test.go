package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Helpers stay local to this file; the inputs are existing scrubbed recordings.
func eventCallbackCapture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata/captures", name))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Source string          `json:"source"`
		Body   json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(data, &record); err != nil || record.Source != "socket-receive" || len(record.Body) == 0 {
		t.Fatalf("%s: not a captured socket frame", name)
	}
	return record.Body
}

func eventCallbackObject(t *testing.T, data []byte) map[string]json.RawMessage {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		t.Fatal("test input is not an object")
	}
	return fields
}

func eventCallbackJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func eventCallbackReject(t *testing.T, team string, data []byte) {
	t.Helper()
	got, err := decodeEventCallbackWire(team, data)
	if err == nil || !reflect.DeepEqual(got, eventCallbackFacts{}) {
		t.Fatalf("refusal must return zero facts: %+v, %v", got, err)
	}
	// An error must be one of these fixed diagnostics, never a decoder error
	// with payload bytes, an input ID, a credential or the expected workspace.
	known := false
	for _, fixed := range []error{
		errEventCallbackWorkspace, errEventCallbackMalformed, errEventCallbackKind,
		errSocketEnvelopeMalformed, errSocketEnvelopeIdentity, errSocketEnvelopeUnsupported,
	} {
		known = known || (errors.Is(err, fixed) && err.Error() == fixed.Error())
	}
	if !known {
		t.Fatalf("unexpected diagnostic: %v", err)
	}
}

func TestEventCallbackWireBindsEveryCapturedEvent(t *testing.T) {
	for _, run := range []string{"person-2026-11-28", "bot-2026-11-28", "ack-2026-11-28"} {
		t.Run(run, func(t *testing.T) {
			files, err := filepath.Glob(filepath.Join("testdata/captures", run, "*.json"))
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			for _, file := range files {
				data, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				var record struct {
					Source string `json:"source"`
					Body   struct {
						Type    string `json:"type"`
						AckID   string `json:"envelope_id"`
						Payload struct {
							ID    string          `json:"event_id"`
							Team  string          `json:"team_id"`
							Event json.RawMessage `json:"event"`
						} `json:"payload"`
					} `json:"body"`
				}
				// Non-socket records can have string bodies.
				var source struct {
					Source string `json:"source"`
				}
				if err := json.Unmarshal(data, &source); err != nil {
					t.Fatal(err)
				}
				if source.Source != "socket-receive" {
					continue
				}
				if err := json.Unmarshal(data, &record); err != nil {
					t.Fatal(err)
				}
				if record.Body.Type != "events_api" {
					continue
				}
				count++
				name := filepath.Join(run, filepath.Base(file))
				frame := eventCallbackCapture(t, name)
				got, err := decodeEventCallbackWire(record.Body.Payload.Team, frame)
				want := eventCallbackFacts{
					AckID: record.Body.AckID, EventID: record.Body.Payload.ID,
					TeamID: record.Body.Payload.Team, Event: record.Body.Payload.Event,
				}
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("%s: callback not bound to its own event: %+v, %v", name, got, err)
				}
				// A capture-backed workspace negative control, on every frame.
				eventCallbackReject(t, "synthetic-other-workspace", frame)
			}
			if count == 0 {
				t.Fatal("no captured events tested")
			}
		})
	}
}

func TestEventCallbackWireRetryKeepsEventAndBody(t *testing.T) {
	for _, run := range []struct {
		name, team, id string
		frames         []string
	}{
		{"ack-2026-11-28", "T0000000008", "Ev0000000006", []string{"00007-envelope.json", "00008-envelope.json", "00011-envelope.json"}},
		{"person-2026-11-28", "T0000000022", "Ev0000000019", []string{"00054-envelope.json", "00056-envelope.json", "00059-envelope.json"}},
	} {
		var event json.RawMessage
		acks := map[string]bool{}
		for _, name := range run.frames {
			got, err := decodeEventCallbackWire(run.team, eventCallbackCapture(t, filepath.Join(run.name, name)))
			if err != nil || got.EventID != run.id || got.TeamID != run.team || got.AckID == "" || acks[got.AckID] {
				t.Fatalf("%s: retry identity lost: %+v, %v", name, got, err)
			}
			acks[got.AckID] = true
			if event == nil {
				event = got.Event
			} else if !bytes.Equal(event, got.Event) {
				t.Fatalf("%s: retry changed the event body", name)
			}
		}
	}
}

func TestEventCallbackWireOwnsExactEventBytes(t *testing.T) {
	frame := eventCallbackCapture(t, "bot-2026-11-28/00008-envelope.json")
	original := bytes.Clone(frame)
	got, err := decodeEventCallbackWire("T0000000058", frame)
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Clone(got.Event)
	for i := range frame {
		frame[i] = ' '
	}
	if !bytes.Equal(got.Event, want) {
		t.Fatal("event aliases caller's frame")
	}
	got.Event[0] = '['
	again, err := decodeEventCallbackWire("T0000000058", original)
	if err != nil || !bytes.Equal(again.Event, want) {
		t.Fatal("mutating returned event affected a separate decode")
	}
}

func TestEventCallbackWireSyntheticNestedFieldsNeverSupplyEnclosingIdentity(t *testing.T) {
	frame := eventCallbackObject(t, eventCallbackCapture(t, "ack-2026-11-28/00007-envelope.json"))
	payload := eventCallbackObject(t, frame["payload"])
	event := eventCallbackObject(t, payload["event"])
	// Synthetic changes to a real capture, not additional observed Slack facts.
	event["team"] = eventCallbackJSON(t, "synthetic-author-team")
	event["team_id"] = eventCallbackJSON(t, "synthetic-message-team")
	event["event_id"] = eventCallbackJSON(t, "synthetic-nested-event-id")
	event["message"] = json.RawMessage(`{"team":"synthetic-nested-team","ts":"2000000000.1"}`)
	event["event_ts"] = eventCallbackJSON(t, "2000000000.2")
	payload["event_time"] = json.RawMessage(`2000000000`)
	payload["event"] = eventCallbackJSON(t, event)
	frame["payload"] = eventCallbackJSON(t, payload)
	data := eventCallbackJSON(t, frame)
	got, err := decodeEventCallbackWire("T0000000008", data)
	if err != nil || got.TeamID != "T0000000008" || got.EventID != "Ev0000000006" || !bytes.Equal(got.Event, payload["event"]) {
		t.Fatalf("nested fields replaced enclosing facts: %+v, %v", got, err)
	}
	eventCallbackReject(t, "synthetic-author-team", data)
	for _, key := range []string{"team_id", "event_id"} {
		t.Run("missing-"+key, func(t *testing.T) {
			changed := eventCallbackObject(t, frame["payload"])
			delete(changed, key)
			frame["payload"] = eventCallbackJSON(t, changed)
			eventCallbackReject(t, "T0000000008", eventCallbackJSON(t, frame))
			frame["payload"] = eventCallbackJSON(t, payload)
		})
	}
	// context_team_id is optional evidence, not a replacement for team_id.
	delete(payload, "context_team_id")
	frame["payload"] = eventCallbackJSON(t, payload)
	if _, err := decodeEventCallbackWire("T0000000008", eventCallbackJSON(t, frame)); err != nil {
		t.Fatalf("absent optional context team: %v", err)
	}
	// Object presence is all this boundary promises; message interpretation is
	// deliberately later. Preserve even an empty event object verbatim.
	payload["event"] = json.RawMessage(`{}`)
	frame["payload"] = eventCallbackJSON(t, payload)
	if got, err := decodeEventCallbackWire("T0000000008", eventCallbackJSON(t, frame)); err != nil || string(got.Event) != `{}` {
		t.Fatalf("opaque empty event object: %+v, %v", got, err)
	}
}

func TestEventCallbackWireSyntheticRefusals(t *testing.T) {
	base := eventCallbackCapture(t, "ack-2026-11-28/00007-envelope.json")
	eventCallbackReject(t, "", base)
	eventCallbackReject(t, "synthetic-other-workspace", base)
	for _, data := range [][]byte{nil, base[:len(base)-1], append(bytes.Clone(base), []byte(` {}`)...), []byte(`null`), []byte(`[]`)} {
		eventCallbackReject(t, "T0000000008", data)
	}
	for _, layer := range []string{"frame", "payload"} {
		keys := []string{"type", "envelope_id", "payload"}
		if layer == "payload" {
			keys = []string{"type", "event_id", "team_id", "context_team_id", "event"}
		}
		for _, key := range keys {
			for _, change := range []string{"missing", "null", "empty", "number", "boolean", "array", "object", "duplicate", "escaped-duplicate", "alias-only", "alias-same", "alias-conflict"} {
				if layer == "payload" && key == "context_team_id" && change == "missing" {
					continue // optional, with a positive control above
				}
				if key == "event" && change == "object" {
					continue // opaque empty object has a positive control above
				}
				t.Run(layer+"/"+key+"/"+change, func(t *testing.T) {
					frame := eventCallbackObject(t, base)
					fields := frame
					if layer == "payload" {
						fields = eventCallbackObject(t, frame["payload"])
					}
					var raw []byte
					switch change {
					case "missing":
						delete(fields, key)
					case "duplicate", "escaped-duplicate":
						encoded := eventCallbackJSON(t, fields)
						encodedKey := eventCallbackJSON(t, key)
						if change == "escaped-duplicate" {
							encodedKey = []byte(fmt.Sprintf(`"\u%04x%s"`, key[0], key[1:]))
						}
						raw = append([]byte("{"+string(encodedKey)+":"+string(fields[key])+","), encoded[1:]...)
					case "alias-only":
						fields[strings.ToUpper(key)] = fields[key]
						delete(fields, key)
					case "alias-same":
						fields[strings.ToUpper(key)] = fields[key]
					case "alias-conflict":
						fields[strings.ToUpper(key)] = eventCallbackJSON(t, "synthetic-conflict-secret")
					default:
						fields[key] = json.RawMessage(map[string]string{"null": `null`, "empty": `""`, "number": `42`, "boolean": `true`, "array": `[]`, "object": `{}`}[change])
					}
					if raw == nil {
						raw = eventCallbackJSON(t, fields)
					}
					if !json.Valid(raw) {
						t.Fatal("synthetic duplicate control must be valid JSON")
					}
					if layer == "payload" {
						frame["payload"] = raw
						raw = eventCallbackJSON(t, frame)
					}
					eventCallbackReject(t, "T0000000008", raw)
				})
			}
		}
	}
	for _, field := range []string{"team_id", "context_team_id", "type"} {
		frame := eventCallbackObject(t, base)
		payload := eventCallbackObject(t, frame["payload"])
		payload[field] = eventCallbackJSON(t, "synthetic-conflict-secret")
		frame["payload"] = eventCallbackJSON(t, payload)
		eventCallbackReject(t, "T0000000008", eventCallbackJSON(t, frame))
	}
}

func TestEventCallbackWireRefusesCapturedNonEvents(t *testing.T) {
	for _, name := range []string{
		"ack-2026-11-28/00005-envelope.json",
		"person-2026-11-28/00031-envelope.json",
	} {
		eventCallbackReject(t, "T0000000008", eventCallbackCapture(t, name))
	}
}
