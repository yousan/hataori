package slack

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// The captured requests below are real recordings read in place. Every other
// request in this file is an explicitly labelled input variant, never an
// invented Slack request.

type mutationRequestCapture struct {
	method string
	body   map[string]json.RawMessage
}

func loadMutationRequestCapture(t *testing.T, name string) mutationRequestCapture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "captures", "bot-2026-11-28", name))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Request struct {
			Method string                     `json:"method"`
			Body   map[string]json.RawMessage `json:"body"`
		} `json:"request"`
	}
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if record.Request.Method == "" || len(record.Request.Body) == 0 {
		t.Fatalf("%s: capture lacks its request", name)
	}
	return mutationRequestCapture{method: record.Request.Method, body: record.Request.Body}
}

// field reads one captured request string field, which must be present.
func (c mutationRequestCapture) field(t *testing.T, key string) string {
	t.Helper()
	raw, ok := c.body[key]
	if !ok {
		t.Fatalf("captured request has no %s", key)
	}
	var v string
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("captured request %s: %v", key, err)
	}
	return v
}

// wireFields decodes an encoded body into its exact fields; every value must
// be a JSON string, so no ID becomes a number.
func wireFields(t *testing.T, body []byte) map[string]string {
	t.Helper()
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil || raw == nil {
		t.Fatalf("encoded body %q is not a JSON object: %v", body, err)
	}
	fields := map[string]string{}
	for key, value := range raw {
		var s *string
		if err := json.Unmarshal(value, &s); err != nil || s == nil {
			t.Fatalf("encoded %s = %s, want a JSON string", key, value)
		}
		fields[key] = *s
	}
	return fields
}

func capturedFields(t *testing.T, c mutationRequestCapture) map[string]string {
	t.Helper()
	fields := map[string]string{}
	for key := range c.body {
		fields[key] = c.field(t, key)
	}
	return fields
}

func TestEncodeMessageMutationRequestMatchesCaptures(t *testing.T) {
	for _, tc := range []struct {
		name string
		op   messageMutationOp
	}{
		{"00024-update.json", messageEdit},
		{"00037-delete-1.json", messageDelete},
		{"00038-delete-2.json", messageDelete},
	} {
		c := loadMutationRequestCapture(t, tc.name)
		req := messageMutationRequest{
			op:  tc.op,
			ref: surface.MessageRef{Conv: surface.Conversation{Channel: c.field(t, "channel")}, ID: c.field(t, "ts")},
		}
		if tc.op == messageEdit {
			req.text = c.field(t, "text")
		}
		wire, err := encodeMessageMutationRequest(req)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if wire.method != c.method {
			t.Errorf("%s: method = %q, want captured %q", tc.name, wire.method, c.method)
		}
		if got, want := wireFields(t, wire.body), capturedFields(t, c); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: body = %v, want captured %v", tc.name, got, want)
		}
	}
}

// The update capture edits a thread root, so its own ID equals the root. This
// labelled input variant addresses a reply in that thread, keeps the root in
// the conversation, and must still send the reply's own ID.
func TestEncodeMessageMutationRequestTargetsReplyNotRoot(t *testing.T) {
	c := loadMutationRequestCapture(t, "00024-update.json")
	channel, root := c.field(t, "channel"), c.field(t, "ts")
	const reply = "1000000009.409849" // the capture's latest_reply in that thread
	ref := surface.MessageRef{Conv: surface.Conversation{Channel: channel, Thread: root}, ID: reply}
	for _, req := range []messageMutationRequest{
		{op: messageEdit, ref: ref, text: "edited reply"},
		{op: messageDelete, ref: ref},
	} {
		wire, err := encodeMessageMutationRequest(req)
		if err != nil {
			t.Fatalf("op %d: %v", req.op, err)
		}
		fields := wireFields(t, wire.body)
		if fields["channel"] != channel || fields["ts"] != reply {
			t.Errorf("op %d: target = %q/%q, want %q/%q (the reply, not root %q)", req.op, fields["channel"], fields["ts"], channel, reply, root)
		}
		if _, ok := fields["thread_ts"]; ok {
			t.Errorf("op %d: body %v names the thread", req.op, fields)
		}
	}
}

// Labelled input variants: values pass through exactly, never trimmed,
// parsed, rounded or repaired.
func TestEncodeMessageMutationRequestKeepsValuesExact(t *testing.T) {
	ref := surface.MessageRef{Conv: surface.Conversation{Channel: " C0000000004 "}, ID: "1000000015.819929000"}
	for _, text := range []string{"  *new* text\n<@U0000000060> & `verbatim`  ", ""} {
		wire, err := encodeMessageMutationRequest(messageMutationRequest{op: messageEdit, ref: ref, text: text})
		if err != nil {
			t.Fatalf("edit %q: %v", text, err)
		}
		want := map[string]string{"channel": ref.Conv.Channel, "ts": ref.ID, "text": text}
		if wire.method != slackChatUpdate || !reflect.DeepEqual(wireFields(t, wire.body), want) {
			t.Errorf("edit %q: %s %s, want %s %v", text, wire.method, wire.body, slackChatUpdate, want)
		}
	}
	wire, err := encodeMessageMutationRequest(messageMutationRequest{op: messageDelete, ref: ref})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"channel": ref.Conv.Channel, "ts": ref.ID}
	if wire.method != slackChatDelete || !reflect.DeepEqual(wireFields(t, wire.body), want) {
		t.Errorf("delete: %s %s, want %s %v", wire.method, wire.body, slackChatDelete, want)
	}
}

// Labelled input variants that must produce no request.
func TestEncodeMessageMutationRequestRefusesInvalid(t *testing.T) {
	const (
		channel = "C0000000004"
		id      = "1000000015.819929"
		text    = "secret replacement"
	)
	ref := surface.MessageRef{Conv: surface.Conversation{Channel: channel}, ID: id}
	for name, req := range map[string]messageMutationRequest{
		"unknown op":            {op: messageMutationUnknown, ref: ref, text: text},
		"out-of-range op":       {op: messageDelete + 1, ref: ref},
		"edit without channel":  {op: messageEdit, ref: surface.MessageRef{Conv: surface.Conversation{Thread: id}, ID: id}, text: text},
		"delete without ID":     {op: messageDelete, ref: surface.MessageRef{Conv: surface.Conversation{Channel: channel, Thread: id}}},
		"delete with text":      {op: messageDelete, ref: ref, text: text},
		"delete with space":     {op: messageDelete, ref: ref, text: " "},
		"channel invalid UTF-8": {op: messageDelete, ref: surface.MessageRef{Conv: surface.Conversation{Channel: channel + "\xff"}, ID: id}},
		"ID invalid UTF-8":      {op: messageEdit, ref: surface.MessageRef{Conv: surface.Conversation{Channel: channel}, ID: id + "\xff"}, text: text},
		"text invalid UTF-8":    {op: messageEdit, ref: ref, text: text + "\xff"},
	} {
		wire, err := encodeMessageMutationRequest(req)
		if !errors.Is(err, errMessageMutationWire) {
			t.Errorf("%s: err = %v, want errMessageMutationWire", name, err)
		}
		if wire.method != "" || wire.body != nil {
			t.Errorf("%s: produced a request %s %s", name, wire.method, wire.body)
		}
		if err != nil {
			for _, leak := range []string{channel, id, text, slackChatUpdate, slackChatDelete} {
				if strings.Contains(err.Error(), leak) {
					t.Errorf("%s: diagnostic %q holds %q", name, err, leak)
				}
			}
		}
	}
}
