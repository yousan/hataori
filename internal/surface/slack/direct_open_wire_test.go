package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The recorded conversations.open exchanges. Each is used in place, unchanged.
var directOpenWireCaptures = []string{
	"bot-2026-11-28/00003-open-dm.json",
	"ack-2026-11-28/00003-open-dm.json",
	"webhooks-2026-11-28/00003-open-dm.json",
	"person-2026-11-28/00003-open-dm.json",
	"formats-2026-11-28/00003-open-dm.json",
}

// directOpenWireCapture is one recorded exchange: the request form body, the
// response status and body exactly as stored, and the values the response
// carried, read independently of the decoder under test.
type directOpenWireCapture struct {
	requestBody map[string]string
	result      directOpenHTTPResult
	channel     string
	noOp        bool
	alreadyOpen bool
}

func loadDirectOpenWireCapture(t *testing.T, name string) directOpenWireCapture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "captures", name))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Request struct {
			Method string            `json:"method"`
			Body   map[string]string `json:"body"`
		} `json:"request"`
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if record.Request.Method != directOpenWireMethod || len(record.Body) == 0 {
		t.Fatalf("%s is not a recorded %s exchange", name, directOpenWireMethod)
	}
	var body struct {
		NoOp        bool `json:"no_op"`
		AlreadyOpen bool `json:"already_open"`
		Channel     struct {
			ID string `json:"id"`
		} `json:"channel"`
	}
	if err := json.Unmarshal(record.Body, &body); err != nil || body.Channel.ID == "" {
		t.Fatalf("%s: recorded body has no channel id: %v", name, err)
	}
	return directOpenWireCapture{
		requestBody: record.Request.Body,
		result:      directOpenHTTPResult{Status: record.Status, Body: record.Body},
		channel:     body.Channel.ID,
		noOp:        body.NoOp,
		alreadyOpen: body.AlreadyOpen,
	}
}

func (c directOpenWireCapture) user(t *testing.T) string {
	t.Helper()
	user := c.requestBody["users"]
	if user == "" || len(c.requestBody) != 1 {
		t.Fatalf("recorded request body is not one users parameter: %d fields", len(c.requestBody))
	}
	return user
}

func (c directOpenWireCapture) request(t *testing.T) directOpenWireRequest {
	t.Helper()
	req, err := encodeDirectOpenRequest(c.user(t))
	if err != nil {
		t.Fatal(err)
	}
	return req
}

// directOpenWireMutate applies one labelled change to a decoded copy of a
// captured body. Numbers stay json.Number.
func directOpenWireMutate(t *testing.T, body []byte, change func(top map[string]any)) []byte {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var top map[string]any
	if err := dec.Decode(&top); err != nil {
		t.Fatal(err)
	}
	change(top)
	out, err := json.Marshal(top)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func directOpenWireChannelObject(top map[string]any) map[string]any {
	return top["channel"].(map[string]any)
}

func requireDirectOpenRefused(t *testing.T, label string, req directOpenWireRequest, result directOpenHTTPResult, want error, leaks ...string) {
	t.Helper()
	got, err := decodeDirectOpenResponse(req, result)
	if !errors.Is(err, want) || got != (directOpenWireResult{}) {
		t.Fatalf("%s: got %+v, %v; want no result and %v", label, got, err, want)
	}
	text := err.Error()
	for _, leak := range append(leaks, req.user) {
		if leak != "" && strings.Contains(text, leak) {
			t.Fatalf("%s: error %q echoes %q", label, text, leak)
		}
	}
}

func TestDirectOpenWireEncodesRecordedRequest(t *testing.T) {
	for _, name := range directOpenWireCaptures {
		capture := loadDirectOpenWireCapture(t, name)
		req := capture.request(t)
		want := url.Values{}
		for key, value := range capture.requestBody {
			want.Set(key, value)
		}
		if got := req.form(); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: form %v, want the recorded body %v", name, got, want)
		}
	}
}

func TestDirectOpenWireRequestKeepsExactUserAndRefusesLists(t *testing.T) {
	for _, user := range []string{"U0000000059", " U0000000059", "u0000000059 ", "W0000000001", "not-an-id"} {
		req, err := encodeDirectOpenRequest(user)
		if err != nil || req.form().Get("users") != user || len(req.form()) != 1 || len(req.form()["users"]) != 1 {
			t.Fatalf("%q: got %v, %v; want the exact value as the only users parameter", user, req.form(), err)
		}
	}
	for _, c := range []struct{ label, user string }{
		{"empty", ""},
		{"two users", "U0000000059,U0000000060"},
		{"trailing separator", "U0000000059,"},
		{"lone separator", ","},
		{"invalid UTF-8", "U00000\xff"},
	} {
		req, err := encodeDirectOpenRequest(c.user)
		if !errors.Is(err, errDirectOpenUser) || req != (directOpenWireRequest{}) {
			t.Fatalf("%s: got %+v, %v; want a refusal", c.label, req, err)
		}
		if c.user != "" && strings.Contains(err.Error(), c.user) {
			t.Fatalf("%s: error %q echoes the user", c.label, err)
		}
	}
}

func TestDirectOpenWireCapturedSuccessYieldsObservedFieldsOnly(t *testing.T) {
	seen := map[[2]bool]bool{}
	for _, name := range directOpenWireCaptures {
		capture := loadDirectOpenWireCapture(t, name)
		got, err := decodeDirectOpenResponse(capture.request(t), capture.result)
		want := directOpenWireResult{
			Channel:     capture.channel,
			NoOp:        directOpenWireFlag{Present: true, Value: capture.noOp},
			AlreadyOpen: directOpenWireFlag{Present: true, Value: capture.alreadyOpen},
		}
		if err != nil || got != want {
			t.Fatalf("%s: got %+v, %v; want %+v", name, got, err, want)
		}
		seen[[2]bool{capture.noOp, capture.alreadyOpen}] = true
	}
	// Both recorded outcomes, a fresh open and an already open one, decode.
	if !seen[[2]bool{false, false}] || !seen[[2]bool{true, true}] {
		t.Fatalf("captures cover %v; want both a fresh and an already open conversation", seen)
	}
}

// The response carries no user, workspace or direct-conversation evidence, so
// the result has no place for any of it: such facts cannot be filled in here
// from the channel ID's prefix or from no_op/already_open.
func TestDirectOpenWireResultCarriesNoIdentityOrDirectEvidence(t *testing.T) {
	typ := reflect.TypeOf(directOpenWireResult{})
	var fields []string
	for i := range typ.NumField() {
		fields = append(fields, typ.Field(i).Name)
	}
	if want := []string{"Channel", "NoOp", "AlreadyOpen"}; !reflect.DeepEqual(fields, want) {
		t.Fatalf("result fields %v; want only the observed %v", fields, want)
	}
	if reflect.TypeOf(directOpenWireFlag{}).NumField() != 2 {
		t.Fatal("observed flags must hold only presence and value")
	}

	capture := loadDirectOpenWireCapture(t, "bot-2026-11-28/00003-open-dm.json")
	req := capture.request(t)
	got, err := decodeDirectOpenResponse(req, capture.result)
	if err != nil {
		t.Fatal(err)
	}
	if text := fmt.Sprintf("%+v", got); strings.Contains(text, capture.user(t)) {
		t.Fatalf("result %s names the requested user, which the response does not echo", text)
	}

	// A channel ID without the direct-message prefix decodes the same way:
	// the prefix is neither checked nor turned into evidence.
	for _, id := range []string{"C0000000001", "G0000000001", "opaque"} {
		body := directOpenWireMutate(t, capture.result.Body, func(top map[string]any) {
			directOpenWireChannelObject(top)["id"] = id
		})
		got, err := decodeDirectOpenResponse(req, directOpenHTTPResult{Status: http.StatusOK, Body: body})
		if err != nil || got.Channel != id || got.NoOp != capture.resultFlags().NoOp || got.AlreadyOpen != capture.resultFlags().AlreadyOpen {
			t.Fatalf("channel %q: got %+v, %v; want the ID as observed", id, got, err)
		}
	}

	// Absent flags stay absent rather than defaulting to an observed false.
	body := directOpenWireMutate(t, capture.result.Body, func(top map[string]any) {
		delete(top, "no_op")
		delete(top, "already_open")
	})
	got, err = decodeDirectOpenResponse(req, directOpenHTTPResult{Status: http.StatusOK, Body: body})
	if err != nil || got != (directOpenWireResult{Channel: capture.channel}) {
		t.Fatalf("without flags: got %+v, %v; want only the channel", got, err)
	}
}

func (c directOpenWireCapture) resultFlags() directOpenWireResult {
	return directOpenWireResult{
		NoOp:        directOpenWireFlag{Present: true, Value: c.noOp},
		AlreadyOpen: directOpenWireFlag{Present: true, Value: c.alreadyOpen},
	}
}

func TestDirectOpenWireRefusesInvalidRequest(t *testing.T) {
	capture := loadDirectOpenWireCapture(t, "bot-2026-11-28/00003-open-dm.json")
	for _, c := range []struct {
		label string
		req   directOpenWireRequest
	}{
		{"zero request", directOpenWireRequest{}},
		{"list request built directly", directOpenWireRequest{user: "U0000000059,U0000000060"}},
	} {
		requireDirectOpenRefused(t, c.label, c.req, capture.result, errDirectOpenUser)
	}
}

func TestDirectOpenWireRefusesFailedTransportAndStatus(t *testing.T) {
	capture := loadDirectOpenWireCapture(t, "bot-2026-11-28/00003-open-dm.json")
	req := capture.request(t)
	const serviceText = "dial tcp: lookup slack.com: no such host"

	requireDirectOpenRefused(t, "transport failure with the recorded body", req,
		directOpenHTTPResult{Err: errors.New(serviceText), Status: http.StatusOK, Body: capture.result.Body},
		errDirectOpenTransport, serviceText, capture.channel)
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		result := directOpenHTTPResult{Err: fmt.Errorf("%s: %w", serviceText, cause)}
		requireDirectOpenRefused(t, cause.Error(), req, result, errDirectOpenTransport, serviceText)
		if _, err := decodeDirectOpenResponse(req, result); !errors.Is(err, cause) {
			t.Fatalf("%v: got %v; want the context cause kept", cause, err)
		}
	}
	for _, status := range []int{0, http.StatusCreated, http.StatusTooManyRequests, http.StatusInternalServerError} {
		requireDirectOpenRefused(t, fmt.Sprintf("HTTP %d with the recorded body", status), req,
			directOpenHTTPResult{Status: status, Body: capture.result.Body}, errDirectOpenStatus, capture.channel)
	}
}

func TestDirectOpenWireRefusesLabelledCorruptions(t *testing.T) {
	capture := loadDirectOpenWireCapture(t, "bot-2026-11-28/00003-open-dm.json")
	req := capture.request(t)
	recorded := capture.result.Body
	mutate := func(change func(top map[string]any)) []byte {
		return directOpenWireMutate(t, recorded, change)
	}
	channel := func(change func(ch map[string]any)) []byte {
		return mutate(func(top map[string]any) { change(directOpenWireChannelObject(top)) })
	}
	const serviceCode = "user_not_found"
	trimmed := bytes.TrimSpace(recorded)
	inner := string(trimmed[1 : len(trimmed)-1])

	for _, c := range []struct {
		label string
		body  []byte
		want  error
	}{
		// API success is required; HTTP 200 alone is not enough.
		{"ok removed", mutate(func(top map[string]any) { delete(top, "ok") }), errDirectOpenRejected},
		{"ok false", mutate(func(top map[string]any) { top["ok"] = false }), errDirectOpenRejected},
		{"ok as string", mutate(func(top map[string]any) { top["ok"] = "true" }), errDirectOpenRejected},
		{"ok as number", mutate(func(top map[string]any) { top["ok"] = json.Number("1") }), errDirectOpenRejected},
		{"ok null", mutate(func(top map[string]any) { top["ok"] = nil }), errDirectOpenRejected},
		{"service error", []byte(`{"ok":false,"error":"` + serviceCode + `"}`), errDirectOpenRejected},
		{"ok false with channel", mutate(func(top map[string]any) { top["ok"] = false; top["error"] = serviceCode }), errDirectOpenRejected},
		{"ok true with error", mutate(func(top map[string]any) { top["error"] = serviceCode }), errDirectOpenRejected},
		{"ok true with null error", mutate(func(top map[string]any) { top["error"] = nil }), errDirectOpenRejected},

		// A channel identity is required.
		{"channel removed", mutate(func(top map[string]any) { delete(top, "channel") }), errDirectOpenIdentity},
		{"channel id removed", channel(func(ch map[string]any) { delete(ch, "id") }), errDirectOpenIdentity},
		{"channel id empty", channel(func(ch map[string]any) { ch["id"] = "" }), errDirectOpenIdentity},
		{"channel id number", channel(func(ch map[string]any) { ch["id"] = json.Number("6") }), errDirectOpenIdentity},
		{"channel id null", channel(func(ch map[string]any) { ch["id"] = nil }), errDirectOpenIdentity},
		{"channel id object", channel(func(ch map[string]any) { ch["id"] = map[string]any{"id": capture.channel} }), errDirectOpenIdentity},
		{"channel as string", mutate(func(top map[string]any) { top["channel"] = capture.channel }), errDirectOpenMalformed},
		{"channel null", mutate(func(top map[string]any) { top["channel"] = nil }), errDirectOpenMalformed},
		{"channel as array", mutate(func(top map[string]any) { top["channel"] = []any{map[string]any{"id": capture.channel}} }), errDirectOpenMalformed},

		// Optional flags, where present, must be booleans.
		{"no_op as string", mutate(func(top map[string]any) { top["no_op"] = "false" }), errDirectOpenMalformed},
		{"already_open null", mutate(func(top map[string]any) { top["already_open"] = nil }), errDirectOpenMalformed},

		// One complete, unambiguous object and nothing else.
		{"duplicate ok", []byte(`{"ok":false,` + inner + `}`), errDirectOpenMalformed},
		{"duplicate channel", []byte(`{` + inner + `,"channel":{"id":"D0000000099"}}`), errDirectOpenMalformed},
		{"duplicate channel id", []byte(`{"ok":true,"channel":{"id":"` + capture.channel + `","id":"D0000000099"}}`), errDirectOpenMalformed},
		{"duplicate flag", []byte(`{"no_op":true,` + inner + `}`), errDirectOpenMalformed},
		{"trailing object", append(append([]byte{}, recorded...), `{}`...), errDirectOpenMalformed},
		{"trailing text", append(append([]byte{}, recorded...), `x`...), errDirectOpenMalformed},
		{"truncated", recorded[:len(recorded)-1], errDirectOpenMalformed},
		{"empty body", nil, errDirectOpenMalformed},
		{"array", []byte(`[` + string(recorded) + `]`), errDirectOpenMalformed},
		{"null", []byte(`null`), errDirectOpenMalformed},
		{"invalid UTF-8", append([]byte(`{"x":"\xff",`), recorded[1:]...), errDirectOpenMalformed},
	} {
		requireDirectOpenRefused(t, c.label, req, directOpenHTTPResult{Status: http.StatusOK, Body: c.body},
			c.want, serviceCode, capture.channel, "D0000000099")
	}
}
