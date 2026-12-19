package slack

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/yousan/hataori/internal/surface"
)

// verifiedEventReceive runs one recorded frame through the verified entry point.
func verifiedEventReceive(t *testing.T, d *eventDelivery, ctx context.Context, team string, conv surface.Conversation, frame []byte, write socketFrameWriter, want eventDeliveryStatus) eventDeliveryOutcome {
	t.Helper()
	out, err := exchangeVerifiedSocketEvent(ctx, d, team, conv, frame, write)
	if out.Status != want || err != nil {
		t.Fatalf("outcome %+v, %v; want %d", out, err, want)
	}
	if (out.Result != nil) != (want == eventDeliveryDispatched) || out.Obligation != nil {
		t.Fatalf("wrong ownership handles: %+v", out)
	}
	return out
}

// verifiedEventRefuse checks that a refusal is unacknowledged, carries one of
// the reused stages' fixed diagnostics, and quotes nothing it received.
func verifiedEventRefuse(t *testing.T, name string, d *eventDelivery, ctx context.Context, team string, conv surface.Conversation, frame []byte, write socketFrameWriter, want error) {
	t.Helper()
	out, err := exchangeVerifiedSocketEvent(ctx, d, team, conv, frame, write)
	if err != want || out.Status != eventDeliveryUnacknowledged || out.Result != nil || out.Obligation != nil {
		t.Fatalf("%s: outcome %+v, %v; want unacknowledged, %v", name, out, err, want)
	}
	for _, leak := range []string{
		deliverySecret, deliveryWorkspace, "T0000000022", "Ev0000000006", "00000000-0000-0000-0000-000000000001",
		"hataori test", "redacted-credential", "synthetic",
	} {
		if strings.Contains(err.Error(), leak) {
			t.Fatalf("%s: diagnostic %q quotes %q", name, err, leak)
		}
	}
}

// Both recorded retry chains, received through replacement writers of one
// coordinator, ACK each envelope's own recorded ID and reach the sink once,
// with the verified workspace and the frame's own payload.
func TestVerifiedEventExchangeCapturedRetryChains(t *testing.T) {
	for _, run := range []struct {
		name, team, event string
		conv              surface.Conversation
		frames, acks      []string
	}{
		{"ack-2026-11-28", deliveryWorkspace, "Ev0000000006", deliveryConv, lateChain, lateACKs},
		{"person-2026-11-28", "T0000000022", "Ev0000000019", deliveryOther,
			[]string{"person-2026-11-28/00054-envelope.json", "person-2026-11-28/00056-envelope.json", "person-2026-11-28/00059-envelope.json"},
			[]string{"person-2026-11-28/00057-ack.json", "person-2026-11-28/00058-ack.json", "person-2026-11-28/00060-ack.json"}},
	} {
		t.Run(run.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				q := newDispatchQueue(2)
				defer q.close()
				var tr deliveryTrace
				release := make(chan struct{})
				d := newEventDelivery(q, tr.sink(map[string]chan struct{}{run.event: release}, nil))
				ctx := context.Background()
				writer := func(i int) socketFrameWriter { return socketEventWriter(t, &tr, run.frames[i], run.acks[i], nil) }
				first := verifiedEventReceive(t, d, ctx, run.team, run.conv, socketBody(t, run.frames[0]), writer(0), eventDeliveryDispatched)
				synctest.Wait()
				deliveryPending(t, first.Result)
				dup := verifiedEventReceive(t, d, ctx, run.team, run.conv, socketBody(t, run.frames[1]), writer(1), eventDeliveryDuplicate)
				if dup.Receipt != eventReceiptInFlight {
					t.Fatalf("blocked event receipt = %v", dup.Receipt)
				}
				close(release)
				synctest.Wait()
				deliveryEnded(t, first.Result, eventDeliveryCompleted)
				dup = verifiedEventReceive(t, d, ctx, run.team, run.conv, socketBody(t, run.frames[2]), writer(2), eventDeliveryDuplicate)
				if dup.Receipt != eventReceiptDelivered {
					t.Fatalf("completed event receipt = %v", dup.Receipt)
				}
				synctest.Wait()
				tr.want(t, "ack "+readSocketAckRecord(t, run.acks[0]), "sink "+run.event,
					"ack "+readSocketAckRecord(t, run.acks[1]), "done "+run.event, "ack "+readSocketAckRecord(t, run.acks[2]))
				if len(tr.items) != 1 {
					t.Fatalf("sink calls = %d", len(tr.items))
				}
				item := tr.items[0]
				if item.Workspace != run.team || item.Conversation != run.conv || item.EventID != run.event ||
					!bytes.Equal(item.Payload, decodeSocketCapture(t, run.frames[0]).Payload) {
					t.Fatalf("sink item = %+v", item)
				}
			})
		})
	}
}

// Every refusal leaves no ACK and no sink call, and leaves the event's receipt
// free: the recorded frame still dispatches once afterwards. Inputs marked
// synthetic are explicit in-memory mutations of a recorded frame.
func TestVerifiedEventExchangeRefusals(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(2)
		defer q.close()
		var tr deliveryTrace
		d := newEventDelivery(q, tr.sink(nil, nil))
		refusedWrite := socketFrameWriter(func(context.Context, []byte) error { t.Error("refused input wrote ACK"); return nil })
		canceled, cancel := context.WithCancel(context.Background())
		cancel()
		body := socketBody(t, lateChain[0])
		payload := func(change func(map[string]any)) []byte {
			return mutateSocketBody(t, lateChain[0], func(b map[string]any) { change(socketPayloadOf(b)) })
		}
		for _, c := range []struct {
			name  string
			ctx   context.Context
			team  string
			conv  surface.Conversation
			frame []byte
			d     *eventDelivery
			write socketFrameWriter
			want  error
		}{
			{"other expected workspace", context.Background(), "T0000000022", deliveryConv, body, d, refusedWrite, errEventCallbackWorkspace},
			{"no expected workspace", context.Background(), "", deliveryConv, body, d, refusedWrite, errEventCallbackWorkspace},
			{"synthetic other enclosing team", context.Background(), deliveryWorkspace, deliveryConv,
				payload(func(p map[string]any) { p["team_id"] = "synthetic-team" }), d, refusedWrite, errEventCallbackWorkspace},
			{"synthetic missing enclosing team", context.Background(), deliveryWorkspace, deliveryConv,
				payload(func(p map[string]any) { delete(p, "team_id") }), d, refusedWrite, errSocketEnvelopeIdentity},
			{"synthetic missing team with matching context team", context.Background(), deliveryWorkspace, deliveryConv,
				payload(func(p map[string]any) { delete(p, "team_id"); p["context_team_id"] = deliveryWorkspace }), d, refusedWrite, errSocketEnvelopeIdentity},
			{"synthetic conflicting context team", context.Background(), deliveryWorkspace, deliveryConv,
				payload(func(p map[string]any) { p["context_team_id"] = "synthetic-team" }), d, refusedWrite, errEventCallbackWorkspace},
			{"synthetic context team matches expectation, team does not", context.Background(), deliveryWorkspace, deliveryConv,
				payload(func(p map[string]any) { p["team_id"] = "synthetic-team"; p["context_team_id"] = deliveryWorkspace }), d, refusedWrite, errEventCallbackWorkspace},
			{"captured hello", context.Background(), deliveryWorkspace, deliveryConv, socketBody(t, "ack-2026-11-28/00005-envelope.json"), d, refusedWrite, errEventCallbackKind},
			{"captured interaction", context.Background(), deliveryWorkspace, deliveryConv, socketBody(t, "person-2026-11-28/00031-envelope.json"), d, refusedWrite, errEventCallbackKind},
			{"synthetic unknown kind", context.Background(), deliveryWorkspace, deliveryConv,
				mutateSocketBody(t, lateChain[0], func(b map[string]any) { b["type"] = "synthetic-kind" }), d, refusedWrite, errSocketEnvelopeUnsupported},
			{"truncated", context.Background(), deliveryWorkspace, deliveryConv, body[:len(body)-1], d, refusedWrite, errSocketEnvelopeMalformed},
			{"synthetic event not an object", context.Background(), deliveryWorkspace, deliveryConv,
				payload(func(p map[string]any) { p["event"] = "synthetic-event" }), d, refusedWrite, errEventCallbackMalformed},
			{"canceled before admission", canceled, deliveryWorkspace, deliveryConv, body, d, refusedWrite, errEventDeliveryCanceled},
			{"no conversation", context.Background(), deliveryWorkspace, surface.Conversation{}, body, d, refusedWrite, errEventDeliveryInvalid},
			{"no coordinator", context.Background(), deliveryWorkspace, deliveryConv, body, nil, refusedWrite, errSocketEventExchangeInvalid},
			{"no writer", context.Background(), deliveryWorkspace, deliveryConv, body, d, nil, errSocketEventExchangeInvalid},
		} {
			verifiedEventRefuse(t, c.name, c.d, c.ctx, c.team, c.conv, c.frame, c.write, c.want)
		}
		synctest.Wait()
		tr.want(t)
		out := verifiedEventReceive(t, d, context.Background(), deliveryWorkspace, deliveryConv, body,
			socketEventWriter(t, &tr, lateChain[0], lateACKs[0], nil), eventDeliveryDispatched)
		synctest.Wait()
		deliveryEnded(t, out.Result, eventDeliveryCompleted)
		tr.want(t, "ack "+readSocketAckRecord(t, lateACKs[0]), "sink Ev0000000006", "done Ev0000000006")
	})
}

// Regression: workspace validation is not bypassed. The unverified exchange
// on its own acknowledges and admits a frame from another workspace under the
// workspace argument it is given; the verified entry point must not.
func TestVerifiedEventExchangeRegressionWorkspaceNotBypassed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		other := socketBody(t, "person-2026-11-28/00054-envelope.json") // enclosing team T0000000022
		bare := func() (*dispatchQueue, *deliveryTrace, *eventDelivery) {
			q := newDispatchQueue(2)
			var tr deliveryTrace
			return q, &tr, newEventDelivery(q, tr.sink(nil, nil))
		}
		// Control: without verification the hazard is real.
		q, tr, d := bare()
		defer q.close()
		out, err := exchangeSocketEvent(context.Background(), d, deliveryWorkspace, deliveryConv, other,
			socketEventWriter(t, tr, "person-2026-11-28/00054-envelope.json", "", nil))
		if err != nil || out.Status != eventDeliveryDispatched {
			t.Fatalf("control: unverified exchange outcome %+v, %v", out, err)
		}
		synctest.Wait()
		deliveryEnded(t, out.Result, eventDeliveryCompleted)
		// The verified entry point refuses the same frame and argument.
		q2, tr2, d2 := bare()
		defer q2.close()
		verifiedEventRefuse(t, "other workspace", d2, context.Background(), deliveryWorkspace, deliveryConv, other,
			socketEventWriter(t, tr2, "person-2026-11-28/00054-envelope.json", "", nil), errEventCallbackWorkspace)
		synctest.Wait()
		tr2.want(t)
	})
}

// substituteCtx runs change on its first Err call. The verified exchange calls
// Err after verification and before the exchange stage, which is the window a
// caller-owned buffer could otherwise be rewritten in.
type substituteCtx struct {
	context.Context
	once   sync.Once
	change func()
}

func (c *substituteCtx) Err() error {
	c.once.Do(c.change)
	return c.Context.Err()
}

// Regression: the caller's buffer cannot substitute another frame between
// verification and exchange. The caller overwrites its buffer with a recorded
// frame from another workspace after verification; only the verified frame is
// acknowledged and reaches the sink.
func TestVerifiedEventExchangeRegressionFrameNotSubstituted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newDispatchQueue(2)
		defer q.close()
		var tr deliveryTrace
		d := newEventDelivery(q, tr.sink(nil, nil))
		verified, other := socketBody(t, lateChain[0]), socketBody(t, "person-2026-11-28/00054-envelope.json")
		// Pad both to one length with JSON whitespace, so the substitute fits
		// the caller's buffer exactly.
		size := max(len(verified), len(other))
		pad := func(b []byte) []byte { return append(bytes.Clone(b), bytes.Repeat([]byte(" "), size-len(b))...) }
		buf, substitute := pad(verified), pad(other)
		substituted := -1
		ctx := &substituteCtx{Context: context.Background(), change: func() {
			tr.mu.Lock()
			substituted = len(tr.entries)
			tr.mu.Unlock()
			copy(buf, substitute)
		}}
		out := verifiedEventReceive(t, d, ctx, deliveryWorkspace, deliveryConv, buf,
			socketEventWriter(t, &tr, lateChain[0], lateACKs[0], nil), eventDeliveryDispatched)
		synctest.Wait()
		deliveryEnded(t, out.Result, eventDeliveryCompleted)
		if substituted != 0 || !bytes.Equal(buf, substitute) {
			t.Fatalf("substitution did not happen before any ACK (trace length %d)", substituted)
		}
		tr.want(t, "ack "+readSocketAckRecord(t, lateACKs[0]), "sink Ev0000000006", "done Ev0000000006")
		if item := tr.items[0]; item.Workspace != deliveryWorkspace ||
			!bytes.Equal(item.Payload, decodeSocketCapture(t, lateChain[0]).Payload) {
			t.Fatalf("sink item = %+v", item)
		}
	})
}
