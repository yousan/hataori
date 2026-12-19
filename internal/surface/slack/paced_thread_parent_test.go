package slack

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

// These tests join openPacedThreadParent with the thread-open executor, the
// delivery executor, the post exchange and the shared admission fixture of
// the paced post tests (wireAdmission, optionally over the shipped pacer on
// synctest's virtual clock). Acknowledgements are unchanged captures:
// threadOpenCaptureParentAck for the parent and wireThreadCaptures for replies
// to it. Reconciliation is wireHistory's SYNTHETIC normalized evidence: it
// proves nothing about recovering a lost post from Slack metadata. Every other
// synthetic input is labelled where it appears.
//
// Removing either behavior of this composition fails a named test:
//   - pacing the parent (callPaced's admission before the exchange):
//     TestPacedThreadParentAdmitsBeforeTheOneWrite and
//     TestPacedThreadParentSharesChannelPacing;
//   - root reuse without any request (no history, admission or exchange on a
//     trigger): TestPacedThreadParentReusesRootsWithoutPacing.

// pacedParentFixture is one control start's dependencies, all logging to one
// ordered event list.
type pacedParentFixture struct {
	log      *wireLog
	history  *wireHistory
	exchange *wireExchange
	parent   pacedThreadParentExchange
}

func newPacedParentFixture(t *testing.T, next pacedAdmission, answers ...postHTTPResult) *pacedParentFixture {
	t.Helper()
	log := &wireLog{}
	f := &pacedParentFixture{
		log:      log,
		history:  &wireHistory{log: log},
		exchange: &wireExchange{t: t, log: log, answers: map[string][]postHTTPResult{threadOpenCaptureOperation: answers}},
	}
	f.parent = pacedThreadParentExchange{
		Parent:    threadParentExchange{Text: threadParentText, Reconcile: f.history.read, Exchange: f.exchange.exchange},
		Admission: wireAdmission{log: log, next: next},
	}
	return f
}

const pacedParentAdmit = "admit " + threadOpenCaptureBotChannel + " chat.postMessage"

var (
	pacedParentConv   = surface.Conversation{Channel: threadOpenCaptureBotChannel}
	pacedParentThread = surface.Conversation{Channel: threadOpenCaptureBotChannel, Thread: threadOpenCaptureParentTS}
)

// TestPacedThreadParentReusesRootsWithoutPacing is the named regression for
// post-on-reuse: every recorded trigger with its established root is returned
// with no history, admission or exchange, and a contradictory root is refused
// the same way, without posting a parent in its place.
func TestPacedThreadParentReusesRootsWithoutPacing(t *testing.T) {
	triggers := threadOpenCaptureTriggers(t)
	for _, tr := range triggers {
		t.Run(tr.name, func(t *testing.T) {
			f := newPacedParentFixture(t, nil)
			e := newThreadOpenCaptureExecutor(t)
			request := threadOpenCaptureRequest(tr.facts, establishedRoot(t, tr.facts))
			want := surface.Conversation{Channel: tr.facts.Channel, Thread: tr.wantRoot}
			for range 2 {
				got, err := openPacedThreadParent(t.Context(), e, request, f.parent)
				if err != nil || got != want {
					t.Fatalf("open = %+v, %v; want %+v", got, err, want)
				}
			}
			if len(f.log.events) != 0 {
				t.Fatalf("root reuse made requests: %q", f.log.events)
			}
		})
	}
	reply := triggers[1].facts
	// ADVERSARIAL mutations of the normalized request built from the recorded
	// reply, not service evidence.
	for _, c := range []struct {
		name   string
		change func(*threadOpenRequest)
	}{
		{"reply bound to itself", func(r *threadOpenRequest) { r.Binding.Root.Ref.ID = reply.ID }},
		{"root is a reply", func(r *threadOpenRequest) { r.Binding.Root.Ref.Conv.Thread = messageAddressRootTS }},
		{"missing binding", func(r *threadOpenRequest) { r.Binding = nil }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newPacedParentFixture(t, nil)
			request := threadOpenCaptureRequest(reply, messageAddressRootTS)
			c.change(&request)
			got, err := openPacedThreadParent(t.Context(), newThreadOpenCaptureExecutor(t), request, f.parent)
			requireThreadOpenFailure(t, got, err)
			if !errors.Is(err, errThreadOpenRefused) || len(f.log.events) != 0 {
				t.Fatalf("err = %v, events %q", err, f.log.events)
			}
		})
	}
	// Reuse does not depend on a pacer at all.
	t.Run("no admission", func(t *testing.T) {
		tr := triggers[0]
		got, err := openPacedThreadParent(t.Context(), newThreadOpenCaptureExecutor(t),
			threadOpenCaptureRequest(tr.facts, tr.wantRoot), pacedThreadParentExchange{})
		if err != nil || got != (surface.Conversation{Channel: tr.facts.Channel, Thread: tr.wantRoot}) {
			t.Fatalf("open = %+v, %v", got, err)
		}
	})
}

// TestPacedThreadParentAdmitsBeforeTheOneWrite: a control start reconciles,
// is admitted for its channel and chat.postMessage, and then makes its one
// exchange, whose captured channel-parent acknowledgement becomes the root.
// Repeats reuse the root with no further request.
func TestPacedThreadParentAdmitsBeforeTheOneWrite(t *testing.T) {
	capture := loadPostAckCapture(t, threadOpenCaptureParentAck)
	if capture.pending != pacedParentConv {
		t.Fatalf("captured parent target = %+v", capture.pending)
	}
	f := newPacedParentFixture(t, nil, capture.result)
	e := newThreadOpenCaptureExecutor(t)
	request := threadOpenCaptureControl(t, threadOpenCaptureBotChannel)
	for range 3 {
		got, err := openPacedThreadParent(t.Context(), e, request, f.parent)
		if err != nil || got != pacedParentThread {
			t.Fatalf("open = %+v, %v; want %+v", got, err, pacedParentThread)
		}
	}
	want := []string{"history " + threadOpenCaptureOperation, pacedParentAdmit, "exchange " + threadOpenCaptureOperation}
	if !reflect.DeepEqual(f.log.events, want) {
		t.Fatalf("events = %q; want %q", f.log.events, want)
	}
	requireWireBodies(t, pacedParentConv, threadParentText, []string{threadOpenCaptureOperation}, f.exchange.bodies)
	if _, threaded := postRequestObject(t, threadOpenCaptureParentAck, f.exchange.bodies[0])["thread_ts"]; threaded {
		t.Fatal("parent body names a thread")
	}
}

// TestPacedThreadParentSharesChannelPacing runs the shipped pacer on the
// virtual clock. A reply posted in the channel delays the parent by one
// interval, the parent delays the next reply the same way, and reuse of the
// established root during that cooldown returns at once.
func TestPacedThreadParentSharesChannelPacing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		parentAck := loadPostAckCapture(t, threadOpenCaptureParentAck)
		conv, replies := loadWireThread(t)
		if conv != pacedParentThread {
			t.Fatalf("captured replies target %+v, not the captured parent's thread", conv)
		}
		start := time.Now()
		since := func() time.Duration { return time.Since(start) }
		f := newPacedParentFixture(t, newPacer(time.Second), parentAck.result)
		f.exchange.since = since
		f.exchange.answers["key-a"] = []postHTTPResult{replies[0].result}
		f.exchange.answers["key-b"] = []postHTTPResult{replies[1].result}
		admission := f.parent.Admission
		parts := newPartsExecutor(t)
		reply := func(key string) {
			t.Helper()
			res, err := deliverPacedPostExchange(t.Context(), parts, admission, conv, "reply", []string{key}, 1,
				pacedPostExchangeCallbacks{history: f.history.read, exchange: f.exchange.exchange})
			if err != nil || !res.Complete {
				t.Fatalf("reply %s = %+v, %v", key, res, err)
			}
		}

		reply("key-a")
		e := newThreadOpenCaptureExecutor(t)
		got, err := openPacedThreadParent(t.Context(), e, threadOpenCaptureControl(t, threadOpenCaptureBotChannel), f.parent)
		if err != nil || got != pacedParentThread {
			t.Fatalf("open = %+v, %v", got, err)
		}
		// The channel's next post slot is a full interval away; root reuse
		// for a trigger in that thread does not wait for it.
		before, events := since(), len(f.log.events)
		reuse := threadOpenCaptureTriggers(t)[4] // the bot run's recorded reply
		if reuse.wantRoot != threadOpenCaptureParentTS {
			t.Fatalf("recorded reply root = %q", reuse.wantRoot)
		}
		got, err = openPacedThreadParent(t.Context(), newThreadOpenCaptureExecutor(t),
			threadOpenCaptureRequest(reuse.facts, reuse.wantRoot), f.parent)
		if err != nil || got != pacedParentThread || since() != before || len(f.log.events) != events {
			t.Fatalf("reuse = %+v, %v after %v and events %q", got, err, since()-before, f.log.events[events:])
		}
		reply("key-b")

		wantAt := []time.Duration{0, time.Second, 2 * time.Second}
		wantLog := []string{
			"history key-a", pacedParentAdmit, "exchange key-a",
			"history " + threadOpenCaptureOperation, pacedParentAdmit, "exchange " + threadOpenCaptureOperation,
			"history key-b", pacedParentAdmit, "exchange key-b",
		}
		if !reflect.DeepEqual(f.exchange.at, wantAt) || !reflect.DeepEqual(f.log.events, wantLog) {
			t.Fatalf("exchanges at %v, events %q; want %v, %q", f.exchange.at, f.log.events, wantAt, wantLog)
		}
	})
}

// refusingAdmission is SYNTHETIC: a pacer that refuses every admission.
type refusingAdmission struct{ log *wireLog }

func (a refusingAdmission) wait(context.Context, string, string) error {
	a.log.add("refused")
	return errPacedInvalid
}

func (refusingAdmission) retryAfter(string, time.Duration) {}

// TestPacedThreadParentAdmissionFailureWritesNothing: a refused admission, or
// a caller cancelled while waiting for one, makes no exchange and returns no
// thread. The next explicit call reconciles again before it is admitted and
// posts its one parent.
func TestPacedThreadParentAdmissionFailureWritesNothing(t *testing.T) {
	capture := loadPostAckCapture(t, threadOpenCaptureParentAck)
	history := "history " + threadOpenCaptureOperation
	exchange := "exchange " + threadOpenCaptureOperation
	t.Run("refused", func(t *testing.T) {
		f := newPacedParentFixture(t, nil, capture.result)
		e := newThreadOpenCaptureExecutor(t)
		request := threadOpenCaptureControl(t, threadOpenCaptureBotChannel)
		admitted := f.parent.Admission
		f.parent.Admission = wireAdmission{log: f.log, next: refusingAdmission{log: f.log}}
		got, err := openPacedThreadParent(t.Context(), e, request, f.parent)
		requireThreadOpenFailure(t, got, err)
		want := []string{history, pacedParentAdmit, "refused"}
		if !errors.Is(err, errPacedInvalid) || !reflect.DeepEqual(f.log.events, want) || len(f.exchange.bodies) != 0 {
			t.Fatalf("err = %v, events %q, exchanges %d", err, f.log.events, len(f.exchange.bodies))
		}
		f.log.events, f.parent.Admission = nil, admitted
		got, err = openPacedThreadParent(t.Context(), e, request, f.parent)
		if err != nil || got != pacedParentThread || !reflect.DeepEqual(f.log.events, []string{history, pacedParentAdmit, exchange}) {
			t.Fatalf("explicit retry = %+v, %v; events %q", got, err, f.log.events)
		}
	})
	t.Run("cancelled while waiting", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			pacer := newPacer(time.Second)
			// Another post in the channel has just taken its slot.
			if err := pacer.wait(t.Context(), threadOpenCaptureBotChannel, "chat.postMessage"); err != nil {
				t.Fatal(err)
			}
			f := newPacedParentFixture(t, pacer, capture.result)
			e := newThreadOpenCaptureExecutor(t)
			request := threadOpenCaptureControl(t, threadOpenCaptureBotChannel)
			ctx, cancel := context.WithCancel(t.Context())
			var got surface.Conversation
			var err error
			done := make(chan struct{})
			go func() {
				defer close(done)
				got, err = openPacedThreadParent(ctx, e, request, f.parent)
			}()
			synctest.Wait()
			if !reflect.DeepEqual(f.log.events, []string{history, pacedParentAdmit}) {
				t.Fatalf("events while waiting = %q", f.log.events)
			}
			cancel()
			<-done
			synctest.Wait()
			requireThreadOpenFailure(t, got, err)
			if !errors.Is(err, context.Canceled) || len(f.exchange.bodies) != 0 || len(f.log.events) != 2 {
				t.Fatalf("err = %v, events %q, exchanges %d", err, f.log.events, len(f.exchange.bodies))
			}
			f.log.events = nil
			got, err = openPacedThreadParent(t.Context(), e, request, f.parent)
			if err != nil || got != pacedParentThread || !reflect.DeepEqual(f.log.events, []string{history, pacedParentAdmit, exchange}) {
				t.Fatalf("explicit retry = %+v, %v; events %q", got, err, f.log.events)
			}
		})
	})
}

// TestPacedThreadParentAmbiguousResponsesNeverRepost: a reply or foreign
// acknowledgement, a malformed or lost response, and a caller that stopped
// waiting after the exchange return no thread after exactly one admitted
// exchange. A later explicit call only reconciles: unresolved evidence
// refuses, and evidence of the landed parent reuses it, without another
// admission or exchange.
func TestPacedThreadParentAmbiguousResponsesNeverRepost(t *testing.T) {
	parentAck := loadPostAckCapture(t, threadOpenCaptureParentAck)
	replyAck := loadPostAckCapture(t, threadOpenCaptureReplyAck)
	body := string(parentAck.result.Body)
	for _, c := range []struct {
		name    string
		channel string
		result  postHTTPResult
		cancel  bool
		want    error
	}{
		{"reply acknowledgement", threadOpenCaptureBotChannel, replyAck.result, false, errPostAckMismatch},
		// The request names a channel the captured parent was not posted to.
		{"foreign channel", wireOtherChannel, parentAck.result, false, errPostAckMismatch},
		// SYNTHETIC: the captured parent acknowledgement cut short.
		{"malformed response", threadOpenCaptureBotChannel,
			postHTTPResult{Status: http.StatusOK, Body: []byte(body[:len(body)/2])}, false, errPostAckMalformed},
		// SYNTHETIC: the transport lost the answer.
		{"lost response", threadOpenCaptureBotChannel, postHTTPResult{Err: errors.New(exchangeSecret)}, false, errPostAckTransport},
		// The service answered with the captured parent, but the caller
		// stopped waiting first.
		{"caller stopped waiting", threadOpenCaptureBotChannel, parentAck.result, true, errPostExchangeCanceled},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			f := newPacedParentFixture(t, nil, c.result, parentAck.result)
			exchange := f.parent.Parent.Exchange
			f.parent.Parent.Exchange = func(ctx context.Context, body []byte) postHTTPResult {
				result := exchange(ctx, body)
				if c.cancel {
					cancel()
				}
				return result
			}
			e := newThreadOpenCaptureExecutor(t)
			request := threadOpenCaptureControl(t, c.channel)
			got, err := openPacedThreadParent(ctx, e, request, f.parent)
			requireThreadOpenFailure(t, got, err)
			if !errors.Is(err, c.want) && !(c.cancel && errors.Is(err, context.Canceled)) {
				t.Fatalf("err = %v; want %v", err, c.want)
			}
			requireNoLeak(t, c.name, err, c.channel, threadOpenCaptureOperation)
			admit := "admit " + c.channel + " chat.postMessage"
			history := "history " + threadOpenCaptureOperation
			want := []string{history, admit, "exchange " + threadOpenCaptureOperation}
			if !reflect.DeepEqual(f.log.events, want) {
				t.Fatalf("events = %q; want %q", f.log.events, want)
			}

			f.log.events = nil
			f.history.unknown = map[string]bool{threadOpenCaptureOperation: true}
			got, err = openPacedThreadParent(t.Context(), e, request, f.parent)
			requireThreadOpenFailure(t, got, err)
			if !errors.Is(err, errDeliveryHistory) || !reflect.DeepEqual(f.log.events, []string{history}) {
				t.Fatalf("unresolved reconciliation: err = %v, events %q", err, f.log.events)
			}

			// SYNTHETIC: complete history finds the parent the ambiguous
			// exchange landed, at the captured parent's ts.
			f.log.events, f.history.unknown = nil, nil
			landed := surface.MessageRef{Conv: surface.Conversation{Channel: c.channel}, ID: threadOpenCaptureParentTS}
			f.history.found = map[string]surface.MessageRef{threadOpenCaptureOperation: landed}
			got, err = openPacedThreadParent(t.Context(), e, request, f.parent)
			if err != nil || got != (surface.Conversation{Channel: c.channel, Thread: threadOpenCaptureParentTS}) ||
				!reflect.DeepEqual(f.log.events, []string{history}) || len(f.exchange.bodies) != 1 {
				t.Fatalf("reconciled = %+v, %v; events %q, exchanges %d", got, err, f.log.events, len(f.exchange.bodies))
			}
		})
	}
}

// TestPacedThreadParentTicketCheckedBeforeAdmission: the paced post callback
// writes only the channel target and operation key it was built for. Any
// other ticket is refused before it takes the channel's post budget.
func TestPacedThreadParentTicketCheckedBeforeAdmission(t *testing.T) {
	capture := loadPostAckCapture(t, threadOpenCaptureParentAck)
	f := newPacedParentFixture(t, nil, capture.result)
	request := threadOpenCaptureControl(t, threadOpenCaptureBotChannel)
	inner, err := threadParentCallbacks(request, f.parent.Parent)
	if err != nil {
		t.Fatal(err)
	}
	callbacks := pacedThreadParentCallbacks(request, f.parent.Admission, inner)
	for _, c := range []struct {
		name string
		conv surface.Conversation
		key  string
	}{
		{"reply target", pacedParentThread, threadOpenCaptureOperation},
		{"foreign channel", surface.Conversation{Channel: wireOtherChannel}, threadOpenCaptureOperation},
		{"foreign key", pacedParentConv, "capture/other"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := callbacks.post(t.Context(), c.conv, c.key)
			if !errors.Is(err, errDeliveryTicket) || got != (deliveryResult{}) || len(f.log.events) != 0 {
				t.Fatalf("post = %+v, %v; events %q", got, err, f.log.events)
			}
		})
	}
	got, err := callbacks.post(t.Context(), pacedParentConv, threadOpenCaptureOperation)
	want := deliveryResult{Accepted: true, Key: threadOpenCaptureOperation, Ref: surface.MessageRef{Conv: pacedParentConv, ID: threadOpenCaptureParentTS}}
	if err != nil || got != want || !reflect.DeepEqual(f.log.events, []string{pacedParentAdmit, "exchange " + threadOpenCaptureOperation}) {
		t.Fatalf("post = %+v, %v; events %q", got, err, f.log.events)
	}
}

// A control start without admission, a parent that is not one bounded post,
// or a missing dependency is refused before any callback.
func TestPacedThreadParentRefusesInvalidInput(t *testing.T) {
	for _, c := range []struct {
		name   string
		nilE   bool
		change func(*pacedThreadParentExchange)
		want   error
	}{
		{"no admission", false, func(p *pacedThreadParentExchange) { p.Admission = nil }, errThreadParentInvalid},
		{"no executor", true, func(*pacedThreadParentExchange) {}, errThreadParentInvalid},
		{"no reconciliation", false, func(p *pacedThreadParentExchange) { p.Parent.Reconcile = nil }, errThreadParentInvalid},
		{"no exchange", false, func(p *pacedThreadParentExchange) { p.Parent.Exchange = nil }, errThreadParentInvalid},
		{"empty text", false, func(p *pacedThreadParentExchange) { p.Parent.Text = "" }, errThreadParentContent},
		{"two parts", false, func(p *pacedThreadParentExchange) {
			p.Parent.Text = strings.Repeat("a", markdownCharacterLimit+1)
		}, errThreadParentContent},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newPacedParentFixture(t, nil)
			c.change(&f.parent)
			e := newThreadOpenCaptureExecutor(t)
			if c.nilE {
				e = nil
			}
			got, err := openPacedThreadParent(t.Context(), e, threadOpenCaptureControl(t, threadOpenCaptureBotChannel), f.parent)
			requireThreadOpenFailure(t, got, err)
			if !errors.Is(err, c.want) || len(f.log.events) != 0 {
				t.Fatalf("err = %v; want %v; events %q", err, c.want, f.log.events)
			}
		})
	}
}
