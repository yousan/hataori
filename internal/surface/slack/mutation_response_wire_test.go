package slack

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// The three recordings below are real captures read in place. Every other
// body in this file is an explicitly labelled in-memory corruption of one of
// them, never an invented Slack answer.
const (
	captureUpdate  = "00024-update.json"
	captureDelete1 = "00037-delete-1.json"
	captureDelete2 = "00038-delete-2.json"
)

type mutationCapture struct {
	req  messageMutationRequest
	resp messageMutationResponse
}

func loadMutationCapture(t *testing.T, name string) mutationCapture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "captures", "bot-2026-11-28", name))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Request struct {
			Method string `json:"method"`
			Body   struct {
				Channel string `json:"channel"`
				TS      string `json:"ts"`
				Text    string `json:"text"`
			} `json:"body"`
		} `json:"request"`
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	req := messageMutationRequest{
		ref:  surface.MessageRef{Conv: surface.Conversation{Channel: record.Request.Body.Channel}, ID: record.Request.Body.TS},
		text: record.Request.Body.Text,
	}
	switch record.Request.Method {
	case "chat.update":
		req.op = messageEdit
	case "chat.delete":
		req.op = messageDelete
	default:
		t.Fatalf("%s: method %q is not a mutation", name, record.Request.Method)
	}
	if req.ref.Conv.Channel == "" || req.ref.ID == "" || record.Status == 0 || len(record.Body) == 0 {
		t.Fatalf("%s: capture lacks its pending request or response", name)
	}
	return mutationCapture{req: req, resp: messageMutationResponse{status: record.Status, body: record.Body}}
}

// corruptBody is an in-memory corruption of a captured body, not a capture.
func corruptBody(t *testing.T, body []byte, change func(map[string]any)) []byte {
	t.Helper()
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	change(fields)
	out, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// mutateThrough feeds one decoded outcome to mutateMessage and counts writes.
func mutateThrough(req messageMutationRequest, resp messageMutationResponse) (error, int) {
	calls := 0
	err := mutateMessage(context.Background(), req, func(_ context.Context, got messageMutationRequest) (messageMutationResult, error) {
		calls++
		return decodeMessageMutationResponse(got, resp)
	})
	return err, calls
}

// requireNotApplied checks a failure claims nothing, needs reconciliation,
// writes once and leaks neither replacement text nor any part of the body.
func requireNotApplied(t *testing.T, name string, req messageMutationRequest, resp messageMutationResponse, leaks ...string) {
	t.Helper()
	result, err := decodeMessageMutationResponse(req, resp)
	if result != (messageMutationResult{}) {
		t.Errorf("%s: result = %+v, want the zero result", name, result)
	}
	if !errors.Is(err, errMessageMutationUncertain) && !errors.Is(err, errMessageMutationMismatch) {
		t.Errorf("%s: err = %v, want uncertain or mismatch", name, err)
	}
	if err != nil {
		leaks = append(leaks, string(resp.body), slackMessageNotFound)
		if req.text != "" {
			leaks = append(leaks, req.text)
		}
		for _, leak := range leaks {
			if leak != "" && strings.Contains(err.Error(), leak) {
				t.Errorf("%s: diagnostic %q holds response or replacement text", name, err)
			}
		}
	}
	mutateErr, calls := mutateThrough(req, resp)
	if mutateErr == nil || errors.Is(mutateErr, surface.ErrGone) {
		t.Errorf("%s: mutateMessage = %v, want a failure that is not gone", name, mutateErr)
	}
	if calls != 1 {
		t.Errorf("%s: %d writes, want exactly 1", name, calls)
	}
}

func TestDecodeCapturedMutationApplied(t *testing.T) {
	for _, name := range []string{captureUpdate, captureDelete1} {
		c := loadMutationCapture(t, name)
		result, err := decodeMessageMutationResponse(c.req, c.resp)
		want := messageMutationResult{op: c.req.op, ref: c.req.ref, state: messageMutationApplied}
		if err != nil || result != want {
			t.Fatalf("%s: = %+v, %v; want %+v", name, result, err, want)
		}
		if err, calls := mutateThrough(c.req, c.resp); err != nil || calls != 1 {
			t.Fatalf("%s: mutateMessage = %v after %d writes, want success after 1", name, err, calls)
		}

		// The thread is not echoed; the result keeps the pending reference.
		threaded := c.req
		threaded.ref.Conv.Thread = "thread"
		if result, err := decodeMessageMutationResponse(threaded, c.resp); err != nil || result.ref != threaded.ref {
			t.Fatalf("%s in a thread: = %+v, %v", name, result, err)
		}
	}
}

func TestDecodeCapturedEditIgnoresText(t *testing.T) {
	c := loadMutationCapture(t, captureUpdate)
	req := c.req
	req.text = "other replacement"
	if result, err := decodeMessageMutationResponse(req, c.resp); err != nil || result.state != messageMutationApplied {
		t.Fatalf("other pending text: = %+v, %v", result, err)
	}
	// In-memory corruption: the echoed text differs from the request.
	resp := c.resp
	resp.body = corruptBody(t, c.resp.body, func(f map[string]any) {
		f["text"] = "unrelated"
		f["message"].(map[string]any)["text"] = "unrelated"
	})
	if result, err := decodeMessageMutationResponse(c.req, resp); err != nil || result.state != messageMutationApplied {
		t.Fatalf("other echoed text: = %+v, %v", result, err)
	}
	// Matching text never makes up for another message's reference.
	resp.body = corruptBody(t, c.resp.body, func(f map[string]any) { f["ts"] = "1000000002.000001" })
	requireNotApplied(t, "same text, other ts", c.req, resp)
}

func TestDecodeCapturedSecondDeleteIsGone(t *testing.T) {
	c := loadMutationCapture(t, captureDelete2)
	first := loadMutationCapture(t, captureDelete1)
	if c.req != first.req {
		t.Fatalf("the second delete's request %+v is not the first's %+v", c.req, first.req)
	}
	result, err := decodeMessageMutationResponse(c.req, c.resp)
	want := messageMutationResult{op: messageDelete, ref: c.req.ref, state: messageMutationGone}
	if err != nil || result != want {
		t.Fatalf("= %+v, %v; want %+v", result, err, want)
	}
	if err, calls := mutateThrough(c.req, c.resp); err != nil || calls != 1 {
		t.Fatalf("mutateMessage = %v after %d writes, want success after 1", err, calls)
	}

	// No edit was recorded against a missing message: never gone, never applied.
	edit := messageMutationRequest{op: messageEdit, ref: c.req.ref, text: "replacement"}
	requireNotApplied(t, "delete recording answering an edit", edit, c.resp)
}

func TestDecodeCapturedMutationWrongTarget(t *testing.T) {
	update := loadMutationCapture(t, captureUpdate)
	del := loadMutationCapture(t, captureDelete1)

	// Wrong operation: each body answering the other kind of request.
	requireNotApplied(t, "update body for a delete", messageMutationRequest{op: messageDelete, ref: update.req.ref}, update.resp)
	requireNotApplied(t, "delete body for an edit", messageMutationRequest{op: messageEdit, ref: del.req.ref, text: "x"}, del.resp)
	for label, req := range map[string]messageMutationRequest{
		"unknown op":    {op: messageMutationUnknown, ref: del.req.ref},
		"empty request": {op: messageDelete},
	} {
		if result, err := decodeMessageMutationResponse(req, del.resp); result != (messageMutationResult{}) || !errors.Is(err, errMessageMutationInvalid) {
			t.Errorf("%s: = %+v, %v; want invalid", label, result, err)
		}
	}

	for _, c := range []mutationCapture{update, del} {
		// Wrong reference in the pending request.
		for label, ref := range map[string]surface.MessageRef{
			"other channel": {Conv: surface.Conversation{Channel: "C0000000999"}, ID: c.req.ref.ID},
			"other message": {Conv: c.req.ref.Conv, ID: "1000000002.000001"},
		} {
			req := c.req
			req.ref = ref
			requireNotApplied(t, "request with "+label, req, c.resp)
		}
		// In-memory corruptions of the echoed reference.
		for label, change := range map[string]func(map[string]any){
			"echoed other channel": func(f map[string]any) { f["channel"] = "C0000000999" },
			"echoed other ts":      func(f map[string]any) { f["ts"] = "1000000002.000001" },
			"no channel":           func(f map[string]any) { delete(f, "channel") },
			"no ts":                func(f map[string]any) { delete(f, "ts") },
			"empty channel":        func(f map[string]any) { f["channel"] = "" },
			"numeric ts":           func(f map[string]any) { f["ts"] = 1000000002.464549 },
			"null ts":              func(f map[string]any) { f["ts"] = nil },
		} {
			resp := c.resp
			resp.body = corruptBody(t, c.resp.body, change)
			requireNotApplied(t, label, c.req, resp)
		}
	}
	// In-memory corruption: an edit answer without its updated message.
	resp := update.resp
	resp.body = corruptBody(t, update.resp.body, func(f map[string]any) { delete(f, "message") })
	requireNotApplied(t, "edit without message", update.req, resp)
	resp.body = corruptBody(t, update.resp.body, func(f map[string]any) { f["message"] = "x" })
	requireNotApplied(t, "edit with non-object message", update.req, resp)
}

func TestDecodeCapturedMutationFailures(t *testing.T) {
	update := loadMutationCapture(t, captureUpdate)
	del := loadMutationCapture(t, captureDelete1)
	gone := loadMutationCapture(t, captureDelete2)

	for _, c := range []mutationCapture{update, del, gone} {
		// In-memory corruptions of the ok/error distinction.
		for label, change := range map[string]func(map[string]any){
			"no ok":            func(f map[string]any) { delete(f, "ok") },
			"string ok":        func(f map[string]any) { f["ok"] = "true" },
			"null ok":          func(f map[string]any) { f["ok"] = nil },
			"not ok, no error": func(f map[string]any) { f["ok"] = false; delete(f, "error") },
			"not ok, other error": func(f map[string]any) {
				f["ok"] = false
				f["error"] = "unrecorded_error"
			},
			"not ok, non-string error": func(f map[string]any) { f["ok"] = false; f["error"] = 1 },
			"ok with an error":         func(f map[string]any) { f["ok"] = true; f["error"] = slackMessageNotFound },
		} {
			resp := c.resp
			resp.body = corruptBody(t, c.resp.body, change)
			requireNotApplied(t, label, c.req, resp, "unrecorded_error")
		}
		for _, status := range []int{0, 201, 429, 500} {
			resp := c.resp
			resp.status = status
			requireNotApplied(t, "HTTP status", c.req, resp)
		}
		for label, body := range map[string]string{
			"truncated": string(c.resp.body[:len(c.resp.body)/2]),
			"empty":     "",
			"null":      "null",
			"array":     "[]",
			"trailing":  string(c.resp.body) + "x",
		} {
			resp := c.resp
			resp.body = []byte(body)
			requireNotApplied(t, "malformed "+label, c.req, resp)
		}

		// Transport failures claim nothing, even with a captured body at hand.
		secret := errors.New("dial tcp: transport detail secret-detail")
		resp := c.resp
		resp.err = secret
		requireNotApplied(t, "transport failure", c.req, resp, "secret-detail")
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
			resp.err = errors.Join(secret, cause)
			requireNotApplied(t, "context failure", c.req, resp, "secret-detail")
			if _, err := decodeMessageMutationResponse(c.req, resp); !errors.Is(err, cause) {
				t.Errorf("context failure: err = %v, want %v kept", err, cause)
			}
		}
	}
}
