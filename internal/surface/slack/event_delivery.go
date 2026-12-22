package slack

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"

	"github.com/yousan/hataori/internal/surface"
)

// Event delivery failures form a closed set. None wraps an ACK, sink, ledger or
// queue error, so no callback error text or payload can reach a log.
var (
	errEventDeliveryInvalid   = errors.New("slack: event delivery requires an events_api envelope, workspace, conversation and ACK")
	errEventDeliveryCanceled  = errors.New("slack: event delivery canceled before admission")
	errEventDeliveryConflict  = errors.New("slack: event identity has a conflicting conversation")
	errEventDeliveryACK       = errors.New("slack: event envelope ACK failed")
	errEventDeliveryRetained  = errors.New("slack: acknowledged event was not queued; its obligation is retained")
	errEventDeliveryObligated = errors.New("slack: event obligation is already used")
)

type eventDeliveryStatus uint8

const (
	// eventDeliveryUnacknowledged: this envelope was not acknowledged (or its
	// ACK failed) and the coordinator holds no reservation for it, so Slack
	// still owns redelivery. Nothing was queued.
	eventDeliveryUnacknowledged eventDeliveryStatus = iota + 1
	// eventDeliveryDuplicate: the event is in flight or delivered under another
	// envelope. This copy was acknowledged when err is nil, and never reaches
	// the sink.
	eventDeliveryDuplicate
	// eventDeliveryDispatched: the event is queued for its conversation; the
	// outcome's Result reports how it ended.
	eventDeliveryDispatched
	// eventDeliveryRetained: the event was acknowledged, or a duplicate of it
	// was, so no resend will come, but it could not run now. Obligation must be
	// dispatched later; dropping it loses the event.
	eventDeliveryRetained
	// eventDeliveryCompleted: the sink returned nil and the receipt says
	// delivered.
	eventDeliveryCompleted
	// eventDeliveryUnresolved: the sink began but returned an error, or its
	// completion was refused. The receipt stays in flight; it is never retried
	// and never marked delivered.
	eventDeliveryUnresolved
	// eventDeliveryNotBegun: the ledger refused to begin the reservation, so
	// the sink was not invoked. It means a ticket was used out of contract.
	eventDeliveryNotBegun
)

// eventDeliveryItem is what the sink receives for one event. Payload is the
// envelope's opaque payload copy; the conversation is the one bound to the
// event's first admission.
type eventDeliveryItem struct {
	Workspace    string
	EventID      string
	Conversation surface.Conversation
	Payload      json.RawMessage
}

// eventDeliveryOutcome reports one received envelope. Status is always set and
// decides what the caller still owns; a non-nil error explains the first
// failure, and may accompany Duplicate, Dispatched or Retained when this
// copy's ACK failed while the event itself is still owned.
type eventDeliveryOutcome struct {
	Status     eventDeliveryStatus
	Receipt    eventReceiptStatus         // for Duplicate: in flight or delivered
	Result     <-chan eventDeliveryResult // for Dispatched: one result, then closed
	Obligation *eventDeliveryObligation   // for Retained
}

// eventDeliveryResult ends a dispatched event: Completed, Unresolved, NotBegun,
// or Retained with an Obligation when the queue canceled it before it began.
type eventDeliveryResult struct {
	Status     eventDeliveryStatus
	Obligation *eventDeliveryObligation
}

// eventDeliveryObligation is a reservation that was acknowledged but has not
// begun. It holds the ledger ticket, so every duplicate stays turned away until
// it runs. Each obligation dispatches at most once; a refusal returns a new one.
type eventDeliveryObligation struct {
	d      *eventDelivery
	ticket *eventReceiptTicket
	item   eventDeliveryItem
	used   atomic.Bool
}

// eventDelivery joins the receipt ledger and the inbound dispatch queue for
// events_api envelopes. Retain one coordinator, with its queue, across
// connection generations: its receipts and in-flight reservations survive a
// reconnect. Nothing survives a restart.
//
// It does not decode frames, verify the workspace or conversation, classify
// authors, deduplicate interactive actions, manage connections or encode ACKs:
// the caller supplies the decoded envelope, its verified workspace and
// conversation, and an ACK writer for that envelope's connection.
type eventDelivery struct {
	ledger eventReceiptLedger
	queue  *dispatchQueue
	sink   func(eventDeliveryItem) error
}

// newEventDelivery makes a coordinator around an inbound dispatch queue. The
// sink runs on the queue's worker for the event's conversation and must return
// normally (see dispatchQueue.admit).
func newEventDelivery(queue *dispatchQueue, sink func(eventDeliveryItem) error) *eventDelivery {
	if queue == nil || queue.deliveries || sink == nil {
		panic("slack: event delivery requires an inbound dispatch queue and a sink")
	}
	return &eventDelivery{queue: queue, sink: sink}
}

// receive handles one decoded events_api envelope. It keys the ledger by
// workspace and Event.ID, then calls ack with this envelope's AckID whatever the
// admission: a duplicate copy is acknowledged too, so Slack stops resending it.
// Only a new admission reaches the queue, and only after its ACK returned. The
// sink begins on the conversation's worker, never inline, so a blocked sink
// holds up neither this call nor another conversation.
//
// An ACK failure releases the reservation so the expected resend can take it,
// unless a duplicate was already acknowledged and dropped meanwhile
// (eventReceiptAbandonKept): then the event is dispatched anyway, or retained.
// ctx is checked before admission, passed to ack, and checked again at the
// queue's admission decision; after that it revokes nothing.
func (d *eventDelivery) receive(ctx context.Context, env socketEnvelope, workspace string, conv surface.Conversation, ack func(context.Context, string) error) (eventDeliveryOutcome, error) {
	unacknowledged := eventDeliveryOutcome{Status: eventDeliveryUnacknowledged}
	if env.Kind != socketEnvelopeEvent || env.AckID == "" || env.Event.ID == "" || workspace == "" || conv.Channel == "" || ack == nil {
		return unacknowledged, errEventDeliveryInvalid
	}
	if ctx.Err() != nil {
		return unacknowledged, errEventDeliveryCanceled
	}
	id := eventReceiptIdentity{Workspace: workspace, Event: env.Event.ID}
	admission, err := d.ledger.admit(id, conv)
	if err != nil {
		return unacknowledged, errEventDeliveryConflict
	}
	acked := ack(ctx, env.AckID) == nil
	if admission.Status != eventReceiptNew {
		out := eventDeliveryOutcome{Status: eventDeliveryDuplicate, Receipt: admission.Status}
		if !acked {
			return out, errEventDeliveryACK
		}
		return out, nil
	}
	if !acked {
		// Nothing has begun, so abandon never refuses this current ticket.
		if d.ledger.abandon(admission.Ticket) != eventReceiptAbandonKept {
			return unacknowledged, errEventDeliveryACK
		}
	}
	o := &eventDeliveryObligation{d: d, ticket: admission.Ticket, item: eventDeliveryItem{
		Workspace:    workspace,
		EventID:      env.Event.ID,
		Conversation: conv,
		Payload:      env.Payload,
	}}
	out, err := o.dispatch(ctx)
	if err == nil && !acked {
		err = errEventDeliveryACK
	}
	return out, err
}

// dispatch queues a retained obligation on its coordinator's queue. A refusal,
// including cancellation of ctx, returns Retained with a fresh obligation.
func (o *eventDeliveryObligation) dispatch(ctx context.Context) (eventDeliveryOutcome, error) {
	if o == nil || o.d == nil || !o.used.CompareAndSwap(false, true) {
		return eventDeliveryOutcome{}, errEventDeliveryObligated
	}
	d := o.d
	var ended eventDeliveryStatus // written by the callback before the queue reports
	queued, err := d.queue.admitAcknowledged(ctx, o.item.Conversation, func() {
		if !d.ledger.begin(o.ticket) {
			ended = eventDeliveryNotBegun
			return
		}
		ended = eventDeliveryUnresolved
		if d.sink(o.item) == nil && d.ledger.complete(o.ticket) {
			ended = eventDeliveryCompleted
		}
	})
	if err != nil {
		return eventDeliveryOutcome{Status: eventDeliveryRetained, Obligation: o.renew()}, errEventDeliveryRetained
	}
	result := make(chan eventDeliveryResult, 1)
	go func() {
		defer close(result)
		if <-queued.result != nil {
			// The queue canceled the call before invocation; begin never ran.
			result <- eventDeliveryResult{Status: eventDeliveryRetained, Obligation: o.renew()}
			return
		}
		result <- eventDeliveryResult{Status: ended}
	}()
	return eventDeliveryOutcome{Status: eventDeliveryDispatched, Result: result}, nil
}

func (o *eventDeliveryObligation) renew() *eventDeliveryObligation {
	return &eventDeliveryObligation{d: o.d, ticket: o.ticket, item: o.item}
}
