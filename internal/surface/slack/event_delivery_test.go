package slack

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/yousan/hataori/internal/surface"
)

// The envelopes are recorded events_api frames. Workspace and conversation are
// the caller's verified inputs; here they are the values the recordings carry.
const (
	deliveryWorkspace = "T0000000008"
	deliverySecret    = "secret-callback-text"
)

var (
	deliveryConv  = surface.Conversation{Channel: "C0000000003"}
	deliveryOther = surface.Conversation{Channel: "C0000000005"}
	// Slack's retry chains from the late and never-ACKed runs.
	lateChain  = []string{"ack-2026-11-28/00007-envelope.json", "ack-2026-11-28/00008-envelope.json", "ack-2026-11-28/00011-envelope.json"}
	lateACKs   = []string{"ack-2026-11-28/00009-ack.json", "ack-2026-11-28/00010-ack.json", "ack-2026-11-28/00012-ack.json"}
	neverChain = []string{"ack-2026-11-28/00014-envelope.json", "ack-2026-11-28/00015-envelope.json", "ack-2026-11-28/00016-envelope.json"}
)

// deliveryTrace records ACKs and sink calls in the order they happen.
type deliveryTrace struct {
	mu      sync.Mutex
	entries []string
	items   []eventDeliveryItem
}

func (tr *deliveryTrace) add(entry string) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	tr.entries = append(tr.entries, entry)
}

func (tr *deliveryTrace) want(t *testing.T, want ...string) {
	t.Helper()
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if !reflect.DeepEqual(tr.entries, want) && (len(want) != 0 || len(tr.entries) != 0) {
		t.Fatalf("trace = %q\nwant    %q", tr.entries, want)
	}
}

// ack returns an ACK writer for one connection generation.
func (tr *deliveryTrace) ack(err error) func(context.Context, string) error {
	return func(_ context.Context, id string) error {
		tr.add("ack " + id)
		return err
	}
}

// sink records each call. A call for an event listed in block waits for one
// send on that channel; a call for an event listed in fail returns an error.
func (tr *deliveryTrace) sink(block map[string]chan struct{}, fail map[string]bool) func(eventDeliveryItem) error {
	return func(item eventDeliveryItem) error {
		tr.mu.Lock()
		tr.entries = append(tr.entries, "sink "+item.EventID)
		tr.items = append(tr.items, item)
		ch := block[item.EventID]
		tr.mu.Unlock()
		if ch != nil {
			<-ch
		}
		tr.add("done " + item.EventID)
		if fail[item.EventID] {
			return errors.New(deliverySecret)
		}
		return nil
	}
}

func deliveryReceive(t *testing.T, d *eventDelivery, ctx context.Context, name string, conv surface.Conversation, ack func(context.Context, string) error, want eventDeliveryStatus, wantErr error) eventDeliveryOutcome {
	t.Helper()
	out, err := d.receive(ctx, decodeSocketCapture(t, name), deliveryWorkspace, conv, ack)
	if out.Status != want || !errors.Is(err, wantErr) {
		t.Fatalf("%s: outcome %+v, %v; want status %d, %v", name, out, err, want, wantErr)
	}
	if (out.Result != nil) != (want == eventDeliveryDispatched) || (out.Obligation != nil) != (want == eventDeliveryRetained) {
		t.Fatalf("%s: outcome %+v carries the wrong handle", name, out)
	}
	if err != nil && (strings.Contains(err.Error(), deliverySecret) || strings.Contains(err.Error(), "hataori test")) {
		t.Fatalf("%s: diagnostic %q quotes callback text or payload", name, err)
	}
	return out
}

func deliveryEnded(t *testing.T, result <-chan eventDeliveryResult, want eventDeliveryStatus) eventDeliveryResult {
	t.Helper()
	select {
	case got, ok := <-result:
		if !ok || got.Status != want || (got.Obligation != nil) != (want == eventDeliveryRetained) {
			t.Fatalf("result = %+v, open = %v; want %d", got, ok, want)
		}
		if _, ok := <-result; ok {
			t.Fatal("more than one result")
		}
		return got
	default:
		t.Fatal("missing delivery result")
	}
	return eventDeliveryResult{}
}

func deliveryPending(t *testing.T, result <-chan eventDeliveryResult) {
	t.Helper()
	select {
	case got := <-result:
		t.Fatalf("result %+v before the sink returned", got)
	default:
	}
}

// One recorded retry chain, received over three connection generations of one
// coordinator, reaches the sink once. The retry that arrives while the sink
// runs and the one after it are acknowledged with their own envelope IDs and
// dropped. Fails if deduplication is removed.
func TestEventDeliveryRetryChainReachesSinkOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(4)
		defer q.close()
		var tr deliveryTrace
		release := make(chan struct{})
		d := newEventDelivery(q, tr.sink(map[string]chan struct{}{"Ev0000000006": release}, nil))
		ctx := context.Background()
		first := deliveryReceive(t, d, ctx, lateChain[0], deliveryConv, tr.ack(nil), eventDeliveryDispatched, nil)
		synctest.Wait()
		deliveryPending(t, first.Result)
		// A reconnect: a new ACK writer, the same coordinator.
		retry := deliveryReceive(t, d, ctx, lateChain[1], deliveryConv, tr.ack(nil), eventDeliveryDuplicate, nil)
		if retry.Receipt != eventReceiptInFlight {
			t.Fatalf("retry during the sink = %+v", retry)
		}
		release <- struct{}{}
		synctest.Wait()
		deliveryEnded(t, first.Result, eventDeliveryCompleted)
		last := deliveryReceive(t, d, ctx, lateChain[2], deliveryConv, tr.ack(nil), eventDeliveryDuplicate, nil)
		if last.Receipt != eventReceiptDelivered {
			t.Fatalf("retry after delivery = %+v", last)
		}
		synctest.Wait()
		ack := func(i int) string { return "ack " + socketAckSent(t, lateACKs[i]) }
		tr.want(t, ack(0), "sink Ev0000000006", ack(1), "done Ev0000000006", ack(2))
		item := tr.items[0]
		if item.Workspace != deliveryWorkspace || item.EventID != "Ev0000000006" || item.Conversation != deliveryConv ||
			!bytes.Equal(item.Payload, decodeSocketCapture(t, lateChain[0]).Payload) {
			t.Fatalf("sink item = %+v", item)
		}
	})
}

// The sink starts only after this envelope's ACK returned success, and a
// failed ACK leaves the event to Slack's resend. Fails if the ACK is moved
// behind the sink.
func TestEventDeliveryACKBeforeSink(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(4)
		defer q.close()
		var tr deliveryTrace
		d := newEventDelivery(q, tr.sink(nil, nil))
		ctx := context.Background()
		ackStarted, ackRelease := make(chan struct{}), make(chan error)
		blockedACK := func(_ context.Context, id string) error {
			tr.add("ack " + id)
			close(ackStarted)
			return <-ackRelease
		}
		done := make(chan eventDeliveryOutcome, 1)
		env := decodeSocketCapture(t, lateChain[0])
		go func() {
			out, _ := d.receive(ctx, env, deliveryWorkspace, deliveryConv, blockedACK)
			done <- out
		}()
		<-ackStarted
		synctest.Wait()
		tr.want(t, "ack "+socketAckSent(t, lateACKs[0]))
		ackRelease <- nil
		out := <-done
		synctest.Wait()
		deliveryEnded(t, out.Result, eventDeliveryCompleted)
		tr.want(t, "ack "+socketAckSent(t, lateACKs[0]), "sink Ev0000000006", "done Ev0000000006")

		// The never-ACKed run: the first copy's ACK fails, so the coordinator
		// keeps no reservation and the resend is the one delivered.
		var never deliveryTrace
		d = newEventDelivery(q, never.sink(nil, nil))
		deliveryReceive(t, d, ctx, neverChain[0], deliveryConv, never.ack(errors.New(deliverySecret)), eventDeliveryUnacknowledged, errEventDeliveryACK)
		synctest.Wait()
		resend := deliveryReceive(t, d, ctx, neverChain[1], deliveryConv, never.ack(nil), eventDeliveryDispatched, nil)
		synctest.Wait()
		deliveryEnded(t, resend.Result, eventDeliveryCompleted)
		deliveryReceive(t, d, ctx, neverChain[2], deliveryConv, never.ack(nil), eventDeliveryDuplicate, nil)
		ids := decodeSocketCapture(t, neverChain[0]).AckID
		never.want(t, "ack "+ids, "ack "+decodeSocketCapture(t, neverChain[1]).AckID,
			"sink Ev0000000007", "done Ev0000000007", "ack "+decodeSocketCapture(t, neverChain[2]).AckID)
	})
}

// A blocked sink holds up neither the receipt and ACK of another envelope nor
// another conversation; its own conversation keeps order behind it.
func TestEventDeliveryBlockedSinkKeepsOthersMoving(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(4)
		defer q.close()
		var tr deliveryTrace
		release := make(chan struct{})
		d := newEventDelivery(q, tr.sink(map[string]chan struct{}{"Ev0000000006": release}, nil))
		ctx := context.Background()
		blocked := deliveryReceive(t, d, ctx, lateChain[0], deliveryConv, tr.ack(nil), eventDeliveryDispatched, nil)
		synctest.Wait()
		behind := deliveryReceive(t, d, ctx, "person-2026-11-28/00054-envelope.json", deliveryConv, tr.ack(nil), eventDeliveryDispatched, nil)
		other := deliveryReceive(t, d, ctx, neverChain[0], deliveryOther, tr.ack(nil), eventDeliveryDispatched, nil)
		synctest.Wait()
		deliveryEnded(t, other.Result, eventDeliveryCompleted)
		deliveryPending(t, blocked.Result)
		deliveryPending(t, behind.Result)
		release <- struct{}{}
		synctest.Wait()
		deliveryEnded(t, blocked.Result, eventDeliveryCompleted)
		deliveryEnded(t, behind.Result, eventDeliveryCompleted)
		tr.mu.Lock()
		defer tr.mu.Unlock()
		var sinks []string
		for _, e := range tr.entries {
			if strings.HasPrefix(e, "sink ") {
				sinks = append(sinks, e)
			}
		}
		if !reflect.DeepEqual(sinks, []string{"sink Ev0000000006", "sink Ev0000000007", "sink Ev0000000019"}) {
			t.Fatalf("sink order = %q", sinks)
		}
	})
}

// A resend that is acknowledged and dropped while the first copy's ACK is
// failing leaves the first copy owning the event (eventReceiptAbandonKept): the
// event still reaches the sink exactly once. Fails if AbandonKept is ignored.
func TestEventDeliveryDuplicateRacingAbandonment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(4)
		defer q.close()
		var tr deliveryTrace
		d := newEventDelivery(q, tr.sink(nil, nil))
		ctx := context.Background()
		ackStarted, ackRelease := make(chan struct{}), make(chan error)
		failing := func(_ context.Context, id string) error {
			tr.add("ack " + id)
			close(ackStarted)
			return <-ackRelease
		}
		type received struct {
			out eventDeliveryOutcome
			err error
		}
		done := make(chan received, 1)
		env := decodeSocketCapture(t, neverChain[0])
		go func() {
			out, err := d.receive(ctx, env, deliveryWorkspace, deliveryConv, failing)
			done <- received{out, err}
		}()
		<-ackStarted
		dup := deliveryReceive(t, d, ctx, neverChain[1], deliveryConv, tr.ack(nil), eventDeliveryDuplicate, nil)
		if dup.Receipt != eventReceiptInFlight {
			t.Fatalf("racing duplicate = %+v", dup)
		}
		ackRelease <- errors.New(deliverySecret)
		got := <-done
		if got.out.Status != eventDeliveryDispatched || !errors.Is(got.err, errEventDeliveryACK) || strings.Contains(got.err.Error(), deliverySecret) {
			t.Fatalf("kept owner = %+v, %v", got.out, got.err)
		}
		synctest.Wait()
		deliveryEnded(t, got.out.Result, eventDeliveryCompleted)
		deliveryReceive(t, d, ctx, neverChain[2], deliveryConv, tr.ack(nil), eventDeliveryDuplicate, nil)
		tr.want(t, "ack "+decodeSocketCapture(t, neverChain[0]).AckID, "ack "+decodeSocketCapture(t, neverChain[1]).AckID,
			"sink Ev0000000007", "done Ev0000000007", "ack "+decodeSocketCapture(t, neverChain[2]).AckID)
	})
}

// An acknowledged event the queue cannot take now, because it is full, ctx was
// canceled at admission, or the queue canceled it before it began, comes back
// as a retained obligation that still turns duplicates away and delivers once.
func TestEventDeliveryRetainsObligationBeforeBegin(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(1)
		var tr deliveryTrace
		release := make(chan struct{})
		d := newEventDelivery(q, tr.sink(map[string]chan struct{}{"Ev0000000006": release}, nil))
		ctx := context.Background()
		blocked := deliveryReceive(t, d, ctx, lateChain[0], deliveryConv, tr.ack(nil), eventDeliveryDispatched, nil)
		synctest.Wait()

		// Queue full: acknowledged, so Slack will not resend.
		full := deliveryReceive(t, d, ctx, neverChain[0], deliveryOther, tr.ack(nil), eventDeliveryRetained, errEventDeliveryRetained)
		dup := deliveryReceive(t, d, ctx, neverChain[1], deliveryOther, tr.ack(nil), eventDeliveryDuplicate, nil)
		if dup.Receipt != eventReceiptInFlight {
			t.Fatalf("duplicate of a retained event = %+v", dup)
		}
		if again, err := full.Obligation.dispatch(ctx); again.Status != eventDeliveryRetained || !errors.Is(err, errEventDeliveryRetained) {
			t.Fatalf("redispatch while full = %+v, %v", again, err)
		} else {
			full = again
		}
		release <- struct{}{}
		synctest.Wait()
		deliveryEnded(t, blocked.Result, eventDeliveryCompleted)
		redone, err := full.Obligation.dispatch(ctx)
		if err != nil || redone.Status != eventDeliveryDispatched {
			t.Fatalf("redispatch = %+v, %v", redone, err)
		}
		synctest.Wait()
		deliveryEnded(t, redone.Result, eventDeliveryCompleted)
		if out, err := full.Obligation.dispatch(ctx); err != errEventDeliveryObligated || out.Status != 0 {
			t.Fatalf("used obligation = %+v, %v", out, err)
		}

		// Cancellation after a successful ACK, before queue admission.
		cctx, cancel := context.WithCancel(ctx)
		canceling := func(_ context.Context, id string) error { tr.add("ack " + id); cancel(); return nil }
		person := "person-2026-11-28/00054-envelope.json"
		canceled := deliveryReceive(t, d, cctx, person, deliveryConv, canceling, eventDeliveryRetained, errEventDeliveryRetained)

		// The queue cancels a queued call before it begins.
		q2 := newDispatchQueue(2)
		release2 := make(chan struct{})
		var tr2 deliveryTrace
		d2 := newEventDelivery(q2, tr2.sink(map[string]chan struct{}{"Ev0000000006": release2}, nil))
		running := deliveryReceive(t, d2, ctx, lateChain[0], deliveryConv, tr2.ack(nil), eventDeliveryDispatched, nil)
		synctest.Wait()
		queued := deliveryReceive(t, d2, ctx, neverChain[0], deliveryConv, tr2.ack(nil), eventDeliveryDispatched, nil)
		q2.cancel()
		synctest.Wait()
		dropped := deliveryEnded(t, queued.Result, eventDeliveryRetained)
		deliveryReceive(t, d2, ctx, neverChain[1], deliveryConv, tr2.ack(nil), eventDeliveryDuplicate, nil)
		if out, err := dropped.Obligation.dispatch(ctx); out.Status != eventDeliveryRetained || !errors.Is(err, errEventDeliveryRetained) {
			t.Fatalf("dispatch on a canceled queue = %+v, %v", out, err)
		}
		release2 <- struct{}{}
		synctest.Wait()
		deliveryEnded(t, running.Result, eventDeliveryCompleted)
		tr2.want(t, "ack "+decodeSocketCapture(t, lateChain[0]).AckID, "sink Ev0000000006",
			"ack "+decodeSocketCapture(t, neverChain[0]).AckID, "ack "+decodeSocketCapture(t, neverChain[1]).AckID, "done Ev0000000006")

		// The canceled-context obligation runs on a live queue of the same coordinator.
		late, err := canceled.Obligation.dispatch(ctx)
		if err != nil || late.Status != eventDeliveryDispatched {
			t.Fatalf("dispatch after cancellation = %+v, %v", late, err)
		}
		synctest.Wait()
		deliveryEnded(t, late.Result, eventDeliveryCompleted)
		q.close()
		q2.close()
	})
}

// A sink that fails stays unresolved: the receipt is neither delivered nor
// released, so a resend is turned away and the sink is not called again.
func TestEventDeliverySinkFailureStaysUnresolved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(2)
		defer q.close()
		var tr deliveryTrace
		d := newEventDelivery(q, tr.sink(nil, map[string]bool{"Ev0000000006": true}))
		ctx := context.Background()
		out := deliveryReceive(t, d, ctx, lateChain[0], deliveryConv, tr.ack(nil), eventDeliveryDispatched, nil)
		synctest.Wait()
		deliveryEnded(t, out.Result, eventDeliveryUnresolved)
		for _, name := range lateChain[1:] {
			dup := deliveryReceive(t, d, ctx, name, deliveryConv, tr.ack(nil), eventDeliveryDuplicate, nil)
			if dup.Receipt != eventReceiptInFlight {
				t.Fatalf("%s after a failed sink = %+v", name, dup)
			}
		}
		synctest.Wait()
		tr.want(t, "ack "+socketAckSent(t, lateACKs[0]), "sink Ev0000000006", "done Ev0000000006",
			"ack "+socketAckSent(t, lateACKs[1]), "ack "+socketAckSent(t, lateACKs[2]))
		// A duplicate whose own ACK fails is still dropped, and says so.
		deliveryReceive(t, d, ctx, lateChain[2], deliveryConv, tr.ack(errors.New(deliverySecret)), eventDeliveryDuplicate, errEventDeliveryACK)
	})
}

// The event's first conversation stays bound; a resend naming another one, and
// any input the coordinator cannot key, is refused before ACK.
func TestEventDeliveryBindingAndInvalidInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(4)
		defer q.close()
		var tr deliveryTrace
		d := newEventDelivery(q, tr.sink(nil, nil))
		ctx := context.Background()
		deliveryReceive(t, d, ctx, neverChain[0], deliveryConv, tr.ack(errors.New(deliverySecret)), eventDeliveryUnacknowledged, errEventDeliveryACK)
		// The abandoned reservation keeps its conversation.
		deliveryReceive(t, d, ctx, neverChain[1], deliveryOther, tr.ack(nil), eventDeliveryUnacknowledged, errEventDeliveryConflict)
		out := deliveryReceive(t, d, ctx, neverChain[1], deliveryConv, tr.ack(nil), eventDeliveryDispatched, nil)
		synctest.Wait()
		deliveryEnded(t, out.Result, eventDeliveryCompleted)
		deliveryReceive(t, d, ctx, neverChain[2], deliveryOther, tr.ack(nil), eventDeliveryUnacknowledged, errEventDeliveryConflict)
		tr.want(t, "ack "+decodeSocketCapture(t, neverChain[0]).AckID, "ack "+decodeSocketCapture(t, neverChain[1]).AckID,
			"sink Ev0000000007", "done Ev0000000007")
		if tr.items[0].Conversation != deliveryConv {
			t.Fatalf("sink conversation = %+v", tr.items[0].Conversation)
		}

		// The same event ID in another workspace is another event.
		env := decodeSocketCapture(t, neverChain[0])
		other, err := d.receive(ctx, env, "T0000000009", deliveryOther, tr.ack(nil))
		if err != nil || other.Status != eventDeliveryDispatched {
			t.Fatalf("other workspace = %+v, %v", other, err)
		}
		synctest.Wait()
		deliveryEnded(t, other.Result, eventDeliveryCompleted)

		var refused deliveryTrace
		noACK := refused.ack(nil)
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		for _, c := range []struct {
			ctx       context.Context
			env       socketEnvelope
			workspace string
			conv      surface.Conversation
			ack       func(context.Context, string) error
			want      error
		}{
			{ctx, decodeSocketCapture(t, "ack-2026-11-28/00005-envelope.json"), deliveryWorkspace, deliveryConv, noACK, errEventDeliveryInvalid},
			{ctx, decodeSocketCapture(t, "person-2026-11-28/00031-envelope.json"), deliveryWorkspace, deliveryConv, noACK, errEventDeliveryInvalid},
			{ctx, env, "", deliveryConv, noACK, errEventDeliveryInvalid},
			{ctx, env, deliveryWorkspace, surface.Conversation{Thread: "t"}, noACK, errEventDeliveryInvalid},
			{ctx, env, deliveryWorkspace, deliveryConv, nil, errEventDeliveryInvalid},
			{canceled, decodeSocketCapture(t, lateChain[0]), deliveryWorkspace, deliveryConv, noACK, errEventDeliveryCanceled},
		} {
			got, err := d.receive(c.ctx, c.env, c.workspace, c.conv, c.ack)
			if got.Status != eventDeliveryUnacknowledged || err != c.want {
				t.Fatalf("refusal = %+v, %v; want %v", got, err, c.want)
			}
		}
		refused.want(t)
		synctest.Wait()
		tr.mu.Lock()
		calls := len(tr.items)
		tr.mu.Unlock()
		if calls != 2 {
			t.Fatalf("sink calls = %d", calls)
		}
		for _, bad := range []func(){
			func() { newEventDelivery(nil, tr.sink(nil, nil)) },
			func() { newEventDelivery(newDeliveryQueue(1), tr.sink(nil, nil)) },
			func() { newEventDelivery(q, nil) },
		} {
			func() {
				defer func() {
					if recover() == nil {
						t.Fatal("bad coordinator accepted")
					}
				}()
				bad()
			}()
		}
	})
}
