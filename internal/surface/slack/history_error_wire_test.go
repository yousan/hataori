package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

type historyErrorWireCapture struct {
	Request struct {
		Method string `json:"method"`
	} `json:"request"`
	Status int             `json:"status"`
	Body   json.RawMessage `json:"body"`
}

func loadHistoryErrorWireCapture(t *testing.T, name string) historyErrorWireCapture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "captures", "bot-2026-11-28", name))
	if err != nil {
		t.Fatal(err)
	}
	var c historyErrorWireCapture
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if c.Request.Method == "" || len(c.Body) == 0 {
		t.Fatalf("%s: capture lacks a method or body", name)
	}
	return c
}

// historyWireAllKinds lists every sentinel, so a test can check that an error
// carries exactly the expected one.
var historyWireAllKinds = []error{
	errHistoryWireTransport, errHistoryWireUnsupported, errHistoryWireStatus,
	errHistoryWireMalformed, errHistoryWireAPI, errHistoryWireThreadGone,
	errHistoryWireChannelGone, surface.ErrGone,
}

func checkHistoryWireKinds(t *testing.T, err error, want ...error) {
	t.Helper()
	if err == nil {
		t.Fatal("classified as success")
	}
	for _, kind := range historyWireAllKinds {
		wanted := false
		for _, w := range want {
			wanted = wanted || w == kind
		}
		if got := errors.Is(err, kind); got != wanted {
			t.Errorf("errors.Is(err, %q) = %v, want %v", kind, got, wanted)
		}
	}
}

// checkHistoryWireQuiet fails when the diagnostic repeats any part of what it
// was given. The forbidden strings are never printed.
func checkHistoryWireQuiet(t *testing.T, err error, forbidden ...string) {
	t.Helper()
	msg := err.Error()
	if len(msg) > 100 || !strings.HasPrefix(msg, "slack: history ") {
		t.Errorf("diagnostic is not one short fixed message (%d bytes)", len(msg))
	}
	for i, s := range forbidden {
		if s != "" && strings.Contains(msg, s) {
			t.Errorf("diagnostic reveals forbidden value #%d", i)
		}
	}
}

// historyWirePayloadStrings collects every string and key in a body, so the
// diagnostic can be checked against each of them.
func historyWirePayloadStrings(t *testing.T, body []byte) []string {
	t.Helper()
	var doc any
	if err := json.Unmarshal(body, &doc); err != nil {
		return []string{string(body)}
	}
	var out []string
	// Shorter strings ("ok", "ts") occur in ordinary English words.
	keep := func(s string) {
		if len(s) >= 6 {
			out = append(out, s)
		}
	}
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			for k, child := range v {
				keep(k)
				walk(child)
			}
		case []any:
			for _, child := range v {
				walk(child)
			}
		case string:
			keep(v)
		}
	}
	walk(doc)
	return out
}

func TestClassifyHistoryWireRecordedGone(t *testing.T) {
	for _, tc := range []struct {
		capture, method string
		kind            error
	}{
		{"00034-missing-thread.json", historyWireReplies, errHistoryWireThreadGone},
		{"00035-no-bot-history.json", historyWireHistory, errHistoryWireChannelGone},
	} {
		t.Run(tc.capture, func(t *testing.T) {
			c := loadHistoryErrorWireCapture(t, tc.capture)
			if c.Request.Method != tc.method || c.Status != 200 {
				t.Fatalf("capture is not the recorded %s HTTP 200 failure", tc.method)
			}
			err := classifyHistoryWire(c.Request.Method, c.Status, c.Body, nil)
			checkHistoryWireKinds(t, err, tc.kind, surface.ErrGone)
			checkHistoryWireQuiet(t, err, historyWirePayloadStrings(t, c.Body)...)
		})
	}
}

func TestClassifyHistoryWireRecordedSuccess(t *testing.T) {
	for _, name := range []string{
		"00030-replies-1.json", "00031-replies-2.json",
		"00032-history-1.json", "00033-history-2.json",
	} {
		t.Run(name, func(t *testing.T) {
			c := loadHistoryErrorWireCapture(t, name)
			if err := classifyHistoryWire(c.Request.Method, c.Status, c.Body, nil); err != nil {
				t.Fatalf("recorded success classified as failure: %v", err)
			}
		})
	}
}

// Adversarial: the recorded success bodies with their messages and paging
// replaced by values no decoder would accept. The classifier must still say
// success, because it does not read them.
func TestClassifyHistoryWireSuccessIgnoresContents(t *testing.T) {
	for _, name := range []string{"00030-replies-1.json", "00032-history-1.json"} {
		t.Run(name, func(t *testing.T) {
			c := loadHistoryErrorWireCapture(t, name)
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(c.Body, &fields); err != nil {
				t.Fatal(err)
			}
			fields["messages"] = json.RawMessage(`7`)
			fields["has_more"] = json.RawMessage(`"maybe"`)
			fields["response_metadata"] = json.RawMessage(`[null]`)
			body, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			if err := classifyHistoryWire(c.Request.Method, c.Status, body, nil); err != nil {
				t.Fatalf("success with odd contents classified as failure: %v", err)
			}
		})
	}
}

// replaceHistoryWireField returns body with one top-level field replaced
// (raw == nil deletes it), keeping every other recorded field.
func replaceHistoryWireField(t *testing.T, body json.RawMessage, key string, raw json.RawMessage) []byte {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	if raw == nil {
		delete(fields, key)
	} else {
		fields[key] = raw
	}
	out, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Every case here is adversarial, derived from the recordings: none of these
// bodies, statuses or method/error pairs was recorded from Slack.
func TestClassifyHistoryWireAdversarial(t *testing.T) {
	thread := loadHistoryErrorWireCapture(t, "00034-missing-thread.json")
	channel := loadHistoryErrorWireCapture(t, "00035-no-bot-history.json")
	success := loadHistoryErrorWireCapture(t, "00030-replies-1.json")
	cases := []struct {
		name   string
		method string
		status int
		body   []byte
		kind   error
	}{
		{"ok missing", historyWireReplies, 200, replaceHistoryWireField(t, thread.Body, "ok", nil), errHistoryWireMalformed},
		{"ok null", historyWireReplies, 200, replaceHistoryWireField(t, thread.Body, "ok", json.RawMessage(`null`)), errHistoryWireMalformed},
		{"ok as string", historyWireReplies, 200, replaceHistoryWireField(t, thread.Body, "ok", json.RawMessage(`"false"`)), errHistoryWireMalformed},
		{"ok as number", historyWireHistory, 200, replaceHistoryWireField(t, channel.Body, "ok", json.RawMessage(`0`)), errHistoryWireMalformed},
		{"error missing", historyWireReplies, 200, replaceHistoryWireField(t, thread.Body, "error", nil), errHistoryWireMalformed},
		{"error null", historyWireHistory, 200, replaceHistoryWireField(t, channel.Body, "error", json.RawMessage(`null`)), errHistoryWireMalformed},
		{"error empty", historyWireHistory, 200, replaceHistoryWireField(t, channel.Body, "error", json.RawMessage(`""`)), errHistoryWireMalformed},
		{"error not a string", historyWireReplies, 200, replaceHistoryWireField(t, thread.Body, "error", json.RawMessage(`["thread_not_found"]`)), errHistoryWireMalformed},
		{"ok true with error", historyWireReplies, 200, replaceHistoryWireField(t, success.Body, "error", json.RawMessage(`"thread_not_found"`)), errHistoryWireMalformed},
		{"truncated gone", historyWireReplies, 200, thread.Body[:len(thread.Body)-2], errHistoryWireMalformed},
		{"truncated success", historyWireReplies, 200, success.Body[:len(success.Body)/2], errHistoryWireMalformed},
		{"trailing data", historyWireHistory, 200, append(bytes.Clone(channel.Body), []byte(` {"ok":true}`)...), errHistoryWireMalformed},
		{"empty body", historyWireReplies, 200, nil, errHistoryWireMalformed},
		{"null body", historyWireReplies, 200, []byte(`null`), errHistoryWireMalformed},
		{"array body", historyWireHistory, 200, []byte(`[` + string(channel.Body) + `]`), errHistoryWireMalformed},
		{"html body", historyWireHistory, 200, []byte(`<html>channel_not_found</html>`), errHistoryWireMalformed},
		{"replies channel_not_found", historyWireReplies, 200, channel.Body, errHistoryWireAPI},
		{"history thread_not_found", historyWireHistory, 200, thread.Body, errHistoryWireAPI},
		{"unrelated replies failure", historyWireReplies, 200, replaceHistoryWireField(t, thread.Body, "error", json.RawMessage(`"ratelimited"`)), errHistoryWireAPI},
		{"unrelated history failure", historyWireHistory, 200, replaceHistoryWireField(t, channel.Body, "error", json.RawMessage(`"invalid_auth"`)), errHistoryWireAPI},
		{"code differs in case", historyWireReplies, 200, replaceHistoryWireField(t, thread.Body, "error", json.RawMessage(`"Thread_Not_Found"`)), errHistoryWireAPI},
		{"gone body on 404", historyWireReplies, 404, thread.Body, errHistoryWireStatus},
		{"gone body on 500", historyWireHistory, 500, channel.Body, errHistoryWireStatus},
		{"success body on 429", historyWireReplies, 429, success.Body, errHistoryWireStatus},
		{"unsupported method gone", "conversations.info", 200, channel.Body, errHistoryWireUnsupported},
		{"unsupported method success", "chat.postMessage", 200, success.Body, errHistoryWireUnsupported},
		{"empty method", "", 200, thread.Body, errHistoryWireUnsupported},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := classifyHistoryWire(tc.method, tc.status, tc.body, nil)
			checkHistoryWireKinds(t, err, tc.kind)
			checkHistoryWireQuiet(t, err, append(historyWirePayloadStrings(t, tc.body), string(tc.body), tc.method)...)
		})
	}
}

func TestClassifyHistoryWireTransport(t *testing.T) {
	thread := loadHistoryErrorWireCapture(t, "00034-missing-thread.json")
	channel := loadHistoryErrorWireCapture(t, "00035-no-bot-history.json")
	// A marker standing in for a credential in the cause's text; it is not
	// token-shaped, so secret scanners do not mistake it for one.
	const secret = "cause-credential-marker-2533"
	for _, tc := range []struct {
		name  string
		cause error
	}{
		{"deadline", context.DeadlineExceeded},
		{"canceled", context.Canceled},
		{"connection", errors.New("dial example.invalid: " + secret)},
	} {
		for _, c := range []historyErrorWireCapture{thread, channel} {
			t.Run(tc.name+" "+c.Request.Method, func(t *testing.T) {
				// A recorded gone body beside a transport failure must not
				// turn the failure into gone.
				err := classifyHistoryWire(c.Request.Method, c.Status, c.Body, tc.cause)
				checkHistoryWireKinds(t, err, errHistoryWireTransport)
				if !errors.Is(err, tc.cause) {
					t.Error("transport cause is not matchable")
				}
				checkHistoryWireQuiet(t, err, secret, tc.cause.Error())
			})
		}
	}
}
