package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// Responses below are captured chat.postMessage results, or labelled changes
// to them. History evidence is never a Slack payload: exchangeHistory is a
// synthetic, normalized callback and proves nothing about recovering a post
// from Slack metadata.

// exchangeSecret stands for anything an injected exchange might report: a
// host, a credential, a service error. No error may echo it.
const exchangeSecret = "secret-transport-detail"

type exchangeFake struct {
	bodies  [][]byte
	answers []func(ctx context.Context) postHTTPResult
}

func (f *exchangeFake) exchange(ctx context.Context, body []byte) postHTTPResult {
	f.bodies = append(f.bodies, append([]byte(nil), body...))
	i := len(f.bodies) - 1
	if i >= len(f.answers) {
		return postHTTPResult{Err: errors.New(exchangeSecret + ": unexpected exchange")}
	}
	return f.answers[i](ctx)
}

func answer(result postHTTPResult) func(context.Context) postHTTPResult {
	return func(context.Context) postHTTPResult { return result }
}

// exchangeHistory is a synthetic normalized history callback. It records each
// read and answers from per-key scripts; an unscripted key has no match.
type exchangeHistory struct {
	reads   []string
	scripts map[string]deliveryHistory
}

func (h *exchangeHistory) read(_ context.Context, conv surface.Conversation, key string) (deliveryHistory, error) {
	h.reads = append(h.reads, key)
	if got, ok := h.scripts[key]; ok {
		return got, nil
	}
	return executorHistory(conv, key, surface.MessageRef{}), nil
}

func exchangeContent(t *testing.T, conv surface.Conversation, text, key string) postContent {
	t.Helper()
	parts, err := buildPostContent(conv, text, []string{key})
	if err != nil || len(parts) != 1 {
		t.Fatalf("build: %d parts, %v", len(parts), err)
	}
	return parts[0]
}

// withTS returns a captured success body naming another message ts.
func withTS(t *testing.T, body []byte, ts string) []byte {
	return postAckMutate(t, body, func(top map[string]any) {
		top["ts"] = ts
		postAckMessage(top)["ts"] = ts
	})
}

func requireNoLeak(t *testing.T, label string, err error, leaks ...string) {
	t.Helper()
	text := err.Error()
	for _, leak := range append(leaks, exchangeSecret, postAckCapturedText) {
		if leak != "" && strings.Contains(text, leak) {
			t.Fatalf("%s: error %q echoes %q", label, text, leak)
		}
	}
}

func TestPostExchangeCapturedSuccessThroughParts(t *testing.T) {
	for _, c := range []struct{ file, ts string }{
		{"formats-2026-11-28/00012-format-channel-markdown.json", "1000000005.248549"},
		{"formats-2026-11-28/00024-format-thread-markdown.json", "1000000010.764869"},
		// These responses echo the capture's own metadata key, capture-341.
		{"formats-2026-11-28/00015-format-channel-metadata.json", "1000000006.627819"},
		{"formats-2026-11-28/00027-format-thread-metadata.json", "1000000012.152219"},
	} {
		t.Run(c.file, func(t *testing.T) {
			capture := loadPostAckCapture(t, c.file)
			conv := capture.pending
			const text, key = "**exchange** <part>", "outbox-1"
			f := &exchangeFake{answers: []func(context.Context) postHTTPResult{answer(capture.result)}}
			h := &exchangeHistory{}
			e := newPartsExecutor(t)
			callbacks := postPartsCallbacks{history: h.read, post: postExchangeCallback(f.exchange)}

			res, err := deliverPostParts(context.Background(), e, conv, text, []string{key}, callbacks)
			want := postPartsResult{Refs: []surface.MessageRef{{Conv: conv, ID: c.ts}}, Parts: 1, Complete: true}
			if err != nil || !reflect.DeepEqual(res, want) {
				t.Fatalf("result = %+v, %v; want %+v", res, err, want)
			}
			if !reflect.DeepEqual(h.reads, []string{key}) || len(f.bodies) != 1 {
				t.Fatalf("reads %q, exchanges %d", h.reads, len(f.bodies))
			}
			// The exchange received encodePostRequest's body for the built part,
			// unchanged: same target as the captured request, previews off.
			wantBody, err := encodePostRequest(exchangeContent(t, conv, text, key))
			if err != nil || !bytes.Equal(f.bodies[0], wantBody) {
				t.Fatalf("body = %s, want %s (%v)", f.bodies[0], wantBody, err)
			}
			got := postRequestObject(t, c.file, f.bodies[0])
			if got["channel"] != conv.Channel || got["unfurl_links"] != false || got["unfurl_media"] != false {
				t.Fatalf("body fields = %v", got)
			}
			if thread, present := got["thread_ts"]; (conv.Thread == "") == present || (present && thread != conv.Thread) {
				t.Fatalf("body thread_ts = %v, want %q", thread, conv.Thread)
			}

			// An explicit repeat reuses the accepted reference with no callback.
			again, err := deliverPostParts(context.Background(), e, conv, text, []string{key}, callbacks)
			if err != nil || !reflect.DeepEqual(again, want) || len(h.reads) != 1 || len(f.bodies) != 1 {
				t.Fatalf("repeat = %+v, %v; reads %q, exchanges %d", again, err, h.reads, len(f.bodies))
			}
		})
	}
}

// The key comes from the pending operation, never from response metadata.
func TestPostExchangeKeyIsPendingKeyNotResponseMetadata(t *testing.T) {
	capture := loadPostAckCapture(t, "formats-2026-11-28/00027-format-thread-metadata.json")
	conv := capture.pending
	for _, body := range [][]byte{
		capture.result.Body,
		postAckMutate(t, capture.result.Body, func(top map[string]any) { delete(postAckMessage(top), "metadata") }),
		postAckMutate(t, capture.result.Body, func(top map[string]any) {
			postAckMessage(top)["metadata"] = map[string]any{"event_type": deliveryEventType, "event_payload": map[string]any{"key": "other-key"}}
		}),
	} {
		f := &exchangeFake{answers: []func(context.Context) postHTTPResult{answer(postHTTPResult{Status: http.StatusOK, Body: body})}}
		got, err := exchangePost(context.Background(), f.exchange, conv, "outbox-1", exchangeContent(t, conv, "text", "outbox-1"))
		want := deliveryResult{Accepted: true, Key: "outbox-1", Ref: surface.MessageRef{Conv: conv, ID: "1000000012.152219"}}
		if err != nil || got != want {
			t.Fatalf("got %+v, %v; want %+v", got, err, want)
		}
	}
}

// Removing the target or key binding makes this test fail: content built for
// another target or key must not reach the exchange.
func TestPostExchangeRefusesUnboundContentBeforeExchange(t *testing.T) {
	channel := surface.Conversation{Channel: "C0000000003"}
	reply := surface.Conversation{Channel: "C0000000003", Thread: "1000000002.485449"}
	good := exchangeContent(t, reply, "text", "outbox-1")
	with := func(change func(c *postContent)) postContent {
		c := good
		c.Blocks = append([]postMarkdownBlock(nil), good.Blocks...)
		change(&c)
		return c
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	cases := []struct {
		name    string
		ctx     context.Context
		nilExch bool
		conv    surface.Conversation
		key     string
		content postContent
		want    error
	}{
		{"no exchange", nil, true, reply, "outbox-1", good, errPostExchangeInvalid},
		{"no conversation", nil, false, surface.Conversation{Thread: reply.Thread}, "outbox-1", good, errPostExchangeInvalid},
		{"empty key", nil, false, reply, "", good, errPostExchangeInvalid},
		{"malformed key", nil, false, reply, "outbox-\xff", good, errPostExchangeInvalid},
		{"content for another channel", nil, false, reply, "outbox-1", with(func(c *postContent) { c.Channel = "C0000000004" }), errPostExchangeBinding},
		{"content for another thread", nil, false, reply, "outbox-1", with(func(c *postContent) { c.ThreadTS = "1000000005.248549" }), errPostExchangeBinding},
		{"reply content for channel post", nil, false, channel, "outbox-1", good, errPostExchangeBinding},
		{"channel content for reply", nil, false, reply, "outbox-1", exchangeContent(t, channel, "text", "outbox-1"), errPostExchangeBinding},
		{"content for another key", nil, false, reply, "outbox-2", good, errPostExchangeBinding},
		{"no metadata", nil, false, reply, "outbox-1", with(func(c *postContent) { c.Metadata = nil }), errPostExchangeBinding},
		{"foreign metadata event", nil, false, reply, "outbox-1", with(func(c *postContent) {
			c.Metadata = json.RawMessage(`{"event_type":"hataori_test","event_payload":{"key":"outbox-1"}}`)
		}), errPostExchangeBinding},
		{"padded metadata", nil, false, reply, "outbox-1", with(func(c *postContent) {
			c.Metadata = append(append(json.RawMessage(nil), good.Metadata...), ' ')
		}), errPostExchangeBinding},
		{"empty text", nil, false, reply, "outbox-1", with(func(c *postContent) { c.Text = "" }), errPostRequestContent},
		{"two blocks", nil, false, reply, "outbox-1", with(func(c *postContent) { c.Blocks = append(c.Blocks, c.Blocks[0]) }), errPostRequestContent},
		{"already canceled", canceled, false, reply, "outbox-1", good, errPostExchangeCanceled},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := tc.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			f := &exchangeFake{}
			exchange := postExchange(f.exchange)
			if tc.nilExch {
				exchange = nil
			}
			got, err := exchangePost(ctx, exchange, tc.conv, tc.key, tc.content)
			if !errors.Is(err, tc.want) || got != (deliveryResult{}) || len(f.bodies) != 0 {
				t.Fatalf("got %+v, %v after %d exchanges; want %v and none", got, err, len(f.bodies), tc.want)
			}
			requireNoLeak(t, tc.name, err, tc.key, tc.conv.Channel, tc.content.Channel)
		})
	}
}

// Accepting an uncertain response makes this test fail: each outcome below is
// one exchange call with no accepted result and a fixed-text error.
func TestPostExchangeRefusesUncertainOutcomes(t *testing.T) {
	channelCapture := loadPostAckCapture(t, "formats-2026-11-28/00012-format-channel-markdown.json")
	replyCapture := loadPostAckCapture(t, "formats-2026-11-28/00024-format-thread-markdown.json")
	rejected := loadPostAckCapture(t, "bot-2026-11-28/00064-overlong-markdown.json")
	ok := func(body []byte) postHTTPResult { return postHTTPResult{Status: http.StatusOK, Body: body} }
	cases := []struct {
		name    string
		capture postAckCapture
		answer  func(ctx context.Context, cancel context.CancelFunc) postHTTPResult
		want    error
	}{
		{"transport error", replyCapture, func(context.Context, context.CancelFunc) postHTTPResult {
			return postHTTPResult{Err: errors.New(exchangeSecret + " " + replyCapture.pending.Channel)}
		}, errPostAckTransport},
		{"transport error with a success body", replyCapture, func(context.Context, context.CancelFunc) postHTTPResult {
			r := replyCapture.result
			r.Err = errors.New(exchangeSecret)
			return r
		}, errPostAckTransport},
		{"canceled during exchange", replyCapture, func(ctx context.Context, cancel context.CancelFunc) postHTTPResult {
			cancel()
			return replyCapture.result
		}, errPostExchangeCanceled},
		{"server error", replyCapture, func(context.Context, context.CancelFunc) postHTTPResult {
			return postHTTPResult{Status: http.StatusInternalServerError, Body: replyCapture.result.Body}
		}, errPostAckStatus},
		{"rate limited", channelCapture, func(context.Context, context.CancelFunc) postHTTPResult {
			return postHTTPResult{Status: http.StatusTooManyRequests, Body: []byte(`{"ok":false,"error":"ratelimited"}`)}
		}, errPostAckStatus},
		{"captured API failure", rejected, func(context.Context, context.CancelFunc) postHTTPResult {
			return rejected.result
		}, errPostAckRejected},
		{"truncated body", replyCapture, func(context.Context, context.CancelFunc) postHTTPResult {
			return ok(replyCapture.result.Body[:len(replyCapture.result.Body)/2])
		}, errPostAckMalformed},
		{"foreign channel", channelCapture, func(context.Context, context.CancelFunc) postHTTPResult {
			return ok(postAckMutate(t, channelCapture.result.Body, func(top map[string]any) {
				top["channel"] = "C0000000004"
				postAckMessage(top)["channel"] = "C0000000004"
			}))
		}, errPostAckMismatch},
		{"foreign thread", replyCapture, func(context.Context, context.CancelFunc) postHTTPResult {
			return ok(postAckMutate(t, replyCapture.result.Body, func(top map[string]any) {
				postAckMessage(top)["thread_ts"] = "1000000005.248549"
			}))
		}, errPostAckMismatch},
		{"reply answer for channel post", channelCapture, func(context.Context, context.CancelFunc) postHTTPResult {
			return replyCapture.result
		}, errPostAckMismatch},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			conv := tc.capture.pending
			f := &exchangeFake{answers: []func(context.Context) postHTTPResult{
				func(ctx context.Context) postHTTPResult { return tc.answer(ctx, cancel) },
			}}
			got, err := exchangePost(ctx, f.exchange, conv, "outbox-1", exchangeContent(t, conv, "[hataori test] body", "outbox-1"))
			if !errors.Is(err, tc.want) || got != (deliveryResult{}) || len(f.bodies) != 1 {
				t.Fatalf("got %+v, %v after %d exchanges; want %v after one", got, err, len(f.bodies), tc.want)
			}
			requireNoLeak(t, tc.name, err, "outbox-1", conv.Channel, "ratelimited", "msg_too_long", "1000000005.248549", "1000000010.764869")
		})
	}
}

// An uncertain part is never written again by the call that found it
// uncertain, keeps every later part from starting, and on an explicit repeat is
// reconciled through history before any new write.
func TestPostExchangeUncertainPartIsNotReplayed(t *testing.T) {
	capture := loadPostAckCapture(t, "formats-2026-11-28/00024-format-thread-markdown.json")
	conv := capture.pending
	ref := func(ts string) surface.MessageRef { return surface.MessageRef{Conv: conv, ID: ts} }
	const tsA, tsB, tsC = "1000000010.764869", "1000000011.000001", "1000000011.000002"
	success := func(ts string) func(context.Context) postHTTPResult {
		return answer(postHTTPResult{Status: http.StatusOK, Body: withTS(t, capture.result.Body, ts)})
	}
	uncertain := []struct {
		name   string
		answer func(context.Context) postHTTPResult
		want   error
	}{
		{"lost response", answer(postHTTPResult{Err: errors.New(exchangeSecret)}), errPostAckTransport},
		{"foreign target", answer(postHTTPResult{Status: http.StatusOK, Body: postAckMutate(t, capture.result.Body, func(top map[string]any) {
			top["channel"] = "C0000000004"
		})}), errPostAckMismatch},
	}
	repeats := []struct {
		name    string
		history map[string]deliveryHistory // synthetic evidence for key-b
		reads   []string
		posts   int
		done    bool
	}{
		{"landed", map[string]deliveryHistory{"key-b": executorHistory(conv, "key-b", ref(tsB))}, []string{"key-b", "key-c"}, 1, true},
		{"absent", nil, []string{"key-b", "key-c"}, 2, true},
		{"unknown", map[string]deliveryHistory{"key-b": {Conv: conv, Key: "key-b"}}, []string{"key-b"}, 0, false},
	}
	for _, u := range uncertain {
		for _, r := range repeats {
			t.Run(u.name+"/"+r.name, func(t *testing.T) {
				e := newPartsExecutor(t)
				h := &exchangeHistory{}
				f := &exchangeFake{answers: []func(context.Context) postHTTPResult{success(tsA), u.answer}}
				callbacks := postPartsCallbacks{history: h.read, post: postExchangeCallback(f.exchange)}

				res, err := deliverPostParts(context.Background(), e, conv, threePartText, threePartKeys, callbacks)
				var partErr *postPartError
				if !errors.As(err, &partErr) || partErr.Part != 1 || !errors.Is(err, u.want) {
					t.Fatalf("error = %v, want part 1 and %v", err, u.want)
				}
				requireNoLeak(t, u.name, err, "key-b", conv.Channel)
				partial := postPartsResult{Refs: []surface.MessageRef{ref(tsA)}, Parts: 3}
				if !reflect.DeepEqual(res, partial) {
					t.Fatalf("result = %+v, want only part 0 confirmed", res)
				}
				if !reflect.DeepEqual(h.reads, []string{"key-a", "key-b"}) || len(f.bodies) != 2 {
					t.Fatalf("reads %q, exchanges %d; want no retry and no later part", h.reads, len(f.bodies))
				}

				// The explicit repeat reuses part 0 and reconciles part 1 first.
				h.reads, h.scripts = nil, r.history
				f.bodies = nil
				f.answers = nil
				if r.posts == 2 {
					f.answers = append(f.answers, success(tsB))
				}
				if r.posts > 0 {
					f.answers = append(f.answers, success(tsC))
				}
				res, err = deliverPostParts(context.Background(), e, conv, threePartText, threePartKeys, callbacks)
				if !reflect.DeepEqual(h.reads, r.reads) || len(f.bodies) != r.posts {
					t.Fatalf("repeat reads %q, exchanges %d; want %q, %d", h.reads, len(f.bodies), r.reads, r.posts)
				}
				if !r.done {
					if !errors.Is(err, errDeliveryHistory) || !reflect.DeepEqual(res, partial) {
						t.Fatalf("repeat = %+v, %v; want part 1 still unconfirmed", res, err)
					}
					return
				}
				want := postPartsResult{Refs: []surface.MessageRef{ref(tsA), ref(tsB), ref(tsC)}, Parts: 3, Complete: true}
				if err != nil || !reflect.DeepEqual(res, want) {
					t.Fatalf("repeat = %+v, %v; want %+v", res, err, want)
				}
			})
		}
	}
}
