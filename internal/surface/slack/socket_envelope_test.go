package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const socketCaptures = "testdata/captures/"

// socketBody returns the received frame bytes exactly as one recording holds them.
func socketBody(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(socketCaptures, name))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Source string          `json:"source"`
		Body   json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(data, &record); err != nil || record.Source != "socket-receive" || len(record.Body) == 0 {
		t.Fatalf("%s: not a received socket frame", name)
	}
	return record.Body
}

// socketAckSent returns the envelope ID a recorded ACK sent.
func socketAckSent(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(socketCaptures, name))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Source     string `json:"source"`
		EnvelopeID string `json:"envelope_id"`
	}
	if err := json.Unmarshal(data, &record); err != nil || record.Source != "socket-send" || record.EnvelopeID == "" {
		t.Fatalf("%s: not a recorded ACK", name)
	}
	return record.EnvelopeID
}

func decodeSocketCapture(t *testing.T, name string) socketEnvelope {
	t.Helper()
	env, err := decodeSocketEnvelope(socketBody(t, name))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return env
}

// mutateSocketBody applies an explicit in-memory change to a recorded frame.
func mutateSocketBody(t *testing.T, name string, change func(body map[string]any)) []byte {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(socketBody(t, name), &body); err != nil {
		t.Fatal(err)
	}
	change(body)
	out, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func socketPayloadOf(body map[string]any) map[string]any { return body["payload"].(map[string]any) }

func socketActionOf(body map[string]any) map[string]any {
	return socketPayloadOf(body)["actions"].([]any)[0].(map[string]any)
}

func TestSocketEnvelopeHelloIsNotAMessage(t *testing.T) {
	for _, name := range []string{
		"ack-2026-11-28/00005-envelope.json",
		"bot-2026-11-28/00005-envelope.json",
		"formats-2026-11-28/00005-envelope.json",
		"person-2026-11-28/00005-envelope.json",
		"ui-deadline-2026-12-02/00004-ui-hello.json",
	} {
		env := decodeSocketCapture(t, name)
		if !reflect.DeepEqual(env, socketEnvelope{Kind: socketEnvelopeHello}) {
			t.Errorf("%s: hello decoded as %+v", name, env)
		}
	}
}

// Every received frame in every recording decodes, and each delivery's ACK ID
// and payload are the ones it carried.
func TestSocketEnvelopeDecodesEveryRecordedFrame(t *testing.T) {
	files, err := filepath.Glob(socketCaptures + "*/*.json")
	if err != nil {
		t.Fatal(err)
	}
	counts := map[socketEnvelopeKind]int{}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var record struct {
			Source string `json:"source"`
		}
		if err := json.Unmarshal(data, &record); err != nil {
			t.Fatal(err)
		}
		if record.Source != "socket-receive" {
			continue
		}
		var frame struct {
			Body struct {
				EnvelopeID string          `json:"envelope_id"`
				Payload    json.RawMessage `json:"payload"`
			} `json:"body"`
		}
		if err := json.Unmarshal(data, &frame); err != nil {
			t.Fatal(err)
		}
		name := strings.TrimPrefix(filepath.ToSlash(path), socketCaptures)
		env := decodeSocketCapture(t, name)
		counts[env.Kind]++
		if env.AckID != frame.Body.EnvelopeID {
			t.Errorf("%s: ACK ID %q, recorded %q", name, env.AckID, frame.Body.EnvelopeID)
		}
		if env.Kind != socketEnvelopeHello && !bytes.Equal(env.Payload, frame.Body.Payload) {
			t.Errorf("%s: payload bytes differ from the recording", name)
		}
	}
	if counts[socketEnvelopeHello] == 0 || counts[socketEnvelopeEvent] == 0 || counts[socketEnvelopeInteractive] == 0 {
		t.Fatalf("recordings lack a kind: %v", counts)
	}
}

// The same event retried by Slack arrives in envelopes with different IDs. Each
// envelope's own ID is what was acknowledged; the event ID stays the same.
func TestSocketEnvelopeRetryKeepsEventIdentityApartFromAckID(t *testing.T) {
	for _, run := range []struct {
		event  string
		frames []string
		acks   []string
	}{
		{"Ev0000000006",
			[]string{"ack-2026-11-28/00007-envelope.json", "ack-2026-11-28/00008-envelope.json", "ack-2026-11-28/00011-envelope.json"},
			[]string{"ack-2026-11-28/00009-ack.json", "ack-2026-11-28/00010-ack.json", "ack-2026-11-28/00012-ack.json"}},
		{"Ev0000000019",
			[]string{"person-2026-11-28/00054-envelope.json", "person-2026-11-28/00056-envelope.json", "person-2026-11-28/00059-envelope.json"},
			[]string{"person-2026-11-28/00057-ack.json", "person-2026-11-28/00058-ack.json", "person-2026-11-28/00060-ack.json"}},
	} {
		ackIDs := map[string]bool{}
		for i, name := range run.frames {
			env := decodeSocketCapture(t, name)
			if env.Kind != socketEnvelopeEvent || env.Event.ID != run.event {
				t.Fatalf("%s: event %q, want %q", name, env.Event.ID, run.event)
			}
			if env.AckID == env.Event.ID || ackIDs[env.AckID] {
				t.Fatalf("%s: ACK ID %q is not this envelope's own", name, env.AckID)
			}
			ackIDs[env.AckID] = true
			if want := socketAckSent(t, run.acks[i]); env.AckID != want {
				t.Errorf("%s: ACK ID %q, recorded ACK sent %q", name, env.AckID, want)
			}
			wantRetry := socketRetry{HasAttempt: true, Attempt: i}
			if i > 0 {
				wantRetry.Reason = "timeout"
			}
			if env.Event.Retry != wantRetry {
				t.Errorf("%s: retry %+v, want %+v", name, env.Event.Retry, wantRetry)
			}
		}
	}
}

func TestSocketEnvelopeRetryMetadataIsOptional(t *testing.T) {
	data := mutateSocketBody(t, "ack-2026-11-28/00008-envelope.json", func(body map[string]any) {
		delete(body, "retry_attempt")
		delete(body, "retry_reason")
	})
	env, err := decodeSocketEnvelope(data)
	if err != nil {
		t.Fatal(err)
	}
	if env.Event.ID != "Ev0000000006" || env.Event.Retry != (socketRetry{}) {
		t.Fatalf("decoded %+v", env.Event)
	}
}

func TestSocketEnvelopeDistinctClicksStayDistinct(t *testing.T) {
	first := decodeSocketCapture(t, "person-2026-11-28/00031-envelope.json")
	second := decodeSocketCapture(t, "person-2026-11-28/00034-envelope.json")
	for _, env := range []socketEnvelope{first, second} {
		if env.Kind != socketEnvelopeInteractive || env.Action.Action != "capture_twice" || env.Event != (socketEventFacts{}) {
			t.Fatalf("decoded %+v", env)
		}
	}
	if first.Action == second.Action {
		t.Fatalf("two recorded clicks share action identity %+v", first.Action)
	}
	if first.AckID == second.AckID {
		t.Fatal("two recorded clicks share an ACK ID")
	}
	if first.AckID != socketAckSent(t, "person-2026-11-28/00032-ack.json") ||
		second.AckID != socketAckSent(t, "person-2026-11-28/00035-ack.json") {
		t.Fatal("ACK IDs differ from the recorded ACKs")
	}
}

// A click acknowledged late was delivered again with no retry fields; the
// redelivery repeats its action identity and its ACK ID.
func TestSocketEnvelopeRedeliveredClickKeepsIdentity(t *testing.T) {
	first := decodeSocketCapture(t, "person-2026-11-28/00037-envelope.json")
	again := decodeSocketCapture(t, "person-2026-11-28/00051-envelope.json")
	want := socketActionIdentity{Trigger: "opaque-12", Block: "opaque-2", Action: "capture_late", Time: "1000000251.333897"}
	if first.Action != want || again.Action != want {
		t.Fatalf("actions %+v and %+v, want %+v", first.Action, again.Action, want)
	}
	if first.AckID != again.AckID {
		t.Fatal("redelivery changed the ACK ID")
	}
	for _, ack := range []string{"person-2026-11-28/00052-ack.json", "person-2026-11-28/00053-ack.json"} {
		if socketAckSent(t, ack) != first.AckID {
			t.Fatalf("%s: ACK sent for another envelope", ack)
		}
	}
	ui := decodeSocketCapture(t, "ui-deadline-2026-12-02/00009-ui-delivery.json")
	if ui.Kind != socketEnvelopeInteractive || ui.AckID != socketAckSent(t, "ui-deadline-2026-12-02/00010-ui-ack.json") {
		t.Fatalf("UI-deadline click decoded as %+v", ui)
	}
}

// Each action identity part separates clicks on its own: dropping any one
// would let two different clicks collapse.
func TestSocketEnvelopeEveryActionIdentityPartCounts(t *testing.T) {
	base := decodeSocketCapture(t, "person-2026-11-28/00031-envelope.json")
	for key, change := range map[string]func(map[string]any){
		"trigger_id": func(b map[string]any) { socketPayloadOf(b)["trigger_id"] = "opaque-99" },
		"block_id":   func(b map[string]any) { socketActionOf(b)["block_id"] = "opaque-99" },
		"action_id":  func(b map[string]any) { socketActionOf(b)["action_id"] = "capture_late" },
		"action_ts":  func(b map[string]any) { socketActionOf(b)["action_ts"] = "1000000299.000001" },
	} {
		env, err := decodeSocketEnvelope(mutateSocketBody(t, "person-2026-11-28/00031-envelope.json", change))
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		if env.Action == base.Action {
			t.Errorf("changing %s kept the action identity", key)
		}
	}
}

const (
	socketSecretToken = "xox" + "b-0000-socket-envelope-secret"
	socketSecretURL   = "https://hooks.example.invalid/socket-envelope-secret"
	socketSecretText  = "socket-envelope-secret-text"
)

// plantSocketSecrets puts values that must never surface in an error into the
// fields a careless error might quote.
func plantSocketSecrets(body map[string]any) {
	if payload, ok := body["payload"].(map[string]any); ok {
		payload["token"] = socketSecretToken
		payload["response_url"] = socketSecretURL
		if event, ok := payload["event"].(map[string]any); ok {
			event["text"] = socketSecretText
		}
	}
}

func TestSocketEnvelopeRejectsWithoutPartialResult(t *testing.T) {
	const event = "ack-2026-11-28/00008-envelope.json"
	const click = "person-2026-11-28/00031-envelope.json"
	planted := func(name string, change func(map[string]any)) []byte {
		return mutateSocketBody(t, name, func(b map[string]any) {
			plantSocketSecrets(b)
			change(b)
		})
	}
	keep := func(map[string]any) {}
	eventBytes := planted(event, keep)
	clickBytes := planted(click, keep)
	for _, c := range []struct {
		name string
		data []byte
		want error
	}{
		{"empty", nil, errSocketEnvelopeMalformed},
		{"truncated event", eventBytes[:len(eventBytes)/2], errSocketEnvelopeMalformed},
		{"truncated click", clickBytes[:len(clickBytes)-1], errSocketEnvelopeMalformed},
		{"trailing data", append(append([]byte{}, eventBytes...), []byte(` {"type":"hello"}`)...), errSocketEnvelopeMalformed},
		{"array", []byte(`[` + string(eventBytes) + `]`), errSocketEnvelopeMalformed},
		{"no type", planted(event, func(b map[string]any) { delete(b, "type") }), errSocketEnvelopeMalformed},
		{"type not string", planted(event, func(b map[string]any) { b["type"] = 1 }), errSocketEnvelopeMalformed},
		{"disconnect", planted(event, func(b map[string]any) { b["type"] = "disconnect" }), errSocketEnvelopeUnsupported},
		{"slash commands", planted(click, func(b map[string]any) { b["type"] = "slash_commands" }), errSocketEnvelopeUnsupported},
		{"no envelope ID", planted(event, func(b map[string]any) { delete(b, "envelope_id") }), errSocketEnvelopeIdentity},
		{"empty envelope ID", planted(event, func(b map[string]any) { b["envelope_id"] = "" }), errSocketEnvelopeIdentity},
		{"null envelope ID", planted(click, func(b map[string]any) { b["envelope_id"] = nil }), errSocketEnvelopeMalformed},
		{"case-folded envelope ID", planted(event, func(b map[string]any) {
			b["Envelope_ID"] = b["envelope_id"]
			delete(b, "envelope_id")
		}), errSocketEnvelopeIdentity},
		{"no payload", planted(event, func(b map[string]any) { delete(b, "payload") }), errSocketEnvelopeIdentity},
		{"payload not object", planted(event, func(b map[string]any) { b["payload"] = socketSecretText }), errSocketEnvelopeMalformed},
		{"other event payload", planted(event, func(b map[string]any) { socketPayloadOf(b)["type"] = "app_rate_limited" }), errSocketEnvelopeUnsupported},
		{"no event ID", planted(event, func(b map[string]any) { delete(socketPayloadOf(b), "event_id") }), errSocketEnvelopeIdentity},
		{"numeric event ID", planted(event, func(b map[string]any) { socketPayloadOf(b)["event_id"] = 6 }), errSocketEnvelopeMalformed},
		{"string retry attempt", planted(event, func(b map[string]any) { b["retry_attempt"] = "1" }), errSocketEnvelopeMalformed},
		{"negative retry attempt", planted(event, func(b map[string]any) { b["retry_attempt"] = -1 }), errSocketEnvelopeMalformed},
		{"fractional retry attempt", planted(event, func(b map[string]any) { b["retry_attempt"] = 1.5 }), errSocketEnvelopeMalformed},
		{"numeric retry reason", planted(event, func(b map[string]any) { b["retry_reason"] = 1 }), errSocketEnvelopeMalformed},
		{"other interaction payload", planted(click, func(b map[string]any) { socketPayloadOf(b)["type"] = "view_submission" }), errSocketEnvelopeUnsupported},
		{"no trigger", planted(click, func(b map[string]any) { delete(socketPayloadOf(b), "trigger_id") }), errSocketEnvelopeIdentity},
		{"no actions", planted(click, func(b map[string]any) { delete(socketPayloadOf(b), "actions") }), errSocketEnvelopeIdentity},
		{"empty actions", planted(click, func(b map[string]any) { socketPayloadOf(b)["actions"] = []any{} }), errSocketEnvelopeIdentity},
		{"actions not array", planted(click, func(b map[string]any) { socketPayloadOf(b)["actions"] = socketActionOf(b) }), errSocketEnvelopeMalformed},
		{"two actions", planted(click, func(b map[string]any) {
			p := socketPayloadOf(b)
			p["actions"] = append(p["actions"].([]any), socketActionOf(b))
		}), errSocketEnvelopeUnsupported},
		{"no action ID", planted(click, func(b map[string]any) { delete(socketActionOf(b), "action_id") }), errSocketEnvelopeIdentity},
		{"no action time", planted(click, func(b map[string]any) { delete(socketActionOf(b), "action_ts") }), errSocketEnvelopeIdentity},
		{"no block", planted(click, func(b map[string]any) { delete(socketActionOf(b), "block_id") }), errSocketEnvelopeIdentity},
		{"repeated envelope ID", bytes.Replace(eventBytes, []byte(`{`), []byte(`{"envelope_id":"00000000-0000-0000-0000-000000000099",`), 1), errSocketEnvelopeMalformed},
		{"repeated event ID", bytes.Replace(eventBytes, []byte(`"event_id":`), []byte(`"event_id":"Ev0000000099","event_id":`), 1), errSocketEnvelopeMalformed},
		{"repeated action time", bytes.Replace(clickBytes, []byte(`"action_ts":`), []byte(`"action_ts":"1000000299.000001","action_ts":`), 1), errSocketEnvelopeMalformed},
	} {
		if len(c.data) > 0 && (bytes.Equal(c.data, eventBytes) || bytes.Equal(c.data, clickBytes)) {
			t.Fatalf("%s: mutation left the recording unchanged", c.name)
		}
		env, err := decodeSocketEnvelope(c.data)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: error %v, want %v", c.name, err, c.want)
		}
		if !reflect.DeepEqual(env, socketEnvelope{}) {
			t.Errorf("%s: returned a partial result", c.name)
		}
		if err != nil {
			msg := err.Error()
			for _, secret := range []string{socketSecretToken, socketSecretURL, socketSecretText, "00000000-0000", "Ev00000000", "opaque-"} {
				if strings.Contains(msg, secret) {
					t.Errorf("%s: error quotes received data", c.name)
				}
			}
		}
	}
}

func TestSocketEnvelopePayloadIsACopy(t *testing.T) {
	data := socketBody(t, "ack-2026-11-28/00007-envelope.json")
	env, err := decodeSocketEnvelope(data)
	if err != nil {
		t.Fatal(err)
	}
	before := append(json.RawMessage(nil), env.Payload...)
	for i := range data {
		data[i] = ' '
	}
	if !bytes.Equal(env.Payload, before) {
		t.Fatal("payload aliases the input buffer")
	}
}
