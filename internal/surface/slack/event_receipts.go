package slack

import (
	"errors"
	"sync"

	"github.com/yousan/hataori/internal/surface"
)

type eventReceiptIdentity struct {
	Workspace string
	Event     string
}

type eventReceiptStatus uint8

const (
	eventReceiptNew eventReceiptStatus = iota
	eventReceiptInFlight
	eventReceiptDelivered
)

// eventReceiptAbandonResult says what abandon did with a reservation.
type eventReceiptAbandonResult uint8

const (
	// eventReceiptAbandonRefused: the ticket is stale, copied, foreign, or its
	// delivery already began. Nothing changed.
	eventReceiptAbandonRefused eventReceiptAbandonResult = iota
	// eventReceiptAbandoned: the reservation was released. No copy was turned
	// away while it was held, so the event is still undelivered and unclaimed;
	// a later retry gets a fresh ticket.
	eventReceiptAbandoned
	// eventReceiptAbandonKept: a duplicate was turned away as in flight while
	// this reservation was held. Its caller acknowledged and dropped that copy,
	// so no resend will come. The reservation stays with this ticket, and the
	// caller must still begin and deliver the event.
	eventReceiptAbandonKept
)

type eventReceiptAdmission struct {
	Status eventReceiptStatus
	Ticket *eventReceiptTicket // only a new admission owns delivery
}

// Tickets are instance-local capabilities. Copying a ticket does not copy its
// authority to begin, complete or abandon that admission.
type eventReceiptTicket struct{ identity eventReceiptIdentity }

type eventReceipt struct {
	conv      surface.Conversation
	ticket    *eventReceiptTicket
	started   bool
	delivered bool
	// turnedAway records that a duplicate was refused while the current ticket
	// held the reservation; abandon then keeps the reservation.
	turnedAway bool
}

// eventReceiptLedger tracks normalized event delivery for one driver lifetime.
// The zero value is ready. Retain this same ledger across connection generations:
// reconnecting neither releases in-flight calls nor forgets completed receipts.
// Entries (including abandoned identity bindings) have no eviction policy here.
//
// All methods are concurrency-safe. The caller supplies authenticated workspace
// and event identity plus the normalized conversation; this helper does not
// authenticate, decode events, invoke a sink, emit ACKs or persist across restart.
// It is independent of callback ordering and dispatch_queue.go.
type eventReceiptLedger struct {
	mu       sync.Mutex
	receipts map[eventReceiptIdentity]*eventReceipt
}

// admit reserves delivery of one event. The first admission, or the first after
// a released reservation, gets eventReceiptNew and the only ticket. A duplicate
// gets eventReceiptDelivered once delivery completed, and otherwise
// eventReceiptInFlight with no ticket: its caller may acknowledge and drop that
// copy, whether or not the ticket holder has begun. The ledger records the
// refusal, so the ticket holder can no longer release the reservation without
// delivering (see abandon), and the event is delivered exactly once.
func (l *eventReceiptLedger) admit(id eventReceiptIdentity, conv surface.Conversation) (eventReceiptAdmission, error) {
	if id.Workspace == "" || id.Event == "" || conv.Channel == "" {
		return eventReceiptAdmission{}, errors.New("slack: event receipt requires workspace, event and conversation")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.receipts[id]
	if s != nil {
		if s.conv != conv {
			return eventReceiptAdmission{}, errors.New("slack: event identity has a conflicting conversation")
		}
		if s.delivered {
			return eventReceiptAdmission{Status: eventReceiptDelivered}, nil
		}
		if s.ticket != nil {
			s.turnedAway = true
			return eventReceiptAdmission{Status: eventReceiptInFlight}, nil
		}
	} else {
		s = &eventReceipt{conv: conv}
		if l.receipts == nil {
			l.receipts = make(map[eventReceiptIdentity]*eventReceipt)
		}
		l.receipts[id] = s
	}
	ticket := &eventReceiptTicket{identity: id}
	s.ticket = ticket
	s.turnedAway = false
	return eventReceiptAdmission{Status: eventReceiptNew, Ticket: ticket}, nil
}

// begin commits callback invocation immediately before the caller invokes the
// sink. After this succeeds, an uncertain/panicked/started delivery cannot be
// abandoned or retried as safely undelivered. The lock never spans a callback.
func (l *eventReceiptLedger) begin(ticket *eventReceiptTicket) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.current(ticket)
	if s == nil || s.started || s.delivered {
		return false
	}
	s.started = true
	return true
}

// complete is called only after the admitted sink callback returns. Admission
// or beginning alone never proves delivery. A missing completion keeps the event
// in-flight indefinitely; reconnect cannot manufacture completion evidence.
func (l *eventReceiptLedger) complete(ticket *eventReceiptTicket) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.current(ticket)
	if s == nil || !s.started || s.delivered {
		return false
	}
	s.delivered = true
	return true
}

// abandon gives up a reservation whose invocation has not been committed, for
// example because the ACK for this copy failed and Slack is expected to resend.
// It returns eventReceiptAbandonRefused if the ticket is not current or its
// delivery began. If a duplicate was turned away while this ticket held the
// reservation, that resend already came and was dropped, so abandon returns
// eventReceiptAbandonKept: the ticket stays valid and the caller keeps
// ownership and must begin and deliver. Otherwise it releases the reservation
// and returns eventReceiptAbandoned. Either way the identity's conversation
// binding is kept; a later retry gets a fresh ticket for that same
// conversation, never a silent identity rebind.
func (l *eventReceiptLedger) abandon(ticket *eventReceiptTicket) eventReceiptAbandonResult {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.current(ticket)
	if s == nil || s.started || s.delivered {
		return eventReceiptAbandonRefused
	}
	if s.turnedAway {
		return eventReceiptAbandonKept
	}
	s.ticket = nil
	return eventReceiptAbandoned
}

// current is used with mu held. Pointer identity rejects stale, copied and
// foreign-ledger tickets, including a ticket released before invocation.
func (l *eventReceiptLedger) current(ticket *eventReceiptTicket) *eventReceipt {
	if ticket == nil {
		return nil
	}
	s := l.receipts[ticket.identity]
	if s == nil || s.ticket != ticket {
		return nil
	}
	return s
}
