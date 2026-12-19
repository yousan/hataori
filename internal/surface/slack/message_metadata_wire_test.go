package slack

import (
	"bytes"
	"encoding/json"
	"testing"
)

func metadataWireCapturedMessages(t *testing.T, file string) []json.RawMessage {
	t.Helper()
	var body struct {
		Message  json.RawMessage   `json:"message"`
		Messages []json.RawMessage `json:"messages"`
	}
	if err := json.Unmarshal(loadHistoryWireCapture(t, file).Body, &body); err != nil {
		t.Fatal(err)
	}
	if body.Message != nil {
		body.Messages = append(body.Messages, body.Message)
	}
	if len(body.Messages) == 0 {
		t.Fatalf("%s: no recorded messages", file)
	}
	return body.Messages
}

func TestDecodeMessageMetadataWireCaptures(t *testing.T) {
	files := []string{
		"bot-2026-11-28/00012-post-metadata.json",
		"formats-2026-11-28/00015-format-channel-metadata.json",
		"formats-2026-11-28/00027-format-thread-metadata.json",
	}
	for _, chain := range historyWireChains {
		files = append(files, chain...)
	}
	present, absent := 0, 0
	for _, file := range files {
		for _, raw := range metadataWireCapturedMessages(t, file) {
			var recorded map[string]json.RawMessage
			if err := json.Unmarshal(raw, &recorded); err != nil {
				t.Fatal(err)
			}
			want := messageMetadataObservation{}
			if _, ok := recorded["metadata"]; ok {
				// These unchanged service captures carry this test envelope,
				// never hataori_outbox or authoritative recovery evidence.
				want = messageMetadataObservation{Present: true, EventType: "hataori_test", Key: "capture-341"}
				present++
			} else {
				absent++
			}
			got, err := decodeMessageMetadataWire(raw)
			if err != nil || got != want {
				t.Fatalf("%s: got %+v, %v; want %+v", file, got, err, want)
			}
			// Results own their strings even if the response buffer is reused.
			for i := range raw {
				raw[i] = ' '
			}
			if got != want {
				t.Fatalf("%s: observation changed with input", file)
			}
		}
	}
	if present != 5 || absent == 0 {
		t.Fatalf("capture coverage: %d present, %d absent", present, absent)
	}
}

func metadataWireCapturedMessage(t *testing.T) []byte {
	t.Helper()
	return metadataWireCapturedMessages(t, "formats-2026-11-28/00036-format-history-2.json")[0]
}

// metadataWireReplace is an explicitly synthetic mutation of one captured
// message. Replacing JSON text preserves repeated keys for the raw decoder.
func metadataWireReplace(t *testing.T, raw []byte, old, replacement string) []byte {
	t.Helper()
	if bytes.Count(raw, []byte(old)) != 1 {
		t.Fatalf("mutation target %q is not unique", old)
	}
	return bytes.Replace(raw, []byte(old), []byte(replacement), 1)
}

func TestDecodeMessageMetadataWireAdversarialMutations(t *testing.T) {
	raw := metadataWireCapturedMessage(t)
	const (
		eventType = `"event_type": "hataori_test"`
		key       = `"key": "capture-341"`
	)
	cases := []struct{ name, old, replacement string }{
		{"duplicate metadata", `"metadata": {`, `"metadata": {}, "metadata": {`},
		{"case alias metadata", `"metadata": {`, `"Metadata": {}, "metadata": {`},
		{"case-only metadata", `"metadata": {`, `"METADATA": {`},
		{"duplicate event type", eventType, eventType + `, "event_type": "other"`},
		{"case alias event type", eventType, eventType + `, "Event_Type": "other"`},
		{"case-only event type", `"event_type"`, `"Event_Type"`},
		{"missing event type", eventType + ",", ``},
		{"empty event type", eventType, `"event_type": ""`},
		{"null event type", eventType, `"event_type": null`},
		{"numeric event type", eventType, `"event_type": 17`},
		{"array event type", eventType, `"event_type": []`},
		{"object event type", eventType, `"event_type": {}`},
		{"extra metadata field", eventType, eventType + `, "extra": "private-value"`},
		{"missing payload", `"event_payload"`, `"other_payload"`},
		{"case-only payload", `"event_payload"`, `"Event_Payload"`},
		{"duplicate payload", `"event_payload": {`, `"event_payload": {}, "event_payload": {`},
		{"case alias payload", `"event_payload": {`, `"Event_Payload": {}, "event_payload": {`},
		{"missing key", key, ``},
		{"extra payload field", key, key + `, "private-field": "private-value"`},
		{"case-only key", `"key"`, `"Key"`},
		{"duplicate key", key, key + `, "key": "private-value"`},
		{"case alias key", key, key + `, "KEY": "private-value"`},
		{"escaped duplicate key", key, key + `, "\u006bey": "private-value"`},
		{"empty key", key, `"key": ""`},
		{"null key", key, `"key": null`},
		{"numeric key", key, `"key": 17`},
		{"boolean key", key, `"key": true`},
		{"array key", key, `"key": ["capture-341"]`},
		{"object key", key, `"key": {"key":"capture-341"}`},
		{"high surrogate key", key, `"key": "\ud800"`},
		{"low surrogate key", key, `"key": "\udfff"`},
		{"high surrogate then normal escape", key, `"key": "\ud800\u0041"`},
		{"high surrogate then escaped backslash", key, `"key": "\ud800\\uDC00"`},
		{"high surrogate event type", eventType, `"event_type": "\udbff"`},
		{"low surrogate event type", eventType, `"event_type": "\udc00"`},
		{"duplicate unrelated message field", `"type": "message"`, `"type": "private-value", "type": "message"`},
		{"case alias unrelated message field", `"type": "message"`, `"TYPE": "private-value", "type": "message"`},
	}
	for _, tc := range cases {
		t.Run("in-memory: "+tc.name, func(t *testing.T) {
			metadataWireRefused(t, metadataWireReplace(t, raw, tc.old, tc.replacement))
		})
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	// In-memory: every non-object metadata/payload shape, plus empty metadata.
	for _, field := range []string{"metadata", "event_payload"} {
		for _, value := range []string{`null`, `[]`, `17`, `true`, `"private-value"`, `{}`} {
			t.Run("in-memory: "+field+"="+value, func(t *testing.T) {
				var mutated []byte
				if field == "metadata" {
					mutated = metadataWireReplace(t, raw, string(fields["metadata"]), value)
				} else {
					var metadata map[string]json.RawMessage
					if err := json.Unmarshal(fields["metadata"], &metadata); err != nil {
						t.Fatal(err)
					}
					mutated = metadataWireReplace(t, raw, string(metadata["event_payload"]), value)
				}
				metadataWireRefused(t, mutated)
			})
		}
	}
	// In-memory: all truncations, trailing data, wrong root shape, invalid UTF-8.
	for n := range len(raw) {
		metadataWireRefused(t, raw[:n])
	}
	for _, suffix := range []string{`{}`, `]`, `private-value`} {
		metadataWireRefused(t, append(bytes.Clone(raw), suffix...))
	}
	for _, value := range []string{`null`, `[]`, `17`, `true`, `"private-value"`} {
		metadataWireRefused(t, []byte(value))
	}
	metadataWireRefused(t, metadataWireReplace(t, raw, "capture-341", string([]byte{0xff})))
}

func TestDecodeMessageMetadataWireUnicode(t *testing.T) {
	raw := metadataWireCapturedMessage(t)
	// In-memory mutations of the capture: valid scalar values, surrogate pairs,
	// and literal escape text must survive without normalization or replacement.
	for _, tc := range []struct{ encoded, want string }{
		{`\ud83d\ude00`, "😀"},
		{`\uD83D\uDE00`, "😀"},
		{`\ud800\udc00`, "𐀀"},
		{`\udbff\udfff`, "\U0010ffff"},
		{`\ufffd`, "�"},
		{"�", "�"},
		{`\\ud800`, `\ud800`},
		{`\\\ud83d\ude00`, `\😀`},
	} {
		for _, field := range []string{"capture-341", "hataori_test"} {
			mutated := metadataWireReplace(t, raw, field, tc.encoded)
			want := messageMetadataObservation{true, "hataori_test", "capture-341"}
			if field == "capture-341" {
				want.Key = tc.want
			} else {
				want.EventType = tc.want
			}
			got, err := decodeMessageMetadataWire(mutated)
			if err != nil || got != want {
				t.Errorf("%s = %s: got %+v, %v; want %+v", field, tc.encoded, got, err, want)
			}
		}
	}
}

func metadataWireRefused(t *testing.T, raw []byte) {
	t.Helper()
	got, err := decodeMessageMetadataWire(raw)
	if err == nil || got != (messageMetadataObservation{}) {
		t.Fatalf("malformed mutation returned %+v, %v", got, err)
	}
	// Even unknown field names and syntax errors must not echo payload data.
	if err.Error() != "slack: invalid message metadata" {
		t.Fatalf("payload-bearing error: %v", err)
	}
}

func TestDecodeMessageMetadataWireExactObject(t *testing.T) {
	raw := metadataWireCapturedMessage(t)
	// In-memory: a second message with a different key is a decoy, never a
	// source for the selected message's observation.
	other := metadataWireReplace(t, raw, "capture-341", "other-object-key")
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	metadata := fields["metadata"]
	delete(fields, "metadata")
	without, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	for _, selected := range []struct {
		raw  []byte
		want messageMetadataObservation
	}{
		{raw, messageMetadataObservation{true, "hataori_test", "capture-341"}},
		{other, messageMetadataObservation{true, "hataori_test", "other-object-key"}},
		{without, messageMetadataObservation{}},
	} {
		// In-memory: nested unrelated objects, a neighboring message, and
		// metadata-looking text cannot supply or overwrite this object's key.
		decoys := `"message":` + string(other) + `,"messages":[` + string(other) + `],"response_metadata":` + string(metadata) + `,`
		mutated := append([]byte("{"+decoys), selected.raw[1:]...)
		got, err := decodeMessageMetadataWire(mutated)
		if err != nil || got != selected.want {
			t.Fatalf("selected object: got %+v, %v; want %+v", got, err, selected.want)
		}
	}
	// In-memory: whitespace and escaped strings retain their exact decoded
	// values. No event type is translated to the outbound delivery event.
	mutated := metadataWireReplace(t, raw, "hataori_test", "foreign_event")
	mutated = metadataWireReplace(t, mutated, "capture-341", `opaque\u002dkey`)
	got, err := decodeMessageMetadataWire([]byte(" \n" + string(mutated) + "\t"))
	if err != nil || got != (messageMetadataObservation{true, "foreign_event", "opaque-key"}) {
		t.Fatalf("decoded observation: %+v, %v", got, err)
	}
}
