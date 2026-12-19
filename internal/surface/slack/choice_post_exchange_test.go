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

// Every case below names its evidence. "recorded" means a committed
// chat.postMessage capture used unchanged; "mutated" means an adversarial
// change applied to a decoded copy of one, labelled at the change. Block and
// action IDs, keys and the choice tokens of built parts are caller-owned
// inputs, not service evidence.

// The two recorded button posts: one channel post, one thread reply. Their
// requests supply the target, fallback text and button elements; their
// responses are the service's acknowledgements of exactly those posts.
var choiceExchangeCaptures = []struct{ file, ts string }{
	{"formats-2026-11-28/00018-format-channel-buttons.json", "1000000008.000409"},
	{"formats-2026-11-28/00030-format-thread-buttons.json", "1000000013.552179"},
}

// choiceExchangeToken and choiceExchangeLabel stand for a choice that must
// never appear in an error.
const (
	choiceExchangeToken = "choice-token-7f3a"
	choiceExchangeLabel = "Approve the deploy"
)

// capturedChoicePart rebuilds the recorded button request as one built part
// for key and returns it with the recorded button elements.
func capturedChoicePart(t *testing.T, name, key string) (choicePostContent, []any) {
	t.Helper()
	captured := loadPostRequestCapture(t, name)
	elements := captured["blocks"].([]any)[0].(map[string]any)["elements"].([]any)
	ids := choiceBlockIDs{BlockID: "caller-iteration"}
	var choices []surface.Choice
	for _, value := range elements {
		button := value.(map[string]any)
		ids.ActionIDs = append(ids.ActionIDs, button["action_id"].(string))
		choices = append(choices, surface.Choice{Label: button["text"].(map[string]any)["text"].(string), Token: button["value"].(string)})
	}
	thread, _ := captured["thread_ts"].(string)
	conv := surface.Conversation{Channel: captured["channel"].(string), Thread: thread}
	parts, err := buildChoicePostContent(conv, captured["text"].(string), []string{key}, ids, choices)
	if err != nil || len(parts) != 1 {
		t.Fatalf("%s: build %d parts, %v", name, len(parts), err)
	}
	return parts[0], elements
}

// builtChoicePart is one button-bearing part for conv and key carrying the
// sentinel label and token.
func builtChoicePart(t *testing.T, conv surface.Conversation, key string) choicePostContent {
	t.Helper()
	ids := choiceBlockIDs{BlockID: "caller-iteration", ActionIDs: []string{"caller-approve", "caller-reject"}}
	choices := []surface.Choice{{Label: choiceExchangeLabel, Token: choiceExchangeToken}, {Label: "Reject", Token: "choice-token-reject"}}
	parts, err := buildChoicePostContent(conv, "[hataori test] choose", []string{key}, ids, choices)
	if err != nil || len(parts) != 1 {
		t.Fatalf("build: %d parts, %v", len(parts), err)
	}
	return parts[0]
}

func requireChoiceExchangeNoLeak(t *testing.T, label string, err error, leaks ...string) {
	t.Helper()
	requireNoLeak(t, label, err, append(leaks, choiceExchangeToken, choiceExchangeLabel, "Test button", "capture_format", "msg_too_long", "ratelimited")...)
}

// A recorded button post and its recorded acknowledgement: the exchange gets
// the encoded part unchanged, once, and the accepted result carries the
// pending key and the recorded message reference.
func TestChoicePostExchangeRecordedButtons(t *testing.T) {
	for _, c := range choiceExchangeCaptures {
		t.Run("recorded/"+c.file, func(t *testing.T) {
			capture := loadPostAckCapture(t, c.file)
			conv := capture.pending
			const key = "outbox-1"
			part, elements := capturedChoicePart(t, c.file, key)
			f := &exchangeFake{answers: []func(context.Context) postHTTPResult{answer(capture.result)}}

			got, err := exchangeChoicePost(context.Background(), f.exchange, conv, key, part)
			want := deliveryResult{Accepted: true, Key: key, Ref: surface.MessageRef{Conv: conv, ID: c.ts}}
			if err != nil || got != want {
				t.Fatalf("got %+v, %v; want %+v", got, err, want)
			}
			if len(f.bodies) != 1 {
				t.Fatalf("%d exchanges, want one", len(f.bodies))
			}
			wantBody, err := encodeChoicePostRequest(part)
			if err != nil || !bytes.Equal(f.bodies[0], wantBody) {
				t.Fatalf("body = %s, want %s (%v)", f.bodies[0], wantBody, err)
			}
			// Independently of the encoder: the request names the recorded
			// target and carries the recorded buttons after the Markdown block.
			body := postRequestObject(t, c.file, f.bodies[0])
			recorded := loadPostRequestCapture(t, c.file)
			for _, field := range []string{"channel", "text", "unfurl_links", "unfurl_media"} {
				if !reflect.DeepEqual(body[field], recorded[field]) {
					t.Fatalf("%s = %v, recorded %v", field, body[field], recorded[field])
				}
			}
			if thread, present := body["thread_ts"]; (conv.Thread == "") == present || (present && thread != conv.Thread) {
				t.Fatalf("thread_ts = %v, want %q", thread, conv.Thread)
			}
			blocks := body["blocks"].([]any)
			if len(blocks) != 2 || blocks[0].(map[string]any)["type"] != "markdown" {
				t.Fatalf("blocks = %v", blocks)
			}
			actions := blocks[1].(map[string]any)
			if actions["type"] != "actions" || actions["block_id"] != "caller-iteration" || !reflect.DeepEqual(actions["elements"], elements) {
				t.Fatalf("actions = %v, recorded elements %v", actions, elements)
			}
		})
	}
}

// The final part's actions reach the exchange as built, and every label and
// token string decodes to the caller's input byte for byte, including
// characters JSON could escape; earlier parts carry no actions. The text, IDs
// and tokens here are builder inputs, not service output.
func TestChoicePostExchangeFinalPartActionsUnchanged(t *testing.T) {
	capture := loadPostAckCapture(t, "formats-2026-11-28/00030-format-thread-buttons.json")
	conv := capture.pending
	ids := choiceBlockIDs{BlockID: "caller-iteration-界", ActionIDs: []string{"caller-a", "caller-b"}}
	choices := []surface.Choice{
		{Label: "*literal* <@person> & 日本語", Token: " opaque<&>\"\\\n\t零🙂 "},
		{Label: choiceExchangeLabel, Token: choiceExchangeToken},
	}
	keys := []string{"outbox-1", "outbox-2", "outbox-3"}
	parts, err := buildChoicePostContent(conv, strings.Repeat("a<&>🙂", 4800)+"last", keys, ids, choices)
	if err != nil || len(parts) < 2 {
		t.Fatalf("build: %d parts, %v", len(parts), err)
	}
	wantChoice, err := buildChoiceBlock(ids, choices)
	if err != nil {
		t.Fatal(err)
	}
	for i, part := range parts {
		f := &exchangeFake{answers: []func(context.Context) postHTTPResult{answer(capture.result)}}
		got, err := exchangeChoicePost(context.Background(), f.exchange, conv, keys[i], part)
		if err != nil || !got.Accepted || got.Key != keys[i] || len(f.bodies) != 1 {
			t.Fatalf("part %d: got %+v, %v after %d exchanges", i, got, err, len(f.bodies))
		}
		var wire struct {
			Blocks []json.RawMessage `json:"blocks"`
		}
		if err := json.Unmarshal(f.bodies[0], &wire); err != nil {
			t.Fatal(err)
		}
		last := i == len(parts)-1
		if last != (len(wire.Blocks) == 2) {
			t.Fatalf("part %d: %d blocks", i, len(wire.Blocks))
		}
		if !last {
			continue
		}
		sent := postRequestObject(t, "sent actions", wire.Blocks[1])
		if !reflect.DeepEqual(sent, postRequestObject(t, "built actions", wantChoice)) {
			t.Fatalf("final actions = %s, built %s", wire.Blocks[1], wantChoice)
		}
		for j, value := range sent["elements"].([]any) {
			button := value.(map[string]any)
			if button["action_id"] != ids.ActionIDs[j] || button["value"] != choices[j].Token ||
				button["text"].(map[string]any)["text"] != choices[j].Label {
				t.Fatalf("button %d = %v, want %q", j, button, choices[j])
			}
		}
	}
}

// The key comes from the pending operation, never from response metadata.
func TestChoicePostExchangeKeyIsPendingKey(t *testing.T) {
	capture := loadPostAckCapture(t, "formats-2026-11-28/00030-format-thread-buttons.json")
	conv := capture.pending
	for _, tc := range []struct {
		name string
		body []byte
	}{
		{"recorded without metadata", capture.result.Body},
		{"mutated with another key in metadata", postAckMutate(t, capture.result.Body, func(top map[string]any) {
			postAckMessage(top)["metadata"] = map[string]any{"event_type": deliveryEventType, "event_payload": map[string]any{"key": "other-key"}}
		})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &exchangeFake{answers: []func(context.Context) postHTTPResult{answer(postHTTPResult{Status: http.StatusOK, Body: tc.body})}}
			got, err := exchangeChoicePost(context.Background(), f.exchange, conv, "outbox-1", builtChoicePart(t, conv, "outbox-1"))
			want := deliveryResult{Accepted: true, Key: "outbox-1", Ref: surface.MessageRef{Conv: conv, ID: "1000000013.552179"}}
			if err != nil || got != want {
				t.Fatalf("got %+v, %v; want %+v", got, err, want)
			}
		})
	}
}

// Removing the pending binding makes this test fail: a part built for another
// target or key, or one whose blocks are not builder output, must not reach
// the exchange. Neither may anything once admission was canceled.
func TestChoicePostExchangeRefusesUnboundPartBeforeExchange(t *testing.T) {
	channel := surface.Conversation{Channel: "C0000000003"}
	reply := surface.Conversation{Channel: "C0000000003", Thread: "1000000002.485449"}
	good := builtChoicePart(t, reply, "outbox-1")
	// Each change is an adversarial mutation of a built part.
	with := func(change func(c *choicePostContent)) choicePostContent {
		c := good
		c.Blocks = nil
		for _, b := range good.Blocks {
			c.Blocks = append(c.Blocks, append(json.RawMessage(nil), b...))
		}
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
		content choicePostContent
		want    error
	}{
		{"no exchange", nil, true, reply, "outbox-1", good, errPostExchangeInvalid},
		{"no conversation", nil, false, surface.Conversation{Thread: reply.Thread}, "outbox-1", good, errPostExchangeInvalid},
		{"empty key", nil, false, reply, "", good, errPostExchangeInvalid},
		{"malformed key", nil, false, reply, "outbox-\xff", good, errPostExchangeInvalid},
		{"mutated: part for another channel", nil, false, reply, "outbox-1", with(func(c *choicePostContent) { c.Channel = "C0000000004" }), errPostExchangeBinding},
		{"mutated: part for another thread", nil, false, reply, "outbox-1", with(func(c *choicePostContent) { c.ThreadTS = "1000000005.248549" }), errPostExchangeBinding},
		{"reply part for channel post", nil, false, channel, "outbox-1", good, errPostExchangeBinding},
		{"channel part for reply", nil, false, reply, "outbox-1", builtChoicePart(t, channel, "outbox-1"), errPostExchangeBinding},
		{"part for another key", nil, false, reply, "outbox-2", good, errPostExchangeBinding},
		{"mutated: no metadata", nil, false, reply, "outbox-1", with(func(c *choicePostContent) { c.Metadata = nil }), errPostExchangeBinding},
		{"mutated: padded metadata", nil, false, reply, "outbox-1", with(func(c *choicePostContent) {
			c.Metadata = append(append(json.RawMessage(nil), good.Metadata...), ' ')
		}), errPostExchangeBinding},
		{"mutated: padded actions block", nil, false, reply, "outbox-1", with(func(c *choicePostContent) {
			c.Blocks[1] = append(c.Blocks[1], ' ')
		}), errPostRequestContent},
		{"mutated: escaped token", nil, false, reply, "outbox-1", with(func(c *choicePostContent) {
			c.Blocks[1] = bytes.Replace(c.Blocks[1], []byte("choice-token-7f3a"), []byte(`choice\u002dtoken-7f3a`), 1)
		}), errPostRequestContent},
		{"mutated: extra action field", nil, false, reply, "outbox-1", with(func(c *choicePostContent) {
			c.Blocks[1] = bytes.Replace(c.Blocks[1], []byte(`"type":"button"`), []byte(`"type":"button","url":"https://example.invalid"`), 1)
		}), errPostRequestContent},
		{"mutated: actions before text", nil, false, reply, "outbox-1", with(func(c *choicePostContent) {
			c.Blocks[0], c.Blocks[1] = c.Blocks[1], c.Blocks[0]
		}), errPostRequestContent},
		{"mutated: third block", nil, false, reply, "outbox-1", with(func(c *choicePostContent) { c.Blocks = append(c.Blocks, c.Blocks[1]) }), errPostRequestContent},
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
			got, err := exchangeChoicePost(ctx, exchange, tc.conv, tc.key, tc.content)
			if !errors.Is(err, tc.want) || got != (deliveryResult{}) || len(f.bodies) != 0 {
				t.Fatalf("got %+v, %v after %d exchanges; want %v and none", got, err, len(f.bodies), tc.want)
			}
			requireChoiceExchangeNoLeak(t, tc.name, err, tc.key, tc.conv.Channel, tc.content.Channel)
		})
	}
}

// Removing the acknowledgement check makes this test fail: each outcome below
// is one exchange call with no accepted result and a fixed-text error.
func TestChoicePostExchangeRefusesUncertainOutcomes(t *testing.T) {
	channelCapture := loadPostAckCapture(t, choiceExchangeCaptures[0].file)
	replyCapture := loadPostAckCapture(t, choiceExchangeCaptures[1].file)
	rejected := loadPostAckCapture(t, "bot-2026-11-28/00064-overlong-markdown.json")
	ok := func(body []byte) postHTTPResult { return postHTTPResult{Status: http.StatusOK, Body: body} }
	cases := []struct {
		name    string
		pending surface.Conversation
		answer  func(cancel context.CancelFunc) postHTTPResult
		want    error
	}{
		{"lost response", replyCapture.pending, func(context.CancelFunc) postHTTPResult {
			return postHTTPResult{Err: errors.New(exchangeSecret + " " + choiceExchangeToken)}
		}, errPostAckTransport},
		{"recorded success with a transport error", replyCapture.pending, func(context.CancelFunc) postHTTPResult {
			r := replyCapture.result
			r.Err = errors.New(exchangeSecret)
			return r
		}, errPostAckTransport},
		{"recorded success after cancellation", replyCapture.pending, func(cancel context.CancelFunc) postHTTPResult {
			cancel()
			return replyCapture.result
		}, errPostExchangeCanceled},
		{"recorded success with server error status", replyCapture.pending, func(context.CancelFunc) postHTTPResult {
			return postHTTPResult{Status: http.StatusInternalServerError, Body: replyCapture.result.Body}
		}, errPostAckStatus},
		{"recorded API failure", channelCapture.pending, func(context.CancelFunc) postHTTPResult {
			return rejected.result
		}, errPostAckRejected},
		{"mutated: truncated body", replyCapture.pending, func(context.CancelFunc) postHTTPResult {
			return ok(replyCapture.result.Body[:len(replyCapture.result.Body)/2])
		}, errPostAckMalformed},
		{"mutated: wrong channel", channelCapture.pending, func(context.CancelFunc) postHTTPResult {
			return ok(postAckMutate(t, channelCapture.result.Body, func(top map[string]any) {
				top["channel"] = "C0000000004"
				postAckMessage(top)["channel"] = "C0000000004"
			}))
		}, errPostAckMismatch},
		{"mutated: wrong thread", replyCapture.pending, func(context.CancelFunc) postHTTPResult {
			return ok(postAckMutate(t, replyCapture.result.Body, func(top map[string]any) {
				postAckMessage(top)["thread_ts"] = "1000000005.248549"
			}))
		}, errPostAckMismatch},
		{"mutated: reply without its root", replyCapture.pending, func(context.CancelFunc) postHTTPResult {
			return ok(postAckMutate(t, replyCapture.result.Body, func(top map[string]any) {
				delete(postAckMessage(top), "thread_ts")
			}))
		}, errPostAckMismatch},
		{"recorded reply answer for channel post", channelCapture.pending, func(context.CancelFunc) postHTTPResult {
			return replyCapture.result
		}, errPostAckMismatch},
		{"recorded channel answer for reply", replyCapture.pending, func(context.CancelFunc) postHTTPResult {
			return channelCapture.result
		}, errPostAckMismatch},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f := &exchangeFake{answers: []func(context.Context) postHTTPResult{
				func(context.Context) postHTTPResult { return tc.answer(cancel) },
			}}
			got, err := exchangeChoicePost(ctx, f.exchange, tc.pending, "outbox-1", builtChoicePart(t, tc.pending, "outbox-1"))
			if !errors.Is(err, tc.want) || got != (deliveryResult{}) || len(f.bodies) != 1 {
				t.Fatalf("got %+v, %v after %d exchanges; want %v after one", got, err, len(f.bodies), tc.want)
			}
			requireChoiceExchangeNoLeak(t, tc.name, err, "outbox-1", tc.pending.Channel, "1000000008.000409", "1000000013.552179")
		})
	}
}
