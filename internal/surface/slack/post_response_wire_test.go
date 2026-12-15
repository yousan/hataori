package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// postAckCapture is one recorded chat.postMessage exchange: the target the
// request named, and the response status and body exactly as stored.
type postAckCapture struct {
	pending surface.Conversation
	result  postHTTPResult
}

func loadPostAckCapture(t *testing.T, name string) postAckCapture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "captures", name))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Request struct {
			Method string `json:"method"`
			Body   struct {
				Channel  string `json:"channel"`
				ThreadTS string `json:"thread_ts"`
			} `json:"body"`
		} `json:"request"`
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if record.Request.Method != "chat.postMessage" || record.Request.Body.Channel == "" || len(record.Body) == 0 {
		t.Fatalf("%s is not a recorded chat.postMessage exchange", name)
	}
	return postAckCapture{
		pending: surface.Conversation{Channel: record.Request.Body.Channel, Thread: record.Request.Body.ThreadTS},
		result:  postHTTPResult{Status: record.Status, Body: record.Body},
	}
}

// postAckMutate applies one labelled change to a decoded copy of a captured
// body. Numbers stay json.Number, so no other value passes through float64.
func postAckMutate(t *testing.T, body []byte, change func(top map[string]any)) []byte {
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

func postAckMessage(top map[string]any) map[string]any { return top["message"].(map[string]any) }

// Every message text in the captures carries this prefix; no error may echo it.
const postAckCapturedText = "[hataori test]"

func requirePostAckRefused(t *testing.T, label string, pending surface.Conversation, result postHTTPResult, want error, leaks ...string) {
	t.Helper()
	ref, err := decodePostAcknowledgement(pending, result)
	if !errors.Is(err, want) || ref != (surface.MessageRef{}) {
		t.Fatalf("%s: got %+v, %v; want no reference and %v", label, ref, err, want)
	}
	text := err.Error()
	for _, leak := range append(leaks, postAckCapturedText, pending.Channel) {
		if leak != "" && strings.Contains(text, leak) {
			t.Fatalf("%s: error %q echoes %q", label, text, leak)
		}
	}
}

func TestPostAckCapturedSuccessYieldsExactReference(t *testing.T) {
	for _, c := range []struct{ file, ts string }{
		{"bot-2026-11-28/00006-post-text.json", "1000000002.464549"},
		{"bot-2026-11-28/00009-post-markdown.json", "1000000003.840689"},
		{"bot-2026-11-28/00012-post-metadata.json", "1000000005.238849"},
		{"bot-2026-11-28/00015-post-thread-0.json", "1000000006.615329"},
		{"bot-2026-11-28/00018-post-thread-1.json", "1000000008.012749"},
		{"bot-2026-11-28/00021-post-thread-2.json", "1000000009.409849"},
		{"formats-2026-11-28/00009-format-channel-plain.json", "1000000003.863669"},
		{"formats-2026-11-28/00012-format-channel-markdown.json", "1000000005.248549"},
		{"formats-2026-11-28/00015-format-channel-metadata.json", "1000000006.627819"},
		{"formats-2026-11-28/00018-format-channel-buttons.json", "1000000008.000409"},
		{"formats-2026-11-28/00021-format-thread-plain.json", "1000000009.370349"},
		{"formats-2026-11-28/00024-format-thread-markdown.json", "1000000010.764869"},
		{"formats-2026-11-28/00027-format-thread-metadata.json", "1000000012.152219"},
		{"formats-2026-11-28/00030-format-thread-buttons.json", "1000000013.552179"},
	} {
		capture := loadPostAckCapture(t, c.file)
		ref, err := decodePostAcknowledgement(capture.pending, capture.result)
		want := surface.MessageRef{Conv: capture.pending, ID: c.ts}
		if err != nil || ref != want {
			t.Fatalf("%s: got %+v, %v; want %+v", c.file, ref, err, want)
		}
	}
}

// Regression for the API success check: the captured overlong markdown post
// failed with HTTP 200, so the status alone must not accept it.
func TestPostAckRefusesAPIFailureDespiteStatus200(t *testing.T) {
	capture := loadPostAckCapture(t, "bot-2026-11-28/00064-overlong-markdown.json")
	if capture.result.Status != http.StatusOK {
		t.Fatalf("capture status %d, want 200", capture.result.Status)
	}
	requirePostAckRefused(t, "overlong markdown", capture.pending, capture.result, errPostAckRejected, "msg_too_long")

	success := loadPostAckCapture(t, "bot-2026-11-28/00012-post-metadata.json")
	for label, change := range map[string]func(map[string]any){
		"ok false":  func(top map[string]any) { top["ok"] = false },
		"ok string": func(top map[string]any) { top["ok"] = "true" },
		"ok null":   func(top map[string]any) { top["ok"] = nil },
		"ok absent": func(top map[string]any) { delete(top, "ok") },
		"ok with error": func(top map[string]any) {
			top["error"] = "msg_too_long"
		},
		"ok key case": func(top map[string]any) {
			delete(top, "ok")
			top["OK"] = true
		},
	} {
		body := postAckMutate(t, success.result.Body, change)
		requirePostAckRefused(t, label, success.pending, postHTTPResult{Status: http.StatusOK, Body: body}, errPostAckRejected, "msg_too_long", "1000000005.238849")
	}
}

// Regression for target matching: a well-formed success for another channel,
// another root or another top-level position is not this pending post.
func TestPostAckRefusesMismatchedTarget(t *testing.T) {
	reply := loadPostAckCapture(t, "bot-2026-11-28/00015-post-thread-0.json")
	channel := loadPostAckCapture(t, "bot-2026-11-28/00012-post-metadata.json")
	other := "C0000000999"
	otherRoot := "1000000001.000001"

	for label, c := range map[string]struct {
		pending surface.Conversation
		body    []byte
	}{
		"reply pending other channel":  {surface.Conversation{Channel: other, Thread: reply.pending.Thread}, reply.result.Body},
		"reply pending other root":     {surface.Conversation{Channel: reply.pending.Channel, Thread: otherRoot}, reply.result.Body},
		"reply pending channel itself": {surface.Conversation{Channel: reply.pending.Channel}, reply.result.Body},
		"channel pending other channel": {
			surface.Conversation{Channel: other}, channel.result.Body,
		},
		"channel post pending a root": {
			surface.Conversation{Channel: channel.pending.Channel, Thread: otherRoot}, channel.result.Body,
		},
		"pending root is the posted ts": {
			surface.Conversation{Channel: reply.pending.Channel, Thread: "1000000006.615329"},
			postAckMutate(t, reply.result.Body, func(top map[string]any) { postAckMessage(top)["thread_ts"] = "1000000006.615329" }),
		},
		"reply body other channel": {reply.pending, postAckMutate(t, reply.result.Body, func(top map[string]any) { top["channel"] = other })},
		"reply message other root": {reply.pending, postAckMutate(t, reply.result.Body, func(top map[string]any) {
			postAckMessage(top)["thread_ts"] = otherRoot
		})},
		"reply message ts disagrees": {reply.pending, postAckMutate(t, reply.result.Body, func(top map[string]any) {
			postAckMessage(top)["ts"] = "1000000006.615330"
		})},
		"reply top-level thread_ts disagrees": {reply.pending, postAckMutate(t, reply.result.Body, func(top map[string]any) {
			top["thread_ts"] = otherRoot
		})},
		"reply message channel disagrees": {reply.pending, postAckMutate(t, reply.result.Body, func(top map[string]any) {
			postAckMessage(top)["channel"] = other
		})},
		"reply message without root": {reply.pending, postAckMutate(t, reply.result.Body, func(top map[string]any) {
			delete(postAckMessage(top), "thread_ts")
		})},
		"channel message names a root": {channel.pending, postAckMutate(t, channel.result.Body, func(top map[string]any) {
			postAckMessage(top)["thread_ts"] = otherRoot
		})},
	} {
		requirePostAckRefused(t, label, c.pending, postHTTPResult{Status: http.StatusOK, Body: c.body}, errPostAckMismatch, other, otherRoot, "1000000006.615329")
	}

	// Agreeing optional fields are accepted, so the refusals above are about
	// the disagreement, not the field's presence.
	agree := postAckMutate(t, reply.result.Body, func(top map[string]any) {
		top["thread_ts"] = reply.pending.Thread
		postAckMessage(top)["channel"] = reply.pending.Channel
	})
	if ref, err := decodePostAcknowledgement(reply.pending, postHTTPResult{Status: http.StatusOK, Body: agree}); err != nil || ref.ID != "1000000006.615329" {
		t.Fatalf("agreeing fields: got %+v, %v", ref, err)
	}
}

func TestPostAckRefusesMissingIdentity(t *testing.T) {
	reply := loadPostAckCapture(t, "bot-2026-11-28/00018-post-thread-1.json")
	for label, change := range map[string]func(map[string]any){
		"no ts":               func(top map[string]any) { delete(top, "ts") },
		"no channel":          func(top map[string]any) { delete(top, "channel") },
		"empty ts":            func(top map[string]any) { top["ts"] = "" },
		"null ts":             func(top map[string]any) { top["ts"] = nil },
		"numeric ts":          func(top map[string]any) { top["ts"] = json.Number("1000000008.012749") },
		"numeric channel":     func(top map[string]any) { top["channel"] = json.Number("4") },
		"ts without fraction": func(top map[string]any) { top["ts"] = "1000000008" },
		"ts short fraction":   func(top map[string]any) { top["ts"] = "1000000008.01274" },
		"ts leading zero":     func(top map[string]any) { top["ts"] = "01000000008.012749" },
		"ts zero sentinel":    func(top map[string]any) { top["ts"] = "0000000000.000000" },
		"ts exponent":         func(top map[string]any) { top["ts"] = "1.000000008e9" },
		"reply no message":    func(top map[string]any) { delete(top, "message") },
	} {
		body := postAckMutate(t, reply.result.Body, change)
		requirePostAckRefused(t, label, reply.pending, postHTTPResult{Status: http.StatusOK, Body: body}, errPostAckIdentity, "1000000008")
	}

	// A channel post's message echo is optional; its absence alone still
	// yields the top-level identity.
	channel := loadPostAckCapture(t, "bot-2026-11-28/00006-post-text.json")
	bare := postAckMutate(t, channel.result.Body, func(top map[string]any) { delete(top, "message") })
	if ref, err := decodePostAcknowledgement(channel.pending, postHTTPResult{Status: http.StatusOK, Body: bare}); err != nil || ref.ID != "1000000002.464549" {
		t.Fatalf("channel post without message echo: got %+v, %v", ref, err)
	}
}

func TestPostAckRefusesFailedOrIncompleteResults(t *testing.T) {
	capture := loadPostAckCapture(t, "bot-2026-11-28/00021-post-thread-2.json")
	body := capture.result.Body
	transport := errors.New("connection reset after " + postAckCapturedText + " request")
	requirePostAckRefused(t, "transport error", capture.pending, postHTTPResult{Err: transport, Status: http.StatusOK, Body: body}, errPostAckTransport, "connection reset")
	for _, status := range []int{0, http.StatusCreated, http.StatusTooManyRequests, http.StatusInternalServerError} {
		requirePostAckRefused(t, fmt.Sprint("status ", status), capture.pending, postHTTPResult{Status: status, Body: body}, errPostAckStatus)
	}
	requirePostAckRefused(t, "no conversation", surface.Conversation{Thread: capture.pending.Thread}, capture.result, errPostAckInvalid)

	trimmed := bytes.TrimSpace(body)
	for label, bad := range map[string][]byte{
		"empty body":        nil,
		"truncated body":    trimmed[:len(trimmed)/2],
		"missing close":     trimmed[:len(trimmed)-1],
		"trailing value":    append(append([]byte{}, trimmed...), []byte(`{"ok":true}`)...),
		"array body":        []byte(`[` + string(trimmed) + `]`),
		"html error page":   []byte("<html>" + postAckCapturedText + "</html>"),
		"invalid utf-8":     append(append([]byte{}, trimmed[:len(trimmed)-1]...), []byte(",\"x\":\"\xff\"}")...),
		"duplicate ok":      []byte(`{"ok":false,` + string(trimmed[1:])),
		"duplicate ts":      []byte(`{"ts":"1000000001.000001",` + string(trimmed[1:])),
		"escaped duplicate": []byte(`{"channel":"C0000000999",` + string(trimmed[1:])),
		"message not object": postAckMutate(t, body, func(top map[string]any) {
			top["message"] = "1000000009.409849"
		}),
		"message duplicate root": bytes.Replace(body, []byte(`"thread_ts": "1000000002.464549"`),
			[]byte(`"thread_ts": "1000000001.000001", "thread_ts": "1000000002.464549"`), 1),
	} {
		requirePostAckRefused(t, label, capture.pending, postHTTPResult{Status: http.StatusOK, Body: bad}, errPostAckMalformed, "1000000009.409849")
	}
}

// Metadata is observed data only: it can neither create nor change the
// identity, and the decoder hands back no key at all.
func TestPostAckIgnoresMetadataAndClaimsNoContent(t *testing.T) {
	for _, file := range []string{"bot-2026-11-28/00012-post-metadata.json", "formats-2026-11-28/00027-format-thread-metadata.json"} {
		capture := loadPostAckCapture(t, file)
		want, err := decodePostAcknowledgement(capture.pending, capture.result)
		if err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		for label, change := range map[string]func(map[string]any){
			"metadata removed": func(top map[string]any) { delete(postAckMessage(top), "metadata") },
			"metadata foreign key": func(top map[string]any) {
				postAckMessage(top)["metadata"] = map[string]any{"event_type": deliveryEventType, "event_payload": map[string]any{"key": "other"}}
			},
			"metadata top-level": func(top map[string]any) {
				top["metadata"] = map[string]any{"event_type": deliveryEventType, "event_payload": map[string]any{"key": "other"}}
			},
		} {
			body := postAckMutate(t, capture.result.Body, change)
			if got, err := decodePostAcknowledgement(capture.pending, postHTTPResult{Status: http.StatusOK, Body: body}); err != nil || got != want {
				t.Fatalf("%s %s: got %+v, %v; want %+v", file, label, got, err, want)
			}
		}
	}

	// The captured overlong text post succeeded with Slack's truncated copy.
	// Its reference names the message that exists; nothing in the result says
	// the requested text arrived whole, so no caller can read that from it.
	data, err := os.ReadFile(filepath.Join("testdata", "captures", "bot-2026-11-28", "00045-overlong-text.json"))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Request struct{ Body struct{ Text string } }
		Body    struct{ Message struct{ Text string } }
	}
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	if len(record.Body.Message.Text) >= len(record.Request.Body.Text) {
		t.Fatalf("capture no longer shows truncation: %d >= %d", len(record.Body.Message.Text), len(record.Request.Body.Text))
	}
	capture := loadPostAckCapture(t, "bot-2026-11-28/00045-overlong-text.json")
	ref, err := decodePostAcknowledgement(capture.pending, capture.result)
	if err != nil || ref != (surface.MessageRef{Conv: capture.pending, ID: "1000000017.913199"}) {
		t.Fatalf("overlong text: got %+v, %v", ref, err)
	}
}
