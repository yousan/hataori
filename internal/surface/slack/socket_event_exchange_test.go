package slack

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/yousan/hataori/internal/surface"
)

// Every exchange consumes recorded frame bytes, rather than predecoded facts.
func socketEventReceive(t *testing.T, d *eventDelivery, ctx context.Context, name string, write socketFrameWriter, want eventDeliveryStatus, wantErr error) eventDeliveryOutcome {
	t.Helper()
	out, err := exchangeSocketEvent(ctx, d, deliveryWorkspace, deliveryConv, socketBody(t, name), write)
	if out.Status != want || err != wantErr {
		t.Fatalf("%s: outcome %+v, %v; want %d, %v", name, out, err, want, wantErr)
	}
	if (out.Result != nil) != (want == eventDeliveryDispatched) || (out.Obligation != nil) != (want == eventDeliveryRetained) {
		t.Fatalf("%s: wrong ownership handles: %+v", name, out)
	}
	if err != nil && strings.Contains(err.Error(), deliverySecret) {
		t.Fatalf("writer text escaped: %v", err)
	}
	return out
}

// Check actual outgoing bytes, including their complete set of JSON fields.
func socketEventWriter(t *testing.T, tr *deliveryTrace, name, recordedACK string, fail error) socketFrameWriter {
	t.Helper()
	id := decodeSocketCapture(t, name).AckID
	recorded := id
	if recordedACK != "" {
		recorded = readSocketAckRecord(t, recordedACK)
	}
	return func(_ context.Context, frame []byte) error {
		if err := checkSocketAckFrame(frame, id, recorded); err != nil {
			t.Error(err)
		}
		tr.add("ack " + id)
		return fail
	}
}

func TestSocketEventExchangeRetryChainAcrossWriters(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(2)
		defer q.close()
		var tr deliveryTrace
		release := make(chan struct{})
		d := newEventDelivery(q, tr.sink(map[string]chan struct{}{"Ev0000000006": release}, nil))
		ctx := context.Background()
		writer := func(i int) socketFrameWriter { return socketEventWriter(t, &tr, lateChain[i], lateACKs[i], nil) }
		first := socketEventReceive(t, d, ctx, lateChain[0], writer(0), eventDeliveryDispatched, nil)
		synctest.Wait()
		deliveryPending(t, first.Result)
		// Reconnect changes the writer, while the blocked sink keeps its receipt.
		dup := socketEventReceive(t, d, ctx, lateChain[1], writer(1), eventDeliveryDuplicate, nil)
		if dup.Receipt != eventReceiptInFlight {
			t.Fatalf("blocked event receipt = %v", dup.Receipt)
		}
		close(release)
		synctest.Wait()
		deliveryEnded(t, first.Result, eventDeliveryCompleted)
		dup = socketEventReceive(t, d, ctx, lateChain[2], writer(2), eventDeliveryDuplicate, nil)
		if dup.Receipt != eventReceiptDelivered {
			t.Fatalf("completed event receipt = %v", dup.Receipt)
		}
		synctest.Wait()
		tr.want(t, "ack "+readSocketAckRecord(t, lateACKs[0]), "sink Ev0000000006",
			"ack "+readSocketAckRecord(t, lateACKs[1]), "done Ev0000000006", "ack "+readSocketAckRecord(t, lateACKs[2]))
		if len(tr.items) != 1 {
			t.Fatalf("sink calls = %d", len(tr.items))
		}
		item := tr.items[0]
		if item.Workspace != deliveryWorkspace || item.Conversation != deliveryConv || item.EventID != "Ev0000000006" ||
			!bytes.Equal(item.Payload, decodeSocketCapture(t, lateChain[0]).Payload) {
			t.Fatalf("sink item = %+v", item)
		}
	})
}

// Scheduling the write is insufficient: nothing can enter the queue until it
// finishes. A second delivery can still write its ACK while the first waits.
func TestSocketEventExchangeWriteCompletesBeforeAdmission(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(2)
		defer q.close()
		var tr deliveryTrace
		d := newEventDelivery(q, tr.sink(nil, nil))
		started, release := make(chan struct{}), make(chan struct{})
		write := socketEventWriter(t, &tr, lateChain[0], lateACKs[0], nil)
		body := socketBody(t, lateChain[0])
		done := make(chan eventDeliveryOutcome, 1)
		go func() {
			out, err := exchangeSocketEvent(context.Background(), d, deliveryWorkspace, deliveryConv, body, func(ctx context.Context, frame []byte) error {
				close(started)
				<-release
				return write(ctx, frame)
			})
			if err != nil {
				t.Error(err)
			}
			done <- out
		}()
		<-started
		synctest.Wait()
		q.mu.Lock()
		pending := q.pending
		q.mu.Unlock()
		if pending != 0 {
			t.Errorf("%d callbacks admitted before write completion", pending)
		}
		tr.want(t)
		socketEventReceive(t, d, context.Background(), lateChain[1], socketEventWriter(t, &tr, lateChain[1], lateACKs[1], nil), eventDeliveryDuplicate, nil)
		close(release)
		out := <-done
		synctest.Wait()
		deliveryEnded(t, out.Result, eventDeliveryCompleted)
		tr.want(t, "ack "+readSocketAckRecord(t, lateACKs[1]), "ack "+readSocketAckRecord(t, lateACKs[0]),
			"sink Ev0000000006", "done Ev0000000006")
	})
}

func TestSocketEventExchangeFailureAndCancellationOwnership(t *testing.T) {
	for _, mode := range []string{"writer failure", "canceled before write", "canceled failed write", "canceled successful write"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				q := newDispatchQueue(2)
				defer q.close()
				var tr deliveryTrace
				d := newEventDelivery(q, tr.sink(nil, nil))
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				writeErr := errors.New(deliverySecret)
				want, wantErr := eventDeliveryUnacknowledged, errEventDeliveryACK
				if mode == "canceled before write" {
					cancel()
					wantErr = errEventDeliveryCanceled
				}
				if mode == "canceled successful write" {
					writeErr = nil
					want, wantErr = eventDeliveryRetained, errEventDeliveryRetained
				}
				writer := socketEventWriter(t, &tr, lateChain[0], lateACKs[0], writeErr)
				out := socketEventReceive(t, d, ctx, lateChain[0], func(ctx context.Context, frame []byte) error {
					if mode != "writer failure" {
						cancel()
					}
					return writer(ctx, frame)
				}, want, wantErr)
				synctest.Wait()
				if mode == "canceled before write" {
					tr.want(t)
				} else {
					tr.want(t, "ack "+readSocketAckRecord(t, lateACKs[0]))
				}
				ctx = context.Background()
				if out.Status == eventDeliveryRetained {
					dup := socketEventReceive(t, d, ctx, lateChain[1], socketEventWriter(t, &tr, lateChain[1], lateACKs[1], nil), eventDeliveryDuplicate, nil)
					if dup.Receipt != eventReceiptInFlight {
						t.Fatalf("retained receipt = %v", dup.Receipt)
					}
					out, wantErr = out.Obligation.dispatch(ctx)
					if wantErr != nil || out.Status != eventDeliveryDispatched {
						t.Fatalf("retained dispatch = %+v, %v", out, wantErr)
					}
				} else {
					out = socketEventReceive(t, d, ctx, lateChain[1], socketEventWriter(t, &tr, lateChain[1], lateACKs[1], nil), eventDeliveryDispatched, nil)
				}
				synctest.Wait()
				deliveryEnded(t, out.Result, eventDeliveryCompleted)
				if len(tr.items) != 1 {
					t.Fatalf("sink calls = %d", len(tr.items))
				}
			})
		})
	}
}

func TestSocketEventExchangeFullQueueRetainsEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(1)
		defer q.close()
		var tr deliveryTrace
		release := make(chan struct{})
		d := newEventDelivery(q, tr.sink(map[string]chan struct{}{"Ev0000000006": release}, nil))
		ctx := context.Background()
		first := socketEventReceive(t, d, ctx, lateChain[0], socketEventWriter(t, &tr, lateChain[0], lateACKs[0], nil), eventDeliveryDispatched, nil)
		synctest.Wait()
		full := socketEventReceive(t, d, ctx, neverChain[0], socketEventWriter(t, &tr, neverChain[0], "", nil), eventDeliveryRetained, errEventDeliveryRetained)
		socketEventReceive(t, d, ctx, neverChain[1], socketEventWriter(t, &tr, neverChain[1], "", nil), eventDeliveryDuplicate, nil)
		close(release)
		synctest.Wait()
		deliveryEnded(t, first.Result, eventDeliveryCompleted)
		out, err := full.Obligation.dispatch(ctx)
		if err != nil || out.Status != eventDeliveryDispatched {
			t.Fatalf("dispatch retained = %+v, %v", out, err)
		}
		synctest.Wait()
		deliveryEnded(t, out.Result, eventDeliveryCompleted)
		if _, err := full.Obligation.dispatch(ctx); err != errEventDeliveryObligated {
			t.Fatalf("reused obligation = %v", err)
		}
		tr.want(t, "ack "+readSocketAckRecord(t, lateACKs[0]), "sink Ev0000000006",
			"ack "+decodeSocketCapture(t, neverChain[0]).AckID, "ack "+decodeSocketCapture(t, neverChain[1]).AckID,
			"done Ev0000000006", "sink Ev0000000007", "done Ev0000000007")
	})
}

func TestSocketEventExchangeQueueCancellationDoesNotRetryBegunSink(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(2)
		defer q.close()
		var tr deliveryTrace
		release := make(chan struct{})
		d := newEventDelivery(q, tr.sink(map[string]chan struct{}{"Ev0000000006": release}, map[string]bool{"Ev0000000006": true}))
		ctx := context.Background()
		first := socketEventReceive(t, d, ctx, lateChain[0], socketEventWriter(t, &tr, lateChain[0], lateACKs[0], nil), eventDeliveryDispatched, nil)
		synctest.Wait()
		queued := socketEventReceive(t, d, ctx, neverChain[0], socketEventWriter(t, &tr, neverChain[0], "", nil), eventDeliveryDispatched, nil)
		q.cancel()
		synctest.Wait()
		deliveryPending(t, first.Result)
		dropped := deliveryEnded(t, queued.Result, eventDeliveryRetained)
		out, err := dropped.Obligation.dispatch(ctx)
		if err != errEventDeliveryRetained || out.Obligation == nil {
			t.Fatalf("closed queue lost obligation: %+v, %v", out, err)
		}
		close(release)
		synctest.Wait()
		deliveryEnded(t, first.Result, eventDeliveryUnresolved)
		for _, name := range []string{lateChain[1], neverChain[1]} {
			dup := socketEventReceive(t, d, ctx, name, socketEventWriter(t, &tr, name, "", nil), eventDeliveryDuplicate, nil)
			if dup.Receipt != eventReceiptInFlight {
				t.Fatalf("unresolved/retained receipt = %v", dup.Receipt)
			}
		}
		synctest.Wait()
		if len(tr.items) != 1 {
			t.Fatalf("begun sink retried or canceled sink ran: %d calls", len(tr.items))
		}
	})
}

// A duplicate's successful wire ACK preserves the first owner's obligation
// even when that owner's writer fails after cancellation.
func TestSocketEventExchangeDuplicateACKRacesFailedWriter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(2)
		defer q.close()
		var tr deliveryTrace
		d := newEventDelivery(q, tr.sink(nil, nil))
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		started, release := make(chan struct{}), make(chan struct{})
		body := socketBody(t, lateChain[0])
		writer := socketEventWriter(t, &tr, lateChain[0], lateACKs[0], errors.New(deliverySecret))
		type received struct {
			out eventDeliveryOutcome
			err error
		}
		done := make(chan received, 1)
		go func() {
			out, err := exchangeSocketEvent(ctx, d, deliveryWorkspace, deliveryConv, body, func(ctx context.Context, frame []byte) error {
				close(started)
				<-release
				return writer(ctx, frame)
			})
			done <- received{out, err}
		}()
		<-started
		socketEventReceive(t, d, context.Background(), lateChain[1], socketEventWriter(t, &tr, lateChain[1], lateACKs[1], nil), eventDeliveryDuplicate, nil)
		cancel()
		close(release)
		got := <-done
		if got.err != errEventDeliveryRetained || got.out.Status != eventDeliveryRetained || got.out.Obligation == nil {
			t.Fatalf("ACKed duplicate lost first owner's obligation: %+v, %v", got.out, got.err)
		}
		out, err := got.out.Obligation.dispatch(context.Background())
		if err != nil || out.Status != eventDeliveryDispatched {
			t.Fatalf("dispatch retained = %+v, %v", out, err)
		}
		synctest.Wait()
		deliveryEnded(t, out.Result, eventDeliveryCompleted)
		if len(tr.items) != 1 {
			t.Fatalf("sink calls = %d", len(tr.items))
		}
	})
}

func TestSocketEventExchangeRefusesOtherShapesAndInvalidInputs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(2)
		defer q.close()
		d := newEventDelivery(q, func(eventDeliveryItem) error { t.Error("refused input reached sink"); return nil })
		write := socketFrameWriter(func(context.Context, []byte) error { t.Error("refused input wrote ACK"); return nil })
		body := socketBody(t, lateChain[0])
		for _, c := range []struct {
			name      string
			body      []byte
			d         *eventDelivery
			workspace string
			conv      surface.Conversation
			write     socketFrameWriter
			want      error
		}{
			{"hello", socketBody(t, "ack-2026-11-28/00005-envelope.json"), d, deliveryWorkspace, deliveryConv, write, errSocketEnvelopeUnsupported},
			{"interaction", socketBody(t, "person-2026-11-28/00031-envelope.json"), d, deliveryWorkspace, deliveryConv, write, errSocketEnvelopeUnsupported},
			{"unknown", mutateSocketBody(t, lateChain[0], func(b map[string]any) { b["type"] = deliverySecret }), d, deliveryWorkspace, deliveryConv, write, errSocketEnvelopeUnsupported},
			{"malformed", body[:len(body)-1], d, deliveryWorkspace, deliveryConv, write, errSocketEnvelopeMalformed},
			{"missing identity", mutateSocketBody(t, lateChain[0], func(b map[string]any) { delete(b, "envelope_id") }), d, deliveryWorkspace, deliveryConv, write, errSocketEnvelopeIdentity},
			{"no coordinator", body, nil, deliveryWorkspace, deliveryConv, write, errSocketEventExchangeInvalid},
			{"no writer", body, d, deliveryWorkspace, deliveryConv, nil, errSocketEventExchangeInvalid},
			{"no workspace", body, d, "", deliveryConv, write, errEventDeliveryInvalid},
			{"no conversation", body, d, deliveryWorkspace, surface.Conversation{}, write, errEventDeliveryInvalid},
		} {
			out, err := exchangeSocketEvent(context.Background(), c.d, c.workspace, c.conv, c.body, c.write)
			if err != c.want || out.Status != eventDeliveryUnacknowledged || out.Result != nil || out.Obligation != nil {
				t.Fatalf("%s: %+v, %v; want unacknowledged, %v", c.name, out, err, c.want)
			}
		}
		synctest.Wait()
	})
}
