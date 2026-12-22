package slack

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// The request/response pairs replayed here are the real captures read in
// place by the wire tests' loaders. Every other request or body is an
// explicitly labelled variant of one of them, never an invented Slack answer.

// fakeExchange is test-local scaffolding: it records each call it receives
// and answers with a fixed response, or with answer when one is set.
type fakeExchange struct {
	resp   messageMutationResponse
	answer func(ctx context.Context) messageMutationResponse
	calls  int
	method string
	body   []byte
}

func (f *fakeExchange) exchange(ctx context.Context, method string, body []byte) messageMutationResponse {
	f.calls++
	f.method = method
	f.body = append([]byte(nil), body...)
	if f.answer != nil {
		return f.answer(ctx)
	}
	return f.resp
}

// requireQuietError checks a diagnostic holds none of the given values.
func requireQuietError(t *testing.T, name string, err error, leaks ...string) {
	t.Helper()
	if err == nil {
		return
	}
	for _, leak := range leaks {
		if leak != "" && strings.Contains(err.Error(), leak) {
			t.Errorf("%s: diagnostic %q holds %q", name, err, leak)
		}
	}
}

func TestExchangeMessageMutationReplaysCaptures(t *testing.T) {
	for _, name := range []string{captureUpdate, captureDelete1, captureDelete2} {
		c := loadMutationCapture(t, name)
		captured := loadMutationRequestCapture(t, name)
		fake := &fakeExchange{resp: c.resp}
		if err := exchangeMessageMutation(context.Background(), c.req, fake.exchange); err != nil {
			t.Errorf("%s: = %v, want success", name, err)
		}
		if fake.calls != 1 {
			t.Errorf("%s: %d exchanges, want exactly 1", name, fake.calls)
		}
		if fake.method != captured.method {
			t.Errorf("%s: method = %q, want captured %q", name, fake.method, captured.method)
		}
		got := wireFields(t, fake.body)
		if want := capturedFields(t, captured); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: body = %v, want captured %v", name, got, want)
		}
		if _, hasText := got["text"]; hasText != (c.req.op == messageEdit) {
			t.Errorf("%s: body %v: text present = %v, want it only for an edit", name, got, hasText)
		}
	}
}

// The update capture edits a thread root. These labelled variants address a
// reply in that thread, with the root kept in the conversation, and answer
// with the captured bodies rewritten in memory to echo the reply.
func TestExchangeMessageMutationTargetsReplyNotRoot(t *testing.T) {
	update := loadMutationCapture(t, captureUpdate)
	del := loadMutationCapture(t, captureDelete1)
	root := update.req.ref.ID
	const reply = "1000000009.409849" // the capture's latest_reply in that thread
	ref := surface.MessageRef{Conv: surface.Conversation{Channel: update.req.ref.Conv.Channel, Thread: root}, ID: reply}
	const text = "  edited *reply*\n<@U0000000060> & `verbatim`  "

	for _, tc := range []struct {
		req    messageMutationRequest
		answer mutationCapture
		method string
		want   map[string]string
	}{
		{messageMutationRequest{op: messageEdit, ref: ref, text: text}, update, slackChatUpdate,
			map[string]string{"channel": ref.Conv.Channel, "ts": reply, "text": text}},
		{messageMutationRequest{op: messageDelete, ref: ref}, del, slackChatDelete,
			map[string]string{"channel": ref.Conv.Channel, "ts": reply}},
	} {
		resp := tc.answer.resp
		resp.body = corruptBody(t, tc.answer.resp.body, func(f map[string]any) { f["ts"] = reply })
		fake := &fakeExchange{resp: resp}
		if err := exchangeMessageMutation(context.Background(), tc.req, fake.exchange); err != nil {
			t.Errorf("%s of a reply: = %v, want success", tc.method, err)
		}
		if fake.calls != 1 || fake.method != tc.method {
			t.Errorf("%s of a reply: %d exchanges of %q", tc.method, fake.calls, fake.method)
		}
		if got := wireFields(t, fake.body); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s of a reply: body = %v, want %v (the reply, not root %q)", tc.method, got, tc.want, root)
		}
	}
}

// Regression: the response must answer the pending message itself. The
// captured answers echo their own target, so replaying them for any other
// pending message, the thread's reply included, is a mismatch, not success.
func TestExchangeMessageMutationRefusesAnswerForAnotherTarget(t *testing.T) {
	update := loadMutationCapture(t, captureUpdate)
	del := loadMutationCapture(t, captureDelete1)
	for _, c := range []mutationCapture{update, del} {
		for label, ref := range map[string]surface.MessageRef{
			"reply in the root's thread": {Conv: surface.Conversation{Channel: c.req.ref.Conv.Channel, Thread: c.req.ref.ID}, ID: "1000000009.409849"},
			"other channel":              {Conv: surface.Conversation{Channel: "C0000000999"}, ID: c.req.ref.ID},
		} {
			req := c.req
			req.ref = ref
			fake := &fakeExchange{resp: c.resp}
			err := exchangeMessageMutation(context.Background(), req, fake.exchange)
			if !errors.Is(err, errMessageMutationMismatch) {
				t.Errorf("captured %s answer for %s: = %v, want a mismatch", fake.method, label, err)
			}
			if fake.calls != 1 {
				t.Errorf("captured %s answer for %s: %d exchanges, want exactly 1", fake.method, label, fake.calls)
			}
			requireQuietError(t, label, err, ref.Conv.Channel, ref.ID, c.req.ref.ID, req.text, string(c.resp.body))
		}
	}
}

// Labelled input variants that must not reach the exchange.
func TestExchangeMessageMutationInvalidCallsNoExchange(t *testing.T) {
	c := loadMutationCapture(t, captureUpdate)
	ref := c.req.ref
	const text = "secret replacement"
	canceled, cancel := context.WithCancel(context.Background())
	cancel()

	for name, tc := range map[string]struct {
		ctx context.Context
		req messageMutationRequest
	}{
		"unknown op":         {context.Background(), messageMutationRequest{op: messageMutationUnknown, ref: ref, text: text}},
		"no channel":         {context.Background(), messageMutationRequest{op: messageEdit, ref: surface.MessageRef{ID: ref.ID}, text: text}},
		"no message ID":      {context.Background(), messageMutationRequest{op: messageDelete, ref: surface.MessageRef{Conv: ref.Conv}}},
		"delete with text":   {context.Background(), messageMutationRequest{op: messageDelete, ref: ref, text: text}},
		"text invalid UTF-8": {context.Background(), messageMutationRequest{op: messageEdit, ref: ref, text: text + "\xff"}},
		"ID invalid UTF-8":   {context.Background(), messageMutationRequest{op: messageDelete, ref: surface.MessageRef{Conv: ref.Conv, ID: ref.ID + "\xff"}}},
		"context done":       {canceled, messageMutationRequest{op: messageEdit, ref: ref, text: text}},
	} {
		fake := &fakeExchange{resp: c.resp}
		err := exchangeMessageMutation(tc.ctx, tc.req, fake.exchange)
		if err == nil {
			t.Errorf("%s: = nil, want an error", name)
		}
		if fake.calls != 0 {
			t.Errorf("%s: %d exchanges, want none", name, fake.calls)
		}
		requireQuietError(t, name, err, ref.Conv.Channel, ref.ID, text, slackChatUpdate, slackChatDelete)
	}
	if err := exchangeMessageMutation(context.Background(), c.req, nil); !errors.Is(err, errMessageMutationInvalid) {
		t.Errorf("nil exchange: = %v, want invalid", err)
	}
}

// Regression: an outcome that does not confirm the pending mutation is never
// success and never retried. Each case is a captured answer, or a labelled
// in-memory variant of one, replayed through the exchange.
func TestExchangeMessageMutationUnconfirmedIsErrorWithoutRetry(t *testing.T) {
	update := loadMutationCapture(t, captureUpdate)
	del := loadMutationCapture(t, captureDelete1)
	gone := loadMutationCapture(t, captureDelete2)
	const text = "pending replacement"
	secret := errors.New("dial tcp: transport detail secret-detail")

	type failure struct {
		req  messageMutationRequest
		resp messageMutationResponse
	}
	cases := map[string]failure{
		"update answer for a delete":       {messageMutationRequest{op: messageDelete, ref: update.req.ref}, update.resp},
		"delete answer for an edit":        {messageMutationRequest{op: messageEdit, ref: del.req.ref, text: text}, del.resp},
		"message_not_found for an edit":    {messageMutationRequest{op: messageEdit, ref: gone.req.ref, text: text}, gone.resp},
		"update transport error":           {update.req, messageMutationResponse{err: secret}},
		"delete transport error with body": {del.req, messageMutationResponse{status: del.resp.status, body: del.resp.body, err: secret}},
	}
	for name, c := range map[string]mutationCapture{captureUpdate: update, captureDelete1: del, captureDelete2: gone} {
		for label, change := range map[string]func(map[string]any){
			"not ok, unrecorded error": func(f map[string]any) { f["ok"] = false; f["error"] = "unrecorded_error" },
			"no ok":                    func(f map[string]any) { delete(f, "ok") },
			"ok, echoes another ts": func(f map[string]any) {
				f["ok"] = true
				delete(f, "error")
				f["channel"] = c.req.ref.Conv.Channel
				f["ts"] = "1000000002.000001"
			},
		} {
			resp := c.resp
			resp.body = corruptBody(t, c.resp.body, change)
			cases[name+": "+label] = failure{c.req, resp}
		}
		resp := c.resp
		resp.status = 500
		cases[name+": HTTP 500"] = failure{c.req, resp}
		resp = c.resp
		resp.body = c.resp.body[:len(c.resp.body)/2]
		cases[name+": truncated body"] = failure{c.req, resp}
	}

	for name, tc := range cases {
		fake := &fakeExchange{resp: tc.resp}
		err := exchangeMessageMutation(context.Background(), tc.req, fake.exchange)
		requireUnconfirmed(t, name, err, fake.calls)
		requireQuietError(t, name, err, tc.req.ref.Conv.Channel, tc.req.ref.ID, tc.req.text,
			string(tc.resp.body), slackMessageNotFound, "unrecorded_error", "secret-detail")
	}
}

// A cancellation while the exchange is waiting is reported as uncertain with
// the context's cause kept, after exactly one exchange.
func TestExchangeMessageMutationCanceledDuringExchange(t *testing.T) {
	for _, name := range []string{captureUpdate, captureDelete1} {
		c := loadMutationCapture(t, name)
		ctx, cancel := context.WithCancel(context.Background())
		fake := &fakeExchange{answer: func(ctx context.Context) messageMutationResponse {
			cancel()
			<-ctx.Done()
			return messageMutationResponse{err: errors.Join(errors.New("read: secret-detail"), ctx.Err())}
		}}
		err := exchangeMessageMutation(ctx, c.req, fake.exchange)
		cancel()
		requireUnconfirmed(t, name, err, fake.calls)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("%s: = %v, want context.Canceled kept", name, err)
		}
		requireQuietError(t, name, err, c.req.ref.Conv.Channel, c.req.ref.ID, c.req.text, "secret-detail")
	}
}

// requireUnconfirmed checks one exchange ended in an error that asks for
// reconciliation and claims neither success nor a gone message.
func requireUnconfirmed(t *testing.T, name string, err error, calls int) {
	t.Helper()
	if err == nil || errors.Is(err, surface.ErrGone) {
		t.Errorf("%s: = %v, want a failure that is not gone", name, err)
	}
	if !errors.Is(err, errMessageMutationUncertain) && !errors.Is(err, errMessageMutationMismatch) {
		t.Errorf("%s: = %v, want uncertain or mismatch", name, err)
	}
	if calls != 1 {
		t.Errorf("%s: %d exchanges, want exactly 1", name, calls)
	}
}
