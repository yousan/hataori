package slack

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

// Exercise the production composition with committed acknowledgements and
// labelled adversarial mutations. wireHistory supplies synthetic normalized
// reconciliation facts; neither it nor these tests proves metadata recovery
// or live Slack acceptance. Admission uses a recorder or the virtual clock.
func TestPacedPostExchangeCapturedParts(t *testing.T) {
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
	callbacks := pacedPostExchangeCallbacks{history: h.read, exchange: x.exchange}
	want := postPartsResult{Refs: refs, Parts: 3, Complete: true}
	res, err := deliverPacedPostExchange(t.Context(), e, wireAdmission{log: log}, conv, threePartText, threePartKeys, 4, callbacks)
	if err != nil || !reflect.DeepEqual(res, want) {
		t.Fatalf("result = %+v, %v; want %+v", res, err, want)
	}
	admit := "admit " + conv.Channel + " chat.postMessage"
	wantLog := []string{"history key-a", admit, "exchange key-a", "history key-b", admit, "exchange key-b", "history key-c", admit, "exchange key-c"}
	if !reflect.DeepEqual(log.events, wantLog) || len(x.bodies) != 3 {
		t.Fatalf("events = %q, exchanges = %d", log.events, len(x.bodies))
	}
	requireWireBodies(t, conv, threePartText, threePartKeys, x.bodies)
	log.events = nil
	again, err := deliverPacedPostExchange(t.Context(), e, wireAdmission{log: log}, conv, threePartText, threePartKeys, 4, callbacks)
	if err != nil || !reflect.DeepEqual(again, want) || len(log.events) != 0 || len(x.bodies) != 3 {
		t.Fatalf("repeat = %+v, %v; events = %q, exchanges = %d", again, err, log.events, len(x.bodies))
	}
}

func TestPacedPostExchangePendingKeyIgnoresResponseMetadata(t *testing.T) {
	for _, file := range []string{
		"formats-2026-11-28/00015-format-channel-metadata.json",
		"formats-2026-11-28/00027-format-thread-metadata.json",
	} {
		t.Run(file, func(t *testing.T) {
			capture := loadPostAckCapture(t, file)
			log := &wireLog{}
			x := &wireExchange{t: t, log: log, answers: map[string][]postHTTPResult{
				"pending-key": {capture.result},
				// The echo's capture-341 must not confirm this second key
				// while the first pending-key request is being acknowledged.
				"capture-341": {capture.result},
			}}
			h := &wireHistory{log: log}
			e := newPartsExecutor(t)
			callbacks := pacedPostExchangeCallbacks{history: h.read, exchange: x.exchange}
			want := postPartsResult{Refs: []surface.MessageRef{{Conv: capture.pending, ID: wireCapturedTS(t, capture)}}, Parts: 1, Complete: true}
			for _, key := range []string{"pending-key", "capture-341", "pending-key"} {
				res, err := deliverPacedPostExchange(t.Context(), e, wireAdmission{log: log}, capture.pending, "text", []string{key}, 3, callbacks)
				if err != nil || !reflect.DeepEqual(res, want) {
					t.Fatalf("%s: result = %+v, %v", key, res, err)
				}
			}
			admit := "admit " + capture.pending.Channel + " chat.postMessage"
			wantLog := []string{"history pending-key", admit, "exchange pending-key", "history capture-341", admit, "exchange capture-341"}
			if !reflect.DeepEqual(log.events, wantLog) || len(x.bodies) != 2 {
				t.Fatalf("events = %q, exchanges = %d", log.events, len(x.bodies))
			}
			requireWireBodies(t, capture.pending, "text", []string{"pending-key"}, x.bodies[:1])
			requireWireBodies(t, capture.pending, "text", []string{"capture-341"}, x.bodies[1:])
		})
	}
}

// A compiling control changing the production uncertain classification to
// pacedNotApplied fails this test by making a second exchange. A control
// promoting the failed response to acceptance fails its prefix assertion.
func TestPacedPostExchangeUncertainMiddleNeverRetries(t *testing.T) {
	conv, captures := loadWireThread(t)
	cases := []struct {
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
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			log := &wireLog{}
			x := &wireExchange{t: t, log: log, answers: map[string][]postHTTPResult{
				"key-a": {captures[0].result},
				"key-b": {tc.result, captures[1].result},
				"key-c": {captures[2].result},
			}}
			h := &wireHistory{log: log}
			e := newPartsExecutor(t)
			callbacks := pacedPostExchangeCallbacks{history: h.read, exchange: func(ctx context.Context, body []byte) postHTTPResult {
				result := x.exchange(ctx, body)
				if tc.cancel && wireBodyKey(t, body) == "key-b" {
					cancel()
				}
				return result
			}}
			res, err := deliverPacedPostExchange(ctx, e, wireAdmission{log: log}, conv, threePartText, threePartKeys, 4, callbacks)
			partial := postPartsResult{Refs: []surface.MessageRef{{Conv: conv, ID: wireCapturedTS(t, captures[0])}}, Parts: 3}
			var partErr *postPartError
			if !errors.Is(err, tc.want) || !errors.As(err, &partErr) || partErr.Part != 1 || !reflect.DeepEqual(res, partial) {
				t.Fatalf("result = %+v, %v; want prefix %+v, part 1, %v", res, err, partial, tc.want)
			}
			requireNoLeak(t, "uncertain exchange", err, "ratelimited", conv.Channel, conv.Thread)
			admit := "admit " + conv.Channel + " chat.postMessage"
			wantLog := []string{"history key-a", admit, "exchange key-a", "history key-b", admit, "exchange key-b"}
			if !reflect.DeepEqual(log.events, wantLog) || len(x.bodies) != 2 {
				t.Fatalf("events = %q, exchanges = %d; uncertain write retried or later part started", log.events, len(x.bodies))
			}
			requireWireBodies(t, conv, threePartText, threePartKeys, x.bodies)

			// A later explicit invocation must consult normalized history for
			// key-b again. Incomplete history cannot authorize another write.
			log.events = nil
			h.unknown = map[string]bool{"key-b": true}
			callbacks.exchange = x.exchange
			again, err := deliverPacedPostExchange(t.Context(), e, wireAdmission{log: log}, conv, threePartText, threePartKeys, 4, callbacks)
			if !errors.Is(err, errDeliveryHistory) || !reflect.DeepEqual(again, partial) || !reflect.DeepEqual(log.events, []string{"history key-b"}) || len(x.bodies) != 2 {
				t.Fatalf("incomplete reconciliation = %+v, %v; events %q, exchanges %d", again, err, log.events, len(x.bodies))
			}
			// Synthetic complete history finds the uncertain part. Its
			// captured reference is then reused; only key-c gets a new write.
			log.events = nil
			h.unknown = nil
			h.found = map[string]surface.MessageRef{"key-b": {Conv: conv, ID: wireCapturedTS(t, captures[1])}}
			want := postPartsResult{Refs: append(append([]surface.MessageRef(nil), partial.Refs...), h.found["key-b"], surface.MessageRef{Conv: conv, ID: wireCapturedTS(t, captures[2])}), Parts: 3, Complete: true}
			again, err = deliverPacedPostExchange(t.Context(), e, wireAdmission{log: log}, conv, threePartText, threePartKeys, 4, callbacks)
			wantLog = []string{"history key-b", "history key-c", admit, "exchange key-c"}
			if err != nil || !reflect.DeepEqual(again, want) || !reflect.DeepEqual(log.events, wantLog) || len(x.bodies) != 3 {
				t.Fatalf("reconciled result = %+v, %v; events %q, exchanges %d", again, err, log.events, len(x.bodies))
			}
		})
	}
}

func TestPacedPostExchangeValidatesBeforeAdmission(t *testing.T) {
	for _, mode := range []string{"empty last key", "duplicate last key", "missing key", "extra key", "invalid text", "missing channel", "missing executor", "missing admission", "missing history", "missing exchange", "zero attempts", "negative attempts", "already canceled"} {
		t.Run(mode, func(t *testing.T) {
			conv, _ := loadWireThread(t)
			text, keys, attempts := threePartText, threePartKeys, 3
			log := &wireLog{}
			x := &wireExchange{t: t, log: log}
			h := &wireHistory{log: log}
			e := newPartsExecutor(t)
			var admission pacedAdmission = wireAdmission{log: log}
			callbacks := pacedPostExchangeCallbacks{history: h.read, exchange: x.exchange}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch mode {
			case "empty last key":
				keys = []string{"key-a", "key-b", ""}
			case "duplicate last key":
				keys = []string{"key-a", "key-b", "key-a"}
			case "missing key":
				keys = threePartKeys[:2]
			case "extra key":
				keys = append(append([]string(nil), threePartKeys...), "key-d")
			case "invalid text":
				text = "invalid\xff"
			case "missing channel":
				conv.Channel = ""
			case "missing executor":
				e = nil
			case "missing admission":
				admission = nil
			case "missing history":
				callbacks.history = nil
			case "missing exchange":
				callbacks.exchange = nil
			case "zero attempts":
				attempts = 0
			case "negative attempts":
				attempts = -1
			case "already canceled":
				cancel()
			}
			res, err := deliverPacedPostExchange(ctx, e, admission, conv, text, keys, attempts, callbacks)
			if err == nil || res.Complete || len(res.Refs) != 0 || len(log.events) != 0 || len(x.bodies) != 0 {
				t.Fatalf("result = %+v, %v; events %q, exchanges %d", res, err, log.events, len(x.bodies))
			}
		})
	}
}

func TestPacedPostExchangeChannelAndThreadsSharePacing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		conv, captures := loadWireThread(t)
		channel := loadPostAckCapture(t, "bot-2026-11-28/00012-post-metadata.json")
		if channel.pending.Channel != conv.Channel || channel.pending.Thread != "" {
			t.Fatal("captures must share a channel")
		}
		// Labelled mutation of a captured reply to a different thread root.
		otherThread := surface.Conversation{Channel: conv.Channel, Thread: wireOtherRoot}
		otherAck := postHTTPResult{Status: http.StatusOK, Body: postAckMutate(t, captures[1].result.Body, func(top map[string]any) {
			postAckMessage(top)["thread_ts"] = otherThread.Thread
		})}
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
			"thread":        {captures[0].result},
			"other-thread":  {otherAck},
		}}
		h := &wireHistory{log: log}
		e := newPartsExecutor(t)
		admission := wireAdmission{log: log, next: newPacer(time.Second)}
		callbacks := pacedPostExchangeCallbacks{history: h.read, exchange: x.exchange}
		var wantLog []string
		for _, d := range []struct {
			conv surface.Conversation
			key  string
		}{{channel.pending, "channel"}, {otherChannel, "other-channel"}, {conv, "thread"}, {otherThread, "other-thread"}} {
			res, err := deliverPacedPostExchange(t.Context(), e, admission, d.conv, "text", []string{d.key}, 3, callbacks)
			if err != nil || !res.Complete || len(res.Refs) != 1 || res.Refs[0].Conv != d.conv {
				t.Fatalf("%s: result = %+v, %v", d.key, res, err)
			}
			requireWireBodies(t, d.conv, "text", []string{d.key}, x.bodies[len(x.bodies)-1:])
			wantLog = append(wantLog, "history "+d.key, "admit "+d.conv.Channel+" chat.postMessage", "exchange "+d.key)
		}
		if !reflect.DeepEqual(log.events, wantLog) || !reflect.DeepEqual(x.at, []time.Duration{0, 0, time.Second, 2 * time.Second}) || len(x.bodies) != 4 {
			t.Fatalf("events = %q; exchange times = %v, exchanges = %d", log.events, x.at, len(x.bodies))
		}
	})
}
