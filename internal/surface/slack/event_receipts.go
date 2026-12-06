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

// abandon releases only a reservation whose invocation has not been committed.
// Keep the identity's conversation binding; a later retry gets a fresh ticket
// for that same conversation, never a silent identity rebind.
func (l *eventReceiptLedger) abandon(ticket *eventReceiptTicket) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.current(ticket)
	if s == nil || s.started || s.delivered {
		return false
	}
	s.ticket = nil
	return true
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
