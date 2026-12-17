package slack

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// These tests join the thread-open executor, the delivery executor and the
// post exchange through openThreadParent. Parent and reply acknowledgements
// are unchanged captures (threadOpenCaptureParentAck, threadOpenCaptureReplyAck).
// Every reconciliation fact is SYNTHETIC and normalized: no capture records an
// authoritative metadata search, so these facts only decide whether the
// executor may post. They prove nothing about recovering a lost post from
// Slack metadata. The other synthetic inputs are labelled where they appear.

const threadParentText = "[hataori] control start"

// threadParentReconcile answers every read with the same synthetic fact: a
// complete read with no matching post, or an unresolved (incomplete) one.
type threadParentReconcile struct {
	complete bool
	reads    []string
}

func (r *threadParentReconcile) read(_ context.Context, conv surface.Conversation, key string) (deliveryHistory, error) {
	r.reads = append(r.reads, key)
	return threadOpenCaptureSyntheticHistory(conv, key, r.complete), nil
}

func threadParentNoExchange(t *testing.T) threadParentExchange {
	t.Helper()
	return threadParentExchange{
		Reconcile: func(context.Context, surface.Conversation, string) (deliveryHistory, error) {
			t.Error("unexpected reconciliation")
			return deliveryHistory{}, nil
		},
		Exchange: func(context.Context, []byte) postHTTPResult {
			t.Error("unexpected post exchange")
			return postHTTPResult{}
		},
	}
}

// TestThreadParentExchangeReusesEstablishedRoots is the control for root reuse:
// every recorded trigger with its established root opens that root's thread
// with no reconciliation and no post exchange.
func TestThreadParentExchangeReusesEstablishedRoots(t *testing.T) {
	for _, tr := range threadOpenCaptureTriggers(t) {
		t.Run(tr.name, func(t *testing.T) {
			e := newThreadOpenCaptureExecutor(t)
			request := threadOpenCaptureRequest(tr.facts, establishedRoot(t, tr.facts))
			want := surface.Conversation{Channel: tr.facts.Channel, Thread: tr.wantRoot}
			for range 2 {
				got, err := openThreadParent(context.Background(), e, request, threadParentNoExchange(t))
				if err != nil || got != want {
					t.Fatalf("open = %+v, %v; want %+v", got, err, want)
				}
			}
		})
	}
	// A trigger bound to a root it does not belong to is refused, and no
	// parent is posted in its place.
	reply := threadOpenCaptureTriggers(t)[1].facts
	got, err := openThreadParent(context.Background(), newThreadOpenCaptureExecutor(t),
		threadOpenCaptureRequest(reply, reply.ID), threadParentNoExchange(t))
	requireThreadOpenFailure(t, got, err)
	if !errors.Is(err, errThreadOpenRefused) {
		t.Fatalf("err = %v", err)
	}
}

// TestThreadParentExchangeBindsCapturedChannelParent: a control start sends one
// channel-target body carrying exactly its operation key, the captured
// channel-parent acknowledgement becomes the root, and repeats reuse it.
func TestThreadParentExchangeBindsCapturedChannelParent(t *testing.T) {
	capture := loadPostAckCapture(t, threadOpenCaptureParentAck)
	target := surface.Conversation{Channel: threadOpenCaptureBotChannel}
	if capture.pending != target {
		t.Fatalf("captured parent target = %+v", capture.pending)
	}
	e := newThreadOpenCaptureExecutor(t)
	request := threadOpenCaptureControl(t, threadOpenCaptureBotChannel)
	f := &exchangeFake{answers: []func(context.Context) postHTTPResult{answer(capture.result)}}
	r := &threadParentReconcile{complete: true}
	parent := threadParentExchange{Text: threadParentText, Reconcile: r.read, Exchange: f.exchange}

	want := surface.Conversation{Channel: threadOpenCaptureBotChannel, Thread: threadOpenCaptureParentTS}
	for range 3 {
		got, err := openThreadParent(context.Background(), e, request, parent)
		if err != nil || got != want {
			t.Fatalf("open = %+v, %v; want %+v", got, err, want)
		}
	}
	if len(r.reads) != 1 || r.reads[0] != threadOpenCaptureOperation || len(f.bodies) != 1 {
		t.Fatalf("reads %q, exchanges %d; want one read and one exchange for the operation", r.reads, len(f.bodies))
	}

	// The exchanged body is encodePostRequest's output for the channel target
	// and the operation key, unchanged: no thread_ts, the key in metadata.
	wantBody, err := encodePostRequest(exchangeContent(t, target, threadParentText, threadOpenCaptureOperation))
	if err != nil || string(f.bodies[0]) != string(wantBody) {
		t.Fatalf("body = %s, want %s (%v)", f.bodies[0], wantBody, err)
	}
	body := postRequestObject(t, threadOpenCaptureParentAck, f.bodies[0])
	if _, threaded := body["thread_ts"]; threaded || body["channel"] != capture.pending.Channel {
		t.Fatalf("body target = %v, thread_ts present = %v", body["channel"], threaded)
	}
	metadata, _ := body["metadata"].(map[string]any)
	payload, _ := metadata["event_payload"].(map[string]any)
	if metadata["event_type"] != deliveryEventType || payload["key"] != threadOpenCaptureOperation {
		t.Fatalf("body metadata = %v", body["metadata"])
	}

	// The parent belongs to this operation only: another key on the same
	// executor is refused without a second exchange.
	other := request
	other.Operation = "capture/other"
	got, err := openThreadParent(context.Background(), e, other, parent)
	requireThreadOpenFailure(t, got, err)
	if len(f.bodies) != 1 {
		t.Fatalf("exchanges = %d", len(f.bodies))
	}
}

// TestThreadParentExchangeRefusesUnconfirmedParents: a reply acknowledgement,
// an acknowledgement for a foreign channel, a malformed or lost response and a
// caller that stopped waiting all leave no thread conversation. Afterwards an
// unresolved reconciliation never leads to a second exchange.
func TestThreadParentExchangeRefusesUnconfirmedParents(t *testing.T) {
	parentAck := loadPostAckCapture(t, threadOpenCaptureParentAck)
	replyAck := loadPostAckCapture(t, threadOpenCaptureReplyAck)
	if replyAck.pending != (surface.Conversation{Channel: threadOpenCaptureBotChannel, Thread: threadOpenCaptureParentTS}) {
		t.Fatalf("captured reply target = %+v", replyAck.pending)
	}
	body := string(parentAck.result.Body)
	for _, c := range []struct {
		name    string
		channel string
		answer  func(context.Context, context.CancelFunc) postHTTPResult
		want    error
	}{
		{"reply acknowledgement", threadOpenCaptureBotChannel,
			func(context.Context, context.CancelFunc) postHTTPResult { return replyAck.result }, errPostAckMismatch},
		// The request names a channel the captured parent was not posted to.
		{"foreign channel", "C0000000999",
			func(context.Context, context.CancelFunc) postHTTPResult { return parentAck.result }, errPostAckMismatch},
		// SYNTHETIC: the captured parent acknowledgement cut short.
		{"malformed response", threadOpenCaptureBotChannel,
			func(context.Context, context.CancelFunc) postHTTPResult {
				return postHTTPResult{Status: http.StatusOK, Body: []byte(body[:len(body)/2])}
			}, errPostAckMalformed},
		// SYNTHETIC: the transport lost the answer.
		{"lost response", threadOpenCaptureBotChannel,
			func(context.Context, context.CancelFunc) postHTTPResult {
				return postHTTPResult{Err: errors.New(exchangeSecret)}
			}, errPostAckTransport},
		// The service answered with the captured parent, but the caller
		// stopped waiting first.
		{"caller stopped waiting", threadOpenCaptureBotChannel,
			func(_ context.Context, cancel context.CancelFunc) postHTTPResult { cancel(); return parentAck.result },
			errPostExchangeCanceled},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			e := newThreadOpenCaptureExecutor(t)
			request := threadOpenCaptureControl(t, c.channel)
			f := &exchangeFake{answers: []func(context.Context) postHTTPResult{
				func(ctx context.Context) postHTTPResult { return c.answer(ctx, cancel) },
			}}
			r := &threadParentReconcile{complete: true}
			parent := threadParentExchange{Text: threadParentText, Reconcile: r.read, Exchange: f.exchange}

			got, err := openThreadParent(ctx, e, request, parent)
			requireThreadOpenFailure(t, got, err)
			if !errors.Is(err, c.want) && !errors.Is(err, context.Canceled) {
				t.Fatalf("err = %v; want %v", err, c.want)
			}
			if strings.Contains(err.Error(), exchangeSecret) {
				t.Fatalf("error echoes the exchange: %v", err)
			}
			if len(r.reads) != 1 || len(f.bodies) != 1 {
				t.Fatalf("reads %d, exchanges %d; want one of each", len(r.reads), len(f.bodies))
			}

			// The post is uncertain. An unresolved read neither reuses a
			// parent nor posts again.
			r.complete = false
			got, err = openThreadParent(context.Background(), e, request, parent)
			requireThreadOpenFailure(t, got, err)
			if !errors.Is(err, errDeliveryHistory) || len(r.reads) != 2 || len(f.bodies) != 1 {
				t.Fatalf("after refusal: err=%v reads=%d exchanges=%d", err, len(r.reads), len(f.bodies))
			}
		})
	}
}

// An unresolved first reconciliation, or one that fails, never posts.
func TestThreadParentExchangeUnresolvedHistoryNeverPosts(t *testing.T) {
	for _, c := range []struct {
		name string
		read func(context.Context, surface.Conversation, string) (deliveryHistory, error)
		want error
	}{
		{"incomplete", (&threadParentReconcile{complete: false}).read, errDeliveryHistory},
		{"read failed", func(context.Context, surface.Conversation, string) (deliveryHistory, error) {
			return deliveryHistory{}, errors.New("synthetic: history unavailable")
		}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newThreadOpenCaptureExecutor(t)
			parent := threadParentNoExchange(t)
			parent.Text, parent.Reconcile = threadParentText, c.read
			for range 2 {
				got, err := openThreadParent(context.Background(), e, threadOpenCaptureControl(t, threadOpenCaptureBotChannel), parent)
				requireThreadOpenFailure(t, got, err)
				if c.want != nil && !errors.Is(err, c.want) {
					t.Fatalf("err = %v; want %v", err, c.want)
				}
			}
		})
	}
}

// TestThreadParentExchangeBindsExactTarget is the control for exact parent
// target binding: the post callback writes only the channel target and
// operation key it was built for. A threaded or foreign target, or another
// key, is refused before the exchange.
func TestThreadParentExchangeBindsExactTarget(t *testing.T) {
	capture := loadPostAckCapture(t, threadOpenCaptureParentAck)
	request := threadOpenCaptureControl(t, threadOpenCaptureBotChannel)
	f := &exchangeFake{answers: []func(context.Context) postHTTPResult{answer(capture.result)}}
	callbacks, err := threadParentCallbacks(request, threadParentExchange{
		Text: threadParentText, Reconcile: (&threadParentReconcile{complete: true}).read, Exchange: f.exchange,
	})
	if err != nil {
		t.Fatal(err)
	}
	target := surface.Conversation{Channel: threadOpenCaptureBotChannel}
	for _, c := range []struct {
		name string
		conv surface.Conversation
		key  string
	}{
		{"reply target", surface.Conversation{Channel: threadOpenCaptureBotChannel, Thread: threadOpenCaptureParentTS}, threadOpenCaptureOperation},
		{"foreign channel", surface.Conversation{Channel: "C0000000999"}, threadOpenCaptureOperation},
		{"foreign key", target, "capture/other"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := callbacks.post(context.Background(), c.conv, c.key)
			if !errors.Is(err, errDeliveryTicket) || got != (deliveryResult{}) || len(f.bodies) != 0 {
				t.Fatalf("post = %+v, %v after %d exchanges", got, err, len(f.bodies))
			}
		})
	}
	got, err := callbacks.post(context.Background(), target, threadOpenCaptureOperation)
	want := deliveryResult{Accepted: true, Key: threadOpenCaptureOperation,
		Ref: surface.MessageRef{Conv: target, ID: threadOpenCaptureParentTS}}
	if err != nil || got != want || len(f.bodies) != 1 {
		t.Fatalf("post = %+v, %v after %d exchanges; want %+v", got, err, len(f.bodies), want)
	}
}

// A parent that is not one bounded post, or a missing dependency, is refused
// before any reconciliation or exchange.
func TestThreadParentExchangeRefusesInvalidInput(t *testing.T) {
	request := threadOpenCaptureControl(t, threadOpenCaptureBotChannel)
	e := newThreadOpenCaptureExecutor(t)
	for _, c := range []struct {
		name   string
		e      *threadOpenExecutor
		change func(*threadParentExchange)
		want   error
	}{
		{"empty text", e, func(p *threadParentExchange) { p.Text = "" }, errThreadParentContent},
		{"two parts", e, func(p *threadParentExchange) { p.Text = strings.Repeat("a", markdownCharacterLimit+1) }, errThreadParentContent},
		{"invalid UTF-8", e, func(p *threadParentExchange) { p.Text = "parent \xff" }, errThreadParentContent},
		{"no reconciliation", e, func(p *threadParentExchange) { p.Reconcile = nil }, errThreadParentInvalid},
		{"no exchange", e, func(p *threadParentExchange) { p.Exchange = nil }, errThreadParentInvalid},
		{"no executor", nil, func(*threadParentExchange) {}, errThreadParentInvalid},
	} {
		t.Run(c.name, func(t *testing.T) {
			parent := threadParentNoExchange(t)
			parent.Text = threadParentText
			c.change(&parent)
			got, err := openThreadParent(context.Background(), c.e, request, parent)
			requireThreadOpenFailure(t, got, err)
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v; want %v", err, c.want)
			}
		})
	}
}
