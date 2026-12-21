package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// The request/response pairs replayed here are the real captures, read in
// place with the history wire tests' loaders. Every other answer is a
// synthetic, labelled in-memory variant of one of them; the fake exchange's
// recorded facts are test-local scaffolding, never a recording.

// fakeHistoryExchange records each call it receives and answers with a fixed
// response, or with answer when one is set.
type fakeHistoryExchange struct {
	resp   historyExchangeResponse
	answer func(ctx context.Context) historyExchangeResponse
	calls  int
	method string
	body   []byte
}

func (f *fakeHistoryExchange) exchange(ctx context.Context, method string, body []byte) historyExchangeResponse {
	f.calls++
	f.method = method
	f.body = bytes.Clone(body)
	if f.answer != nil {
		return f.answer(ctx)
	}
	return f.resp
}

func (f *fakeHistoryExchange) form(t *testing.T) url.Values {
	t.Helper()
	return historyRequestForm(t, historyWireRequest{Method: f.method, Body: f.body})
}

func capturedHistoryResponse(c historyRequestCapture) historyExchangeResponse {
	return historyExchangeResponse{status: c.Status, body: bytes.Clone(c.Body)}
}

// capturedHistoryPage reads a captured body's messages and next cursor
// directly, without decodeHistoryPageWire, so the expectation does not come
// from the code under test.
func capturedHistoryPage(t *testing.T, body []byte) ([]json.RawMessage, string) {
	t.Helper()
	var page struct {
		Messages []json.RawMessage `json:"messages"`
		Metadata struct {
			Next string `json:"next_cursor"`
		} `json:"response_metadata"`
	}
	if err := json.Unmarshal(body, &page); err != nil || len(page.Messages) == 0 {
		t.Fatalf("captured body is not a history page: %v", err)
	}
	return page.Messages, page.Metadata.Next
}

// historyCaptureRequest rebuilds the read request a capture recorded.
func historyCaptureRequest(t *testing.T, c historyRequestCapture, limit int) historyReadRequest {
	t.Helper()
	return historyReadRequest{
		Conv:         surface.Conversation{Channel: c.field(t, "channel"), Thread: c.field(t, "ts")},
		After:        c.field(t, "oldest"),
		Continuation: c.field(t, "cursor"),
		Limit:        limit,
	}
}

func requireNoHistoryPage(t *testing.T, name string, page historyWirePage) {
	t.Helper()
	if page.Messages != nil || page.Next != "" {
		t.Errorf("%s: failure returned a partial page of %d messages", name, len(page.Messages))
	}
}

func TestExchangeHistoryPageReplaysCapturedSequences(t *testing.T) {
	for name, files := range historyWireChains {
		t.Run(name, func(t *testing.T) {
			first := loadHistoryRequestCapture(t, files[0])
			conv := surface.Conversation{Channel: first.field(t, "channel"), Thread: first.field(t, "ts")}
			after := first.field(t, "oldest")
			if conv.Channel == "" || after == "" {
				t.Fatalf("%s: recorded request lacks its conversation or oldest", files[0])
			}
			remaining, continuation := 20, ""
			for _, file := range files {
				c := loadHistoryRequestCapture(t, file)
				fake := &fakeHistoryExchange{resp: capturedHistoryResponse(c)}
				req := historyReadRequest{Conv: conv, After: after, Continuation: continuation, Limit: remaining}
				page, err := exchangeHistoryPage(context.Background(), req, historyRequestCapturedPageLimit, fake.exchange)
				if err != nil {
					t.Fatalf("%s: %v", file, err)
				}
				if fake.calls != 1 {
					t.Fatalf("%s: %d exchanges, want exactly 1", file, fake.calls)
				}
				// The recorded request: method, channel, root, oldest, cursor and
				// limit, and nothing else.
				if fake.method != c.Request.Method {
					t.Errorf("%s: method %q, recorded %q", file, fake.method, c.Request.Method)
				}
				if got, want := fake.form(t), c.form(t); !reflect.DeepEqual(got, want) {
					t.Errorf("%s: body\n%v\nrecorded\n%v", file, got, want)
				}
				wantMessages, wantNext := capturedHistoryPage(t, c.Body)
				if len(page.Messages) != len(wantMessages) {
					t.Fatalf("%s: %d messages, captured %d", file, len(page.Messages), len(wantMessages))
				}
				for i := range wantMessages {
					if !bytes.Equal(page.Messages[i], wantMessages[i]) {
						t.Errorf("%s: message %d is not the captured message in service order", file, i)
					}
				}
				if page.Next != wantNext {
					t.Errorf("%s: next %q, captured %q", file, page.Next, wantNext)
				}
				remaining -= len(page.Messages)
				continuation = page.Next
			}
			if continuation != "" {
				t.Fatalf("%s: sequence did not end on its recorded final page", name)
			}
		})
	}
}

func TestExchangeHistoryPageReturnsIndependentBuffers(t *testing.T) {
	c := loadHistoryRequestCapture(t, "bot-2026-11-28/00030-replies-1.json")
	fake := &fakeHistoryExchange{resp: capturedHistoryResponse(c)}
	page, err := exchangeHistoryPage(context.Background(), historyCaptureRequest(t, c, 5), 2, fake.exchange)
	if err != nil {
		t.Fatal(err)
	}
	want := make([][]byte, len(page.Messages))
	for i, m := range page.Messages {
		want[i] = bytes.Clone(m)
	}
	// The exchange's buffer may be reused after it returns.
	for i := range fake.resp.body {
		fake.resp.body[i] = 'x'
	}
	for i := range page.Messages {
		if !bytes.Equal(page.Messages[i], want[i]) {
			t.Errorf("message %d shares memory with the response", i)
		}
	}
	page.Messages[0][len(page.Messages[0])-1] = 'x'
	for i := 1; i < len(page.Messages); i++ {
		if !bytes.Equal(page.Messages[i], want[i]) {
			t.Errorf("message %d shares memory with another message", i)
		}
	}
}

// Captured gone answers. The gone runs were recorded without
// include_all_metadata, which the encoder always sends; every field the test
// asserts is the recorded one.
func TestExchangeHistoryPageRecordedGone(t *testing.T) {
	for _, tc := range []struct {
		file string
		kind error
	}{
		{"bot-2026-11-28/00034-missing-thread.json", errHistoryWireThreadGone},
		{"bot-2026-11-28/00035-no-bot-history.json", errHistoryWireChannelGone},
	} {
		t.Run(tc.file, func(t *testing.T) {
			c := loadHistoryRequestCapture(t, tc.file)
			fake := &fakeHistoryExchange{resp: capturedHistoryResponse(c)}
			page, err := exchangeHistoryPage(context.Background(), historyCaptureRequest(t, c, 5), 2, fake.exchange)
			checkHistoryWireKinds(t, err, tc.kind, surface.ErrGone)
			checkHistoryWireQuiet(t, err, historyWirePayloadStrings(t, c.Body)...)
			requireNoHistoryPage(t, tc.file, page)
			if fake.calls != 1 || fake.method != c.Request.Method {
				t.Fatalf("%d exchanges of %q, want one of recorded %q", fake.calls, fake.method, c.Request.Method)
			}
			got, recorded := fake.form(t), c.form(t)
			for _, key := range []string{"channel", "ts", "oldest", "cursor", "limit"} {
				if got.Get(key) != recorded.Get(key) || got.Has(key) != recorded.Has(key) {
					t.Errorf("%s = %q, recorded %q", key, got.Get(key), recorded.Get(key))
				}
			}
		})
	}
}

// Regression for method binding: a gone code proves a missing conversation
// only for the method that was sent. Each synthetic case answers a request of
// the other method with a captured gone body.
func TestExchangeHistoryPageGoneIsBoundToSentMethod(t *testing.T) {
	thread := loadHistoryRequestCapture(t, "bot-2026-11-28/00034-missing-thread.json")
	channel := loadHistoryRequestCapture(t, "bot-2026-11-28/00035-no-bot-history.json")
	for name, tc := range map[string]struct {
		req    historyReadRequest
		answer historyRequestCapture
		method string
	}{
		"channel read answered thread_not_found": {historyCaptureRequest(t, channel, 2), thread, historyWireHistory},
		"thread read answered channel_not_found": {historyCaptureRequest(t, thread, 2), channel, historyWireReplies},
	} {
		fake := &fakeHistoryExchange{resp: capturedHistoryResponse(tc.answer)}
		page, err := exchangeHistoryPage(context.Background(), tc.req, 2, fake.exchange)
		if fake.method != tc.method {
			t.Errorf("%s: sent %q, want %q", name, fake.method, tc.method)
		}
		checkHistoryWireKinds(t, err, errHistoryWireAPI)
		requireNoHistoryPage(t, name, page)
	}
}

// Regression for error classification: each synthetic answer carries a
// captured page that decodeHistoryPageWire alone would accept, so only
// classifying the outcome first refuses it.
func TestExchangeHistoryPageClassifiesBeforeDecoding(t *testing.T) {
	const file = "bot-2026-11-28/00032-history-1.json"
	c := loadHistoryRequestCapture(t, file)
	if _, err := decodeHistoryPageWire(c.Body); err != nil {
		t.Fatalf("captured page does not decode: %v", err)
	}
	okWithError := historyWireMutation(t, file, func(f map[string]json.RawMessage) { f["error"] = json.RawMessage(`"channel_not_found"`) })
	if _, err := decodeHistoryPageWire(okWithError); err != nil {
		t.Fatalf("synthetic ok page with an error does not decode: %v", err)
	}
	for name, tc := range map[string]struct {
		resp historyExchangeResponse
		kind error
	}{
		"HTTP 500 with the captured page":   {historyExchangeResponse{status: 500, body: c.Body}, errHistoryWireStatus},
		"HTTP 429 with the captured page":   {historyExchangeResponse{status: 429, body: c.Body}, errHistoryWireStatus},
		"ok page also carrying an error":    {historyExchangeResponse{status: 200, body: okWithError}, errHistoryWireMalformed},
		"transport error with the page":     {historyExchangeResponse{status: 200, body: c.Body, err: errors.New("read: reset")}, errHistoryWireTransport},
		"transport error with nothing read": {historyExchangeResponse{err: errors.New("dial: refused")}, errHistoryWireTransport},
	} {
		fake := &fakeHistoryExchange{resp: tc.resp}
		page, err := exchangeHistoryPage(context.Background(), historyCaptureRequest(t, c, 5), 2, fake.exchange)
		if !errors.Is(err, tc.kind) || errors.Is(err, surface.ErrGone) {
			t.Errorf("%s: = %v, want %v and not gone", name, err, tc.kind)
		}
		requireNoHistoryPage(t, name, page)
		if fake.calls != 1 {
			t.Errorf("%s: %d exchanges, want exactly 1 and no retry", name, fake.calls)
		}
	}
}

// Regression for the raw-message limit. The first captured replies page holds
// the thread root besides its two replies: three messages for limit 2.
func TestExchangeHistoryPageEnforcesRawMessageBound(t *testing.T) {
	replies := loadHistoryRequestCapture(t, "bot-2026-11-28/00030-replies-1.json")
	history := loadHistoryRequestCapture(t, "bot-2026-11-28/00032-history-1.json")
	for name, tc := range map[string]struct {
		c      historyRequestCapture
		limit  int
		sent   string
		accept bool
	}{
		"replies page within the budget":    {replies, 3, "2", true},
		"replies page over the budget":      {replies, 2, "2", false},
		"history page within the budget":    {history, 2, "2", true},
		"history page over a smaller limit": {history, 1, "1", false},
	} {
		fake := &fakeHistoryExchange{resp: capturedHistoryResponse(tc.c)}
		page, err := exchangeHistoryPage(context.Background(), historyCaptureRequest(t, tc.c, tc.limit), 2, fake.exchange)
		if got := fake.form(t).Get("limit"); got != tc.sent {
			t.Errorf("%s: sent limit %q, want %q", name, got, tc.sent)
		}
		if tc.accept {
			if err != nil || len(page.Messages) > tc.limit {
				t.Errorf("%s: = %d messages, %v; want success", name, len(page.Messages), err)
			}
			continue
		}
		if !errors.Is(err, errHistoryExchangeBound) {
			t.Errorf("%s: = %v, want the bound error", name, err)
		}
		requireNoHistoryPage(t, name, page)
	}
}

// Synthetic, labelled corruptions of a captured page: each must fail as a
// whole, with a diagnostic that repeats nothing from the body.
func TestExchangeHistoryPageRefusesCorruptPages(t *testing.T) {
	const file = "bot-2026-11-28/00030-replies-1.json"
	c := loadHistoryRequestCapture(t, file)
	set := func(key, value string) []byte {
		return historyWireMutation(t, file, func(f map[string]json.RawMessage) { f[key] = json.RawMessage(value) })
	}
	drop := func(key string) []byte {
		return historyWireMutation(t, file, func(f map[string]json.RawMessage) { delete(f, key) })
	}
	cases := map[string][]byte{
		"limited page":              set("is_limited", "true"),
		"has_more without a cursor": drop("response_metadata"),
		"no has_more":               drop("has_more"),
		"final page with a cursor":  set("has_more", "false"),
		"messages not an array":     set("messages", `{"ts":"1000000002.464549"}`),
		"message not an object":     set("messages", `["1000000002.464549"]`),
		"no messages":               drop("messages"),
		"non-string next_cursor":    set("response_metadata", `{"next_cursor":20}`),
		"repeated field":            append(bytes.TrimSuffix(bytes.TrimSpace(c.Body), []byte("}")), []byte(`,"has_more":false}`)...),
		"truncated body":            c.Body[:len(c.Body)/2],
		"data after the object":     append(bytes.Clone(c.Body), []byte(`{"ok":true}`)...),
		"empty body":                nil,
	}
	cases["ok false with an unrecorded code"] = historyWireMutation(t, file, func(f map[string]json.RawMessage) {
		f["ok"] = json.RawMessage("false")
		f["error"] = json.RawMessage(`"ratelimited"`)
	})
	for name, body := range cases {
		fake := &fakeHistoryExchange{resp: historyExchangeResponse{status: 200, body: body}}
		page, err := exchangeHistoryPage(context.Background(), historyCaptureRequest(t, c, 5), 2, fake.exchange)
		if err == nil {
			t.Errorf("%s: accepted %d messages", name, len(page.Messages))
			continue
		}
		if errors.Is(err, surface.ErrGone) {
			t.Errorf("%s: corruption classified as gone", name)
		}
		requireNoHistoryPage(t, name, page)
		checkHistoryWireQuiet(t, err, append(historyWirePayloadStrings(t, body), "opaque-20", "is_limited", "has_more", "next_cursor", "messages", "ratelimited")...)
	}
}

func TestExchangeHistoryPageTransportFailureStaysQuiet(t *testing.T) {
	c := loadHistoryRequestCapture(t, "bot-2026-11-28/00031-replies-2.json")
	secret := errors.New("dial tcp: transport detail secret-detail xoxb-0000")
	fake := &fakeHistoryExchange{resp: historyExchangeResponse{err: secret}}
	req := historyCaptureRequest(t, c, 5)
	page, err := exchangeHistoryPage(context.Background(), req, 2, fake.exchange)
	checkHistoryWireKinds(t, err, errHistoryWireTransport)
	if !errors.Is(err, secret) {
		t.Errorf("transport cause is not kept for errors.Is: %v", err)
	}
	checkHistoryWireQuiet(t, err, "secret-detail", "xoxb-0000", req.Conv.Channel, req.Conv.Thread, req.After, req.Continuation)
	requireNoHistoryPage(t, "transport failure", page)
	if fake.calls != 1 {
		t.Errorf("%d exchanges, want exactly 1 and no retry", fake.calls)
	}
}

// A caller that stopped waiting gets no page, even when the exchange returns
// the captured success page.
func TestExchangeHistoryPageCancellationDuringExchangeFails(t *testing.T) {
	c := loadHistoryRequestCapture(t, "bot-2026-11-28/00032-history-1.json")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fake := &fakeHistoryExchange{answer: func(context.Context) historyExchangeResponse {
		cancel()
		return capturedHistoryResponse(c)
	}}
	page, err := exchangeHistoryPage(ctx, historyCaptureRequest(t, c, 5), 2, fake.exchange)
	if !errors.Is(err, errHistoryExchangeCanceled) || !errors.Is(err, context.Canceled) {
		t.Errorf("= %v, want a cancellation", err)
	}
	requireNoHistoryPage(t, "canceled during the exchange", page)
	if fake.calls != 1 {
		t.Errorf("%d exchanges, want exactly 1", fake.calls)
	}
}

// Synthetic invalid inputs that must not reach the exchange.
func TestExchangeHistoryPageInvalidCallsNoExchange(t *testing.T) {
	c := loadHistoryRequestCapture(t, "bot-2026-11-28/00031-replies-2.json")
	valid := historyCaptureRequest(t, c, 5)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithTimeout(context.Background(), 0)
	defer cancelExpired()

	for name, tc := range map[string]struct {
		ctx  context.Context
		req  historyReadRequest
		page int
	}{
		"no channel":          {context.Background(), historyReadRequest{Conv: surface.Conversation{Thread: valid.Conv.Thread}, After: valid.After, Continuation: valid.Continuation, Limit: 5}, 2},
		"malformed root":      {context.Background(), historyReadRequest{Conv: surface.Conversation{Channel: valid.Conv.Channel, Thread: "root"}, After: valid.After, Continuation: valid.Continuation, Limit: 5}, 2},
		"malformed oldest":    {context.Background(), historyReadRequest{Conv: valid.Conv, After: "latest", Continuation: valid.Continuation, Limit: 5}, 2},
		"invalid UTF-8":       {context.Background(), historyReadRequest{Conv: valid.Conv, After: valid.After, Continuation: valid.Continuation + "\xff", Limit: 5}, 2},
		"zero budget":         {context.Background(), historyReadRequest{Conv: valid.Conv, After: valid.After, Continuation: valid.Continuation}, 2},
		"zero page bound":     {context.Background(), valid, 0},
		"negative page bound": {context.Background(), valid, -1},
		"context canceled":    {canceled, valid, 2},
		"deadline exceeded":   {expired, valid, 2},
	} {
		fake := &fakeHistoryExchange{resp: capturedHistoryResponse(c)}
		page, err := exchangeHistoryPage(tc.ctx, tc.req, tc.page, fake.exchange)
		if err == nil {
			t.Errorf("%s: = nil, want an error", name)
			continue
		}
		if fake.calls != 0 {
			t.Errorf("%s: %d exchanges, want none", name, fake.calls)
		}
		requireNoHistoryPage(t, name, page)
		// The encoder's own refusals are fixed text without the history prefix.
		requireQuietError(t, name, err, valid.Conv.Channel, valid.Conv.Thread, valid.After, valid.Continuation)
	}
	if _, err := exchangeHistoryPage(context.Background(), valid, 2, nil); !errors.Is(err, errHistoryExchangeInvalid) {
		t.Errorf("nil exchange: = %v, want invalid", err)
	}
}
