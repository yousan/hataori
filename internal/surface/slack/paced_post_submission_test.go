package slack

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

// These tests deliver a retained postSubmission through the shipped paced
// exchange with the committed chat.postMessage acknowledgements of
// paced_post_wire_test.go, unchanged unless a change is labelled where it is
// made. wireHistory is synthetic normalized reconciliation evidence: it proves
// nothing about recovering a post from Slack metadata. Admission is recorded
// only, or the shipped pacer on synctest's virtual clock.
//
// Removing any of these behaviors fails a named test:
//   - the immutable binding (newPostSubmission's copy of the caller's keys):
//     TestPacedPostSubmissionCapturedParts and
//     TestPacedPostSubmissionUncertainMiddleKeepsRetainedBytes;
//   - pacing admission (deliverPacedExchange calling the exchange outside
//     callPaced, or admitting the thread instead of the channel):
//     TestPacedPostSubmissionCapturedParts and
//     TestPacedPostSubmissionSharesChannelPacing;
//   - the uncertainty stop (classifying a failed exchange as not applied, so
//     that callPaced writes it again):
//     TestPacedPostSubmissionUncertainMiddleKeepsRetainedBytes.

// newWireSubmission builds a submission from a copy of keys and then scrambles
// that copy, as a caller that reuses its slice would.
func newWireSubmission(t *testing.T, conv surface.Conversation, text string, keys []string) *postSubmission {
	t.Helper()
	own := append([]string(nil), keys...)
	s, err := newPostSubmission(conv, text, own)
	if err != nil {
		t.Fatal(err)
	}
	for i := range own {
		own[i] = "key-z"
	}
	if len(own) == 3 {
		scrambleKeys(own)
	}
	return s
}

// wireBodiesFor returns the recorded bodies sent under key, in order.
func wireBodiesFor(t *testing.T, bodies [][]byte, key string) [][]byte {
	t.Helper()
	var out [][]byte
	for _, body := range bodies {
		if wireBodyKey(t, body) == key {
			out = append(out, body)
		}
	}
	return out
}

func TestPacedPostSubmissionCapturedParts(t *testing.T) {
	conv, captures := loadWireThread(t)
	log := &wireLog{}
	x := &wireExchange{t: t, log: log, answers: map[string][]postHTTPResult{}}
	var refs []surface.MessageRef
	for i, key := range threePartKeys {
		x.answers[key] = []postHTTPResult{captures[i].result}
		refs = append(refs, surface.MessageRef{Conv: conv, ID: wireCapturedTS(t, captures[i])})
	}
	h := &wireHistory{log: log}
	e := newPartsExecutor(t)
	s := newWireSubmission(t, conv, threePartText, threePartKeys)
	callbacks := pacedPostExchangeCallbacks{history: h.read, exchange: x.exchange}

	want := postPartsResult{Refs: refs, Parts: 3, Complete: true}
	res, err := s.deliverPacedExchange(t.Context(), e, wireAdmission{log: log}, 4, callbacks)
	if err != nil || !reflect.DeepEqual(res, want) {
		t.Fatalf("result = %+v, %v; want %+v", res, err, want)
	}
	admit := "admit " + conv.Channel + " chat.postMessage"
	wantLog := []string{"history key-a", admit, "exchange key-a", "history key-b", admit, "exchange key-b", "history key-c", admit, "exchange key-c"}
	if !reflect.DeepEqual(log.events, wantLog) || len(x.bodies) != 3 {
		t.Fatalf("events = %q, exchanges = %d; want %q", log.events, len(x.bodies), wantLog)
	}
	// Exact bytes: each body is encodePostRequest's output for the part built
	// for its original key, whatever the caller did to its key slice.
	requireWireBodies(t, conv, threePartText, threePartKeys, x.bodies)
	for i, key := range threePartKeys {
		if got := wireBodyKey(t, x.bodies[i]); got != key {
			t.Fatalf("exchange %d carries %q, want %q", i, got, key)
		}
	}

	// The executor recorded every part: an explicit repeat reads no history,
	// asks no admission and writes nothing.
	log.events = nil
	again, err := s.deliverPacedExchange(t.Context(), e, wireAdmission{log: log}, 4, callbacks)
	if err != nil || !reflect.DeepEqual(again, want) || len(log.events) != 0 || len(x.bodies) != 3 {
		t.Fatalf("repeat = %+v, %v; events %q, exchanges %d", again, err, log.events, len(x.bodies))
	}
}

func TestPacedPostSubmissionValidatesBeforeCallbacks(t *testing.T) {
	for _, mode := range []string{"no submission", "keys without parts", "parts without keys", "no executor", "no queue", "no admission", "no history", "no exchange", "zero attempts", "negative attempts", "already canceled"} {
		t.Run(mode, func(t *testing.T) {
			conv, _ := loadWireThread(t)
			log := &wireLog{}
			x := &wireExchange{t: t, log: log}
			h := &wireHistory{log: log}
			e := newPartsExecutor(t)
			s := newWireSubmission(t, conv, threePartText, threePartKeys)
			var admission pacedAdmission = wireAdmission{log: log}
			callbacks := pacedPostExchangeCallbacks{history: h.read, exchange: x.exchange}
			attempts := 3
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			want := errPacedInvalid
			switch mode {
			case "no submission":
				s = nil
			case "keys without parts":
				s = &postSubmission{conv: s.conv, keys: s.keys, parts: s.parts[:2]}
			case "parts without keys":
				s = &postSubmission{conv: s.conv, keys: s.keys[:2], parts: s.parts}
			case "no executor":
				e = nil
			case "no queue":
				e = &deliveryExecutor{}
			case "no admission":
				admission = nil
			case "no history":
				callbacks.history = nil
			case "no exchange":
				callbacks.exchange = nil
			case "zero attempts":
				attempts = 0
			case "negative attempts":
				attempts = -1
			case "already canceled":
				cancel()
				want = context.Canceled
			}
			res, err := s.deliverPacedExchange(ctx, e, admission, attempts, callbacks)
			if !errors.Is(err, want) || res.Complete || len(res.Refs) != 0 || len(log.events) != 0 || len(x.bodies) != 0 {
				t.Fatalf("result = %+v, %v (want %v); events %q, exchanges %d", res, err, want, log.events, len(x.bodies))
			}
		})
	}
}

// The middle part's first exchange is uncertain. Every key-b queue holds a
// second, captured acceptance, and maxAttempts allows retries: only the
// uncertainty stop keeps that acceptance from being taken by a second write.
// The exchange then overwrites the body it was handed, and the caller has
// already scrambled its key slice; later explicit invocations must still send
// the first invocation's exact bytes and never resend the confirmed prefix.
func TestPacedPostSubmissionUncertainMiddleKeepsRetainedBytes(t *testing.T) {
	conv, captures := loadWireThread(t)
	ref := func(i int) surface.MessageRef {
		return surface.MessageRef{Conv: conv, ID: wireCapturedTS(t, captures[i])}
	}
	admit := "admit " + conv.Channel + " chat.postMessage"
	uncertain := []struct {
		name   string
		result postHTTPResult
		cancel bool
		want   error
	}{
		{"transport", postHTTPResult{Err: errors.New(exchangeSecret)}, false, errPostAckTransport},
		{"alleged rate limit", postHTTPResult{Err: errors.New("ratelimited Retry-After: 1 " + exchangeSecret)}, false, errPostAckTransport},
		{"canceled after success", captures[1].result, true, context.Canceled},
		// Adversarial truncation of a capture, not a new service response.
		{"malformed", postHTTPResult{Status: http.StatusOK, Body: captures[1].result.Body[:len(captures[1].result.Body)/2]}, false, errPostAckMalformed},
		// Labelled changes to captured identity fields.
		{"wrong thread", postHTTPResult{Status: http.StatusOK, Body: postAckMutate(t, captures[1].result.Body, func(top map[string]any) {
			postAckMessage(top)["thread_ts"] = wireOtherRoot
		})}, false, errPostAckMismatch},
		{"wrong channel", postHTTPResult{Status: http.StatusOK, Body: postAckMutate(t, captures[1].result.Body, func(top map[string]any) {
			top["channel"] = wireOtherChannel
			postAckMessage(top)["channel"] = wireOtherChannel
		})}, false, errPostAckMismatch},
		// Labelled API-error mutation: no fabricated HTTP 429 evidence.
		{"alleged API rate limit", postHTTPResult{Status: http.StatusOK, Body: postAckMutate(t, captures[1].result.Body, func(top map[string]any) {
			top["ok"], top["error"] = false, "ratelimited"
		})}, false, errPostAckRejected},
	}
	repeats := []struct {
		name   string
		found  bool // synthetic history finds key-b, not a Slack payload
		events []string
	}{
		{"synthetic history finds it", true, []string{"history key-b", "history key-c", admit, "exchange key-c"}},
		{"synthetic history lacks it", false, []string{"history key-b", admit, "exchange key-b", "history key-c", admit, "exchange key-c"}},
	}
	for _, u := range uncertain {
		for _, r := range repeats {
			t.Run(u.name+"/"+r.name, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				log := &wireLog{}
				x := &wireExchange{t: t, log: log, answers: map[string][]postHTTPResult{
					"key-a": {captures[0].result},
					"key-b": {u.result, captures[1].result},
				}}
				h := &wireHistory{log: log}
				e := newPartsExecutor(t)
				s := newWireSubmission(t, conv, threePartText, threePartKeys)
				exchanges := 0
				// The exchange is handed the body; this one overwrites it in
				// place after it was recorded.
				mutating := func(ctx context.Context, body []byte) postHTTPResult {
					exchanges++
					result := x.exchange(ctx, body)
					if u.cancel && wireBodyKey(t, body) == "key-b" {
						cancel()
					}
					for i := range body {
						body[i] = 'z'
					}
					return result
				}
				callbacks := pacedPostExchangeCallbacks{history: h.read, exchange: mutating}

				res, err := s.deliverPacedExchange(ctx, e, wireAdmission{log: log}, 4, callbacks)
				partial := postPartsResult{Refs: []surface.MessageRef{ref(0)}, Parts: 3}
				var partErr *postPartError
				if !errors.Is(err, u.want) || !errors.As(err, &partErr) || partErr.Part != 1 || !reflect.DeepEqual(res, partial) {
					t.Fatalf("result = %+v, %v; want prefix %+v, part 1, %v", res, err, partial, u.want)
				}
				requireNoLeak(t, u.name, err, "ratelimited", "key-b", conv.Channel, conv.Thread, wireOtherChannel, wireOtherRoot)
				wantFirst := []string{"history key-a", admit, "exchange key-a", "history key-b", admit, "exchange key-b"}
				if !reflect.DeepEqual(log.events, wantFirst) || exchanges != 2 {
					t.Fatalf("events = %q, exchanges = %d; uncertain write retried or later part started", log.events, exchanges)
				}
				requireWireBodies(t, conv, threePartText, threePartKeys, x.bodies)
				firstB := wireBodiesFor(t, x.bodies, "key-b")[0]

				// Incomplete synthetic history cannot authorize another write.
				log.events = nil
				h.unknown = map[string]bool{"key-b": true}
				again, err := s.deliverPacedExchange(t.Context(), e, wireAdmission{log: log}, 4, callbacks)
				if !errors.Is(err, errDeliveryHistory) || !reflect.DeepEqual(again, partial) || !reflect.DeepEqual(log.events, []string{"history key-b"}) || exchanges != 2 {
					t.Fatalf("incomplete reconciliation = %+v, %v; events %q, exchanges %d", again, err, log.events, exchanges)
				}

				// Complete synthetic history decides key-b. Part 0 is reused
				// without history, admission or write.
				log.events = nil
				h.unknown = nil
				if r.found {
					h.found = map[string]surface.MessageRef{"key-b": ref(1)}
					// Drop key-b's spare acceptance: nothing may take it now.
					x.answers["key-b"] = nil
				}
				x.answers["key-c"] = []postHTTPResult{captures[2].result}
				want := postPartsResult{Refs: []surface.MessageRef{ref(0), ref(1), ref(2)}, Parts: 3, Complete: true}
				again, err = s.deliverPacedExchange(t.Context(), e, wireAdmission{log: log}, 4, callbacks)
				if err != nil || !reflect.DeepEqual(again, want) || !reflect.DeepEqual(log.events, r.events) {
					t.Fatalf("reconciled = %+v, %v; events %q, want %q", again, err, log.events, r.events)
				}
				requireWireBodies(t, conv, threePartText, threePartKeys, x.bodies)
				if n := len(wireBodiesFor(t, x.bodies, "key-a")); n != 1 {
					t.Fatalf("confirmed part 0 sent %d times", n)
				}
				bs := wireBodiesFor(t, x.bodies, "key-b")
				if wantB := map[bool]int{true: 1, false: 2}[r.found]; len(bs) != wantB {
					t.Fatalf("key-b sent %d times, want %d", len(bs), wantB)
				}
				if !bytes.Equal(bs[len(bs)-1], firstB) {
					t.Fatal("rewritten key-b differs from its first bytes")
				}
				if exchanges != len(x.bodies) {
					t.Fatalf("exchanges = %d, recorded bodies = %d", exchanges, len(x.bodies))
				}
			})
		}
	}
}

// A channel post, a post in another channel, and a three-part thread
// submission share one workspace pacer. The thread's parts wait on the
// channel's interval; the other channel does not.
func TestPacedPostSubmissionSharesChannelPacing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conv, captures := loadWireThread(t)
		channel := loadPostAckCapture(t, "bot-2026-11-28/00012-post-metadata.json")
		if channel.pending.Channel != conv.Channel || channel.pending.Thread != "" {
			t.Fatal("captures must share a channel")
		}
		// Labelled mutation of a channel acknowledgement to a different channel.
		otherChannel := surface.Conversation{Channel: wireOtherChannel}
		otherChannelAck := postHTTPResult{Status: http.StatusOK, Body: postAckMutate(t, channel.result.Body, func(top map[string]any) {
			top["channel"] = otherChannel.Channel
			postAckMessage(top)["channel"] = otherChannel.Channel
		})}
		start := time.Now()
		log := &wireLog{}
		x := &wireExchange{t: t, log: log, since: func() time.Duration { return time.Since(start) }, answers: map[string][]postHTTPResult{
			"channel":       {channel.result},
			"other-channel": {otherChannelAck},
		}}
		for i, key := range threePartKeys {
			x.answers[key] = []postHTTPResult{captures[i].result}
		}
		h := &wireHistory{log: log}
		e := newPartsExecutor(t)
		admission := wireAdmission{log: log, next: newPacer(time.Second)}
		callbacks := pacedPostExchangeCallbacks{history: h.read, exchange: x.exchange}

		var wantLog []string
		for _, d := range []struct {
			conv surface.Conversation
			text string
			keys []string
		}{{channel.pending, "text", []string{"channel"}}, {otherChannel, "text", []string{"other-channel"}}, {conv, threePartText, threePartKeys}} {
			s := newWireSubmission(t, d.conv, d.text, d.keys)
			res, err := s.deliverPacedExchange(t.Context(), e, admission, 3, callbacks)
			if err != nil || !res.Complete || len(res.Refs) != len(d.keys) {
				t.Fatalf("%v: result = %+v, %v", d.keys, res, err)
			}
			for _, ref := range res.Refs {
				if ref.Conv != d.conv {
					t.Fatalf("%v: reference for %+v", d.keys, ref.Conv)
				}
			}
			requireWireBodies(t, d.conv, d.text, d.keys, x.bodies[len(x.bodies)-len(d.keys):])
			for _, key := range d.keys {
				wantLog = append(wantLog, "history "+key, "admit "+d.conv.Channel+" chat.postMessage", "exchange "+key)
			}
		}
		wantAt := []time.Duration{0, 0, time.Second, 2 * time.Second, 3 * time.Second}
		if !reflect.DeepEqual(log.events, wantLog) || !reflect.DeepEqual(x.at, wantAt) || len(x.bodies) != 5 {
			t.Fatalf("events = %q; exchange times = %v, want %v; exchanges = %d", log.events, x.at, wantAt, len(x.bodies))
		}
	})
}
