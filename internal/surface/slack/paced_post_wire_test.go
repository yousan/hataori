package slack

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/surface"
)

// These tests compose the shipped functions deliverPacedPostParts,
// postExchangeCallback and exchangePost with one run's captured
// chat.postMessage acknowledgements: three replies in one thread of the run's
// bot channel. Changes to a captured body are labelled where they are made.
//
// Three inputs are not service evidence:
//   - History is synthetic, normalized reconciliation evidence. It proves
//     nothing about recovering a post from Slack metadata; no such decoder is
//     shipped, and these tests make no claim about it.
//   - The paced outcome of an exchange is classified here: a positively
//     accepted acknowledgement is pacedSucceeded and anything else is
//     uncertain, because no decoder of not-applied or rate-limited evidence is
//     shipped. wirePacedCallbacks is that classification.
//   - Admission is either recorded only, or the shipped pacer on synctest's
//     virtual clock; neither sleeps on the wall clock.
//
// Removing any of these behaviors fails a named test:
//   - wire target validation (decodePostAcknowledgement's channel and thread
//     checks): TestPacedPostWireUncertainMiddleStopsAndReconciles;
//   - pacing admission (callPaced's admission.wait):
//     TestPacedPostWireCapturedAcknowledgementsRecordParts and
//     TestPacedPostWireThreadsShareChannelPacing;
//   - the uncertainty stop (callPaced refusing to retry an uncertain write, and
//     deliverPostParts stopping at the first unconfirmed part):
//     TestPacedPostWireUncertainMiddleStopsAndReconciles.

// wireThreadCaptures are one run's three replies to one root, in order.
var wireThreadCaptures = []string{
	"bot-2026-11-28/00015-post-thread-0.json",
	"bot-2026-11-28/00018-post-thread-1.json",
	"bot-2026-11-28/00021-post-thread-2.json",
}

const (
	// wireOtherRoot is another channel post of the same run (00009), used as a
	// second thread root in the bot channel.
	wireOtherRoot = "1000000003.840689"
	// wireOtherChannel is the same run's second channel (the no-bot channel).
	wireOtherChannel = "C0000000003"
)

// wireLog orders every admission, exchange and history read of one test.
type wireLog struct{ events []string }

func (l *wireLog) add(event string) { l.events = append(l.events, event) }

// wireAdmission records the exact admission keys, then delegates to next when
// it is set; otherwise every admission is granted at once.
type wireAdmission struct {
	log  *wireLog
	next pacedAdmission
}

func (a wireAdmission) wait(ctx context.Context, channel, method string) error {
	a.log.add("admit " + channel + " " + method)
	if a.next == nil {
		return nil
	}
	return a.next.wait(ctx, channel, method)
}

func (a wireAdmission) retryAfter(method string, delay time.Duration) {
	a.log.add("cooldown " + method + " " + delay.String())
	if a.next != nil {
		a.next.retryAfter(method, delay)
	}
}

// wireExchange answers each request body from a per-key queue. The key is read
// from the body's own delivery metadata, so an answer always belongs to the
// part that was sent. An unscripted body is a test failure and is answered
// with a transport error.
type wireExchange struct {
	t       *testing.T
	log     *wireLog
	bodies  [][]byte
	at      []time.Duration
	since   func() time.Duration
	answers map[string][]postHTTPResult
}

func (x *wireExchange) exchange(_ context.Context, body []byte) postHTTPResult {
	key := wireBodyKey(x.t, body)
	x.log.add("exchange " + key)
	x.bodies = append(x.bodies, append([]byte(nil), body...))
	if x.since != nil {
		x.at = append(x.at, x.since())
	}
	queue := x.answers[key]
	if len(queue) == 0 {
		x.t.Errorf("unscripted exchange for %s", key)
		return postHTTPResult{Err: errors.New(exchangeSecret)}
	}
	x.answers[key] = queue[1:]
	return queue[0]
}

func wireBodyKey(t *testing.T, body []byte) string {
	t.Helper()
	object := postRequestObject(t, "request body", body)
	metadata, _ := object["metadata"].(map[string]any)
	payload, _ := metadata["event_payload"].(map[string]any)
	key, _ := payload["key"].(string)
	if metadata["event_type"] != deliveryEventType || key == "" {
		t.Fatalf("request body carries no delivery key: %s", body)
	}
	return key
}

// wireHistory is synthetic normalized history, not a Slack payload. A key in
// found has landed with that reference; a key in unknown has an incomplete
// search; any other key is absent.
type wireHistory struct {
	log     *wireLog
	found   map[string]surface.MessageRef
	unknown map[string]bool
}

func (h *wireHistory) read(_ context.Context, conv surface.Conversation, key string) (deliveryHistory, error) {
	h.log.add("history " + key)
	if h.unknown[key] {
		return deliveryHistory{Conv: conv, Key: key}, nil
	}
	return executorHistory(conv, key, h.found[key]), nil
}

// wirePacedCallbacks binds the shipped exchange callback to paced delivery.
// The pacedAttempt classification is this test's, as described above.
func wirePacedCallbacks(h *wireHistory, x *wireExchange) pacedPostPartsCallbacks {
	post := postExchangeCallback(x.exchange)
	return pacedPostPartsCallbacks{
		history: h.read,
		post: func(ctx context.Context, conv surface.Conversation, key string, content postContent) (deliveryResult, pacedAttempt, error) {
			result, err := post(ctx, conv, key, content)
			if err == nil && result.Accepted {
				return result, pacedAttempt{state: pacedSucceeded}, nil
			}
			return result, pacedAttempt{state: pacedUncertain}, err
		},
	}
}

// loadWireThread loads the three captured replies and their shared target.
func loadWireThread(t *testing.T) (surface.Conversation, []postAckCapture) {
	t.Helper()
	var captures []postAckCapture
	for _, name := range wireThreadCaptures {
		captures = append(captures, loadPostAckCapture(t, name))
	}
	conv := captures[0].pending
	for i, c := range captures {
		if c.pending != conv || conv.Thread == "" {
			t.Fatalf("%s targets %+v, want one thread %+v", wireThreadCaptures[i], c.pending, conv)
		}
	}
	return conv, captures
}

// wireCapturedTS is the message ts a captured acknowledgement reports.
func wireCapturedTS(t *testing.T, c postAckCapture) string {
	t.Helper()
	ref, err := decodePostAcknowledgement(c.pending, c.result)
	if err != nil {
		t.Fatal(err)
	}
	return ref.ID
}

// requireWireBodies checks that every emitted body is encodePostRequest's
// output for the built part of its own key: bounded content of that part only,
// the exact target, previews suppressed.
func requireWireBodies(t *testing.T, conv surface.Conversation, text string, keys []string, bodies [][]byte) {
	t.Helper()
	parts, err := buildPostContent(conv, text, keys)
	if err != nil {
		t.Fatal(err)
	}
	index := make(map[string]int, len(keys))
	for i, key := range keys {
		index[key] = i
	}
	for _, body := range bodies {
		key := wireBodyKey(t, body)
		i, ok := index[key]
		if !ok {
			t.Fatalf("body for unknown key %q", key)
		}
		want, err := encodePostRequest(parts[i])
		if err != nil || string(body) != string(want) {
			t.Fatalf("part %d body differs from its built part (%v)", i, err)
		}
		object := postRequestObject(t, key, body)
		if object["channel"] != conv.Channel || object["unfurl_links"] != false || object["unfurl_media"] != false {
			t.Fatalf("part %d target or preview fields = %v %v %v", i, object["channel"], object["unfurl_links"], object["unfurl_media"])
		}
		if thread, present := object["thread_ts"]; (conv.Thread == "") == present || (present && thread != conv.Thread) {
			t.Fatalf("part %d thread_ts = %v, want %q", i, thread, conv.Thread)
		}
		blocks, _ := object["blocks"].([]any)
		if len(blocks) != 1 {
			t.Fatalf("part %d has %d blocks, want one", i, len(blocks))
		}
		block, _ := blocks[0].(map[string]any)
		markdown, _ := block["text"].(string)
		notification, _ := object["text"].(string)
		if block["type"] != "markdown" || markdown == "" || utf8.RuneCountInString(markdown) > markdownCharacterLimit ||
			notification == "" || utf8.RuneCountInString(notification) > notificationCharacterLimit {
			t.Fatalf("part %d content is not one bounded markdown block", i)
		}
	}
}

func TestPacedPostWireCapturedAcknowledgementsRecordParts(t *testing.T) {
	conv, captures := loadWireThread(t)
	log := &wireLog{}
	x := &wireExchange{t: t, log: log, answers: map[string][]postHTTPResult{}}
	for i, key := range threePartKeys {
		x.answers[key] = []postHTTPResult{captures[i].result}
	}
	h := &wireHistory{log: log}
	e := newPartsExecutor(t)
	admission := wireAdmission{log: log}
	callbacks := wirePacedCallbacks(h, x)

	res, err := deliverPacedPostParts(t.Context(), e, admission, conv, threePartText, threePartKeys, 3, callbacks)
	var refs []surface.MessageRef
	for _, c := range captures {
		refs = append(refs, surface.MessageRef{Conv: conv, ID: wireCapturedTS(t, c)})
	}
	want := postPartsResult{Refs: refs, Parts: 3, Complete: true}
	if err != nil || !reflect.DeepEqual(res, want) {
		t.Fatalf("result = %+v, %v; want %+v", res, err, want)
	}
	// Each part is admitted on its channel key, never its thread, before its
	// one exchange, and only after the previous part was confirmed.
	admit := "admit " + conv.Channel + " chat.postMessage"
	wantLog := []string{
		"history key-a", admit, "exchange key-a",
		"history key-b", admit, "exchange key-b",
		"history key-c", admit, "exchange key-c",
	}
	if !reflect.DeepEqual(log.events, wantLog) {
		t.Fatalf("events = %q, want %q", log.events, wantLog)
	}
	requireWireBodies(t, conv, threePartText, threePartKeys, x.bodies)

	// The executor recorded each pending key with its captured reference: an
	// explicit repeat returns them with no history read, admission or write.
	log.events = nil
	again, err := deliverPacedPostParts(t.Context(), e, admission, conv, threePartText, threePartKeys, 3, callbacks)
	if err != nil || !reflect.DeepEqual(again, want) || len(log.events) != 0 {
		t.Fatalf("repeat = %+v, %v; events %q", again, err, log.events)
	}
}

func TestPacedPostWireUncertainMiddleStopsAndReconciles(t *testing.T) {
	conv, captures := loadWireThread(t)
	tsA, tsB, tsC := wireCapturedTS(t, captures[0]), wireCapturedTS(t, captures[1]), wireCapturedTS(t, captures[2])
	ref := func(ts string) surface.MessageRef { return surface.MessageRef{Conv: conv, ID: ts} }
	admit := "admit " + conv.Channel + " chat.postMessage"
	uncertain := []struct {
		name   string
		answer postHTTPResult
		want   error
	}{
		{"lost acknowledgement", postHTTPResult{Err: errors.New(exchangeSecret)}, errPostAckTransport},
		// Labelled change: the captured reply names another root of this run.
		{"acknowledgement for another thread", postHTTPResult{Status: http.StatusOK, Body: postAckMutate(t, captures[1].result.Body, func(top map[string]any) {
			postAckMessage(top)["thread_ts"] = wireOtherRoot
		})}, errPostAckMismatch},
		// Labelled change: the captured reply names this run's other channel.
		{"acknowledgement for another channel", postHTTPResult{Status: http.StatusOK, Body: postAckMutate(t, captures[1].result.Body, func(top map[string]any) {
			top["channel"] = wireOtherChannel
			postAckMessage(top)["channel"] = wireOtherChannel
		})}, errPostAckMismatch},
	}
	repeats := []struct {
		name    string
		history wireHistory // synthetic evidence for key-b, not a Slack payload
		posts   []string
		events  []string
		done    bool
	}{
		{"synthetic history finds it", wireHistory{found: map[string]surface.MessageRef{"key-b": ref(tsB)}}, []string{"key-c"},
			[]string{"history key-b", "history key-c", admit, "exchange key-c"}, true},
		{"synthetic history lacks it", wireHistory{}, []string{"key-b", "key-c"},
			[]string{"history key-b", admit, "exchange key-b", "history key-c", admit, "exchange key-c"}, true},
		{"synthetic history is incomplete", wireHistory{unknown: map[string]bool{"key-b": true}}, nil,
			[]string{"history key-b"}, false},
	}
	for _, u := range uncertain {
		for _, r := range repeats {
			t.Run(u.name+"/"+r.name, func(t *testing.T) {
				log := &wireLog{}
				x := &wireExchange{t: t, log: log, answers: map[string][]postHTTPResult{
					"key-a": {captures[0].result},
					"key-b": {u.answer},
				}}
				h := &wireHistory{log: log}
				e := newPartsExecutor(t)
				admission := wireAdmission{log: log}
				callbacks := wirePacedCallbacks(h, x)

				// Safe retries are allowed, so only the uncertainty stop keeps
				// the middle part from being written twice.
				res, err := deliverPacedPostParts(t.Context(), e, admission, conv, threePartText, threePartKeys, 3, callbacks)
				var partErr *postPartError
				if !errors.As(err, &partErr) || partErr.Part != 1 || !errors.Is(err, u.want) {
					t.Fatalf("error = %v, want part 1 and %v", err, u.want)
				}
				requireNoLeak(t, u.name, err, "key-b", conv.Channel, conv.Thread, wireOtherChannel, wireOtherRoot)
				partial := postPartsResult{Refs: []surface.MessageRef{ref(tsA)}, Parts: 3}
				if !reflect.DeepEqual(res, partial) {
					t.Fatalf("result = %+v, want only part 0 confirmed", res)
				}
				wantFirst := []string{"history key-a", admit, "exchange key-a", "history key-b", admit, "exchange key-b"}
				if !reflect.DeepEqual(log.events, wantFirst) {
					t.Fatalf("events = %q, want the uncertain part sent once and no later part", log.events)
				}
				requireWireBodies(t, conv, threePartText, threePartKeys, x.bodies)

				// Another explicit invocation reuses part 0 and reconciles
				// part 1 before any admission or write.
				log.events, x.bodies = nil, nil
				h.found, h.unknown = r.history.found, r.history.unknown
				for _, key := range r.posts {
					x.answers[key] = []postHTTPResult{captures[map[string]int{"key-b": 1, "key-c": 2}[key]].result}
				}
				res, err = deliverPacedPostParts(t.Context(), e, admission, conv, threePartText, threePartKeys, 3, callbacks)
				if !reflect.DeepEqual(log.events, r.events) {
					t.Fatalf("repeat events = %q, want %q", log.events, r.events)
				}
				requireWireBodies(t, conv, threePartText, threePartKeys, x.bodies)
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

func TestPacedPostWireThreadsShareChannelPacing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conv, captures := loadWireThread(t)
		otherThread := surface.Conversation{Channel: conv.Channel, Thread: wireOtherRoot}
		otherChannel := surface.Conversation{Channel: wireOtherChannel, Thread: conv.Thread}
		// Labelled changes: the captured reply names the second root, or the
		// run's other channel; everything else is as captured.
		otherThreadAck := postHTTPResult{Status: http.StatusOK, Body: postAckMutate(t, captures[1].result.Body, func(top map[string]any) {
			postAckMessage(top)["thread_ts"] = wireOtherRoot
		})}
		otherChannelAck := postHTTPResult{Status: http.StatusOK, Body: postAckMutate(t, captures[2].result.Body, func(top map[string]any) {
			top["channel"] = wireOtherChannel
			postAckMessage(top)["channel"] = wireOtherChannel
		})}

		start := time.Now()
		log := &wireLog{}
		x := &wireExchange{t: t, log: log, since: func() time.Duration { return time.Since(start) }, answers: map[string][]postHTTPResult{
			"wire-thread":         {captures[0].result},
			"wire-other-channel":  {otherChannelAck},
			"wire-another-thread": {otherThreadAck},
		}}
		h := &wireHistory{log: log}
		e := newPartsExecutor(t)
		// The shipped pacer with Slack's one-second channel interval.
		admission := wireAdmission{log: log, next: newPacer(time.Second)}
		callbacks := wirePacedCallbacks(h, x)

		// A thread post, then a post in another channel, then a post in
		// another thread of the first channel.
		for _, d := range []struct {
			conv surface.Conversation
			key  string
		}{{conv, "wire-thread"}, {otherChannel, "wire-other-channel"}, {otherThread, "wire-another-thread"}} {
			res, err := deliverPacedPostParts(t.Context(), e, admission, d.conv, "text", []string{d.key}, 1, callbacks)
			if err != nil || !res.Complete || len(res.Refs) != 1 || res.Refs[0].Conv != d.conv {
				t.Fatalf("%s: result = %+v, %v", d.key, res, err)
			}
			requireWireBodies(t, d.conv, "text", []string{d.key}, x.bodies[len(x.bodies)-1:])
		}
		// Admission keys are exactly the channel and the method; the thread
		// never enters them.
		wantLog := []string{
			"history wire-thread", "admit " + conv.Channel + " chat.postMessage", "exchange wire-thread",
			"history wire-other-channel", "admit " + wireOtherChannel + " chat.postMessage", "exchange wire-other-channel",
			"history wire-another-thread", "admit " + conv.Channel + " chat.postMessage", "exchange wire-another-thread",
		}
		if !reflect.DeepEqual(log.events, wantLog) {
			t.Fatalf("events = %q, want %q", log.events, wantLog)
		}
		// Virtual time: the other channel is not delayed by the first; the
		// second thread of the first channel waits out that channel's interval.
		if wantAt := []time.Duration{0, 0, time.Second}; !reflect.DeepEqual(x.at, wantAt) {
			t.Fatalf("exchange times = %v, want %v", x.at, wantAt)
		}
	})
}
