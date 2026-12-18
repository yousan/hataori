package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// The reaction recordings are real captures read in place. The other-method
// refusal stands in for an error code the reaction captures lack. Every other
// body in this file is an explicitly labelled in-memory corruption of one of
// them, never an invented Slack answer.
const (
	captureReactionAdd       = "00027-reaction-add.json"
	captureReactionDuplicate = "00028-reaction-duplicate.json"
	captureReactionRemove    = "00029-reaction-remove.json"
	captureOtherRefusal      = "00035-no-bot-history.json"
)

// reactionCapture is one captured exchange: the request as sent and the
// answer as read.
type reactionCapture struct {
	method  string
	request []byte
	message surface.MessageRef
	name    string
	resp    lampReactionResponse
}

func loadReactionCapture(t *testing.T, name string) reactionCapture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "captures", "bot-2026-11-28", name))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Request struct {
			Method string          `json:"method"`
			Body   json.RawMessage `json:"body"`
		} `json:"request"`
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var request bytes.Buffer
	if err := json.Compact(&request, record.Request.Body); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var body bytes.Buffer
	if err := json.Compact(&body, record.Body); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var fields struct {
		Channel   string `json:"channel"`
		Timestamp string `json:"timestamp"`
		Name      string `json:"name"`
	}
	if err := json.Unmarshal(record.Request.Body, &fields); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if record.Status == 0 || body.Len() == 0 {
		t.Fatalf("%s: capture lacks its response", name)
	}
	return reactionCapture{
		method:  record.Request.Method,
		request: request.Bytes(),
		message: surface.MessageRef{Conv: surface.Conversation{Channel: fields.Channel}, ID: fields.Timestamp},
		name:    fields.Name,
		resp:    lampReactionResponse{status: record.Status, body: body.Bytes()},
	}
}

// capturedLampIntent is the single write a captured request makes. The
// status is the caller's choice; the reaction name comes from the capture.
func capturedLampIntent(t *testing.T, c reactionCapture) lampIntent {
	t.Helper()
	switch c.method {
	case lampAddMethod:
		return lampIntent{Message: c.message, Status: surface.Working, Add: true}
	case lampRemoveMethod:
		return lampIntent{Message: c.message, Status: surface.Working}
	}
	t.Fatalf("method %q is not a reaction write", c.method)
	return lampIntent{}
}

// applyCapturedLamp runs the write req's capture made through applyLamps,
// checks every request it encodes against the capture, and answers each with
// resp. It returns the writes made.
func applyCapturedLamp(t *testing.T, req reactionCapture, resp lampReactionResponse, maxAttempts int) ([]lampIntent, lampReport, error) {
	t.Helper()
	intent := capturedLampIntent(t, req)
	desired, observed := surface.Working, []lampObservation(nil)
	if !intent.Add {
		desired = surface.NoStatus
		observed = []lampObservation{{Message: req.message, Status: intent.Status, Owned: true}}
	}
	var writes []lampIntent
	write := func(_ context.Context, got lampIntent) (lampOutcome, error) {
		writes = append(writes, got)
		wire, err := encodeLampReaction(got, req.name)
		if err != nil || wire.method != req.method || !bytes.Equal(wire.body, req.request) {
			t.Errorf("encoded %s %s, %v; want the captured %s %s", wire.method, wire.body, err, req.method, req.request)
		}
		return classifyLampReaction(got, resp)
	}
	exec := lampExecution{admission: &recordingAdmission{}, maxAttempts: maxAttempts, write: write}
	report, err := applyLamps(context.Background(), exec, req.message, desired, observed)
	return writes, report, err
}

func TestLampReactionEncodesCapturedRequests(t *testing.T) {
	for _, name := range []string{captureReactionAdd, captureReactionRemove} {
		c := loadReactionCapture(t, name)
		intent := capturedLampIntent(t, c)
		wire, err := encodeLampReaction(intent, c.name)
		if err != nil || wire.method != c.method || !bytes.Equal(wire.body, c.request) {
			t.Fatalf("%s: encoded %s %s, %v; want %s %s", name, wire.method, wire.body, err, c.method, c.request)
		}
		// A reply is addressed by its own ID: the thread is never sent.
		threaded := intent
		threaded.Message.Conv.Thread = "thread"
		if got, err := encodeLampReaction(threaded, c.name); err != nil || !reflect.DeepEqual(got, wire) {
			t.Fatalf("%s in a thread: encoded %s %s, %v", name, got.method, got.body, err)
		}
	}
}

func TestLampReactionEncodeRefusesIncompleteWrites(t *testing.T) {
	c := loadReactionCapture(t, captureReactionAdd)
	valid := capturedLampIntent(t, c)
	for _, tc := range []struct {
		name   string
		change func(*lampIntent, *string)
	}{
		{"no status", func(i *lampIntent, _ *string) { i.Status = surface.NoStatus }},
		{"unknown status", func(i *lampIntent, _ *string) { i.Status = surface.Failed + 1 }},
		{"no channel", func(i *lampIntent, _ *string) { i.Message.Conv.Channel = "" }},
		{"no message", func(i *lampIntent, _ *string) { i.Message.ID = "" }},
		{"no name", func(_ *lampIntent, n *string) { *n = "" }},
		{"invalid channel", func(i *lampIntent, _ *string) { i.Message.Conv.Channel += "\xff" }},
		{"invalid message", func(i *lampIntent, _ *string) { i.Message.ID += "\xff" }},
		{"invalid name", func(_ *lampIntent, n *string) { *n += "\xff" }},
	} {
		intent, name := valid, c.name
		tc.change(&intent, &name)
		wire, err := encodeLampReaction(intent, name)
		if !errors.Is(err, errLampReactionWire) || !reflect.DeepEqual(wire, lampReactionWire{}) {
			t.Errorf("%s: = %+v, %v; want no request", tc.name, wire, err)
		}
	}
}

func TestLampReactionCapturedAnswersConfirm(t *testing.T) {
	for _, tc := range []struct {
		request, answer string
		want            lampOutcomeState
	}{
		{captureReactionAdd, captureReactionAdd, lampOutcomeApplied},
		{captureReactionRemove, captureReactionRemove, lampOutcomeApplied},
		{captureReactionDuplicate, captureReactionDuplicate, lampOutcomeAlreadyPresent},
	} {
		req := loadReactionCapture(t, tc.request)
		resp := loadReactionCapture(t, tc.answer).resp
		intent := capturedLampIntent(t, req)
		outcome, err := classifyLampReaction(intent, resp)
		if err != nil || outcome != (lampOutcome{intent: intent, state: tc.want}) {
			t.Fatalf("%s: = %+v, %v; want state %d", tc.answer, outcome, err, tc.want)
		}
		writes, report, err := applyCapturedLamp(t, req, resp, 3)
		if err != nil {
			t.Fatalf("%s: applyLamps = %v", tc.answer, err)
		}
		want := []lampIntent{intent}
		if !reflect.DeepEqual(writes, want) {
			t.Fatalf("%s: writes = %+v, want %+v", tc.answer, writes, want)
		}
		checkLampReport(t, report, want, nil)
	}
}

func TestLampReactionUncertainAnswersWriteOnce(t *testing.T) {
	add := loadReactionCapture(t, captureReactionAdd)
	remove := loadReactionCapture(t, captureReactionRemove)
	duplicate := loadReactionCapture(t, captureReactionDuplicate)
	refusal := loadReactionCapture(t, captureOtherRefusal)

	// In-memory corruptions of captured bodies, not captures.
	truncated := add.resp
	truncated.body = add.resp.body[:len(add.resp.body)-1]
	duplicateOK := duplicate.resp
	duplicateOK.body = append([]byte(`{"ok":true,`), duplicate.resp.body[1:]...)
	caseVariant := add.resp
	caseVariant.body = append([]byte(`{"OK":false,`), add.resp.body[1:]...)
	okAndError := add.resp
	okAndError.body = bytes.Join([][]byte{bytes.TrimSuffix(add.resp.body, []byte("}")), duplicate.resp.body[len(`{"ok":false,`):]}, []byte(","))
	stringOK := add.resp
	stringOK.body = bytes.Replace(add.resp.body, []byte("true"), []byte(`"true"`), 1)
	stringRefusal := duplicate.resp
	stringRefusal.body = bytes.Replace(duplicate.resp.body, []byte("false"), []byte(`"false"`), 1)
	trailing := add.resp
	trailing.body = append(append([]byte{}, add.resp.body...), add.resp.body...)
	otherStatus := add.resp
	otherStatus.status = 500

	for _, tc := range []struct {
		name string
		req  reactionCapture
		resp lampReactionResponse
	}{
		{"unknown error on add", add, refusal.resp},
		{"unknown error on remove", remove, refusal.resp},
		{"already_reacted on remove", remove, duplicate.resp},
		{"truncated body", add, truncated},
		{"duplicate ok", add, duplicateOK},
		{"case variant of ok", add, caseVariant},
		{"ok and an error", add, okAndError},
		{"string ok", add, stringOK},
		{"already_reacted with string ok", add, stringRefusal},
		{"trailing data", add, trailing},
		{"another HTTP status", add, otherStatus},
		{"transport error", add, lampReactionResponse{err: errors.New("connection reset")}},
		{"transport error on remove", remove, lampReactionResponse{err: errors.New("connection reset")}},
		{"canceled read", add, lampReactionResponse{err: context.Canceled}},
	} {
		intent := capturedLampIntent(t, tc.req)
		outcome, err := classifyLampReaction(intent, tc.resp)
		if outcome != (lampOutcome{intent: intent, state: lampOutcomeUncertain}) || !errors.Is(err, errLampReactionUncertain) {
			t.Errorf("%s: = %+v, %v; want uncertain", tc.name, outcome, err)
		}
		if err != nil {
			for _, leak := range []string{tc.req.name, tc.req.message.Conv.Channel, tc.req.message.ID, slackAlreadyReacted, "channel_not_found"} {
				if strings.Contains(err.Error(), leak) {
					t.Errorf("%s: diagnostic %q holds request or service text", tc.name, err)
				}
			}
		}
		writes, report, err := applyCapturedLamp(t, tc.req, tc.resp, 3)
		if len(writes) != 1 {
			t.Errorf("%s: %d writes, want exactly 1", tc.name, len(writes))
		}
		if !errors.Is(err, errLampIncomplete) || !errors.Is(err, errLampReactionUncertain) {
			t.Errorf("%s: applyLamps = %v, want incomplete and uncertain", tc.name, err)
		}
		checkLampReport(t, report, nil, []lampIntent{intent})
	}

	// A canceled read keeps its cause so the caller can tell it apart.
	intent := capturedLampIntent(t, add)
	if _, err := classifyLampReaction(intent, lampReactionResponse{err: context.Canceled}); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled read: err = %v, want context.Canceled kept", err)
	}
}
