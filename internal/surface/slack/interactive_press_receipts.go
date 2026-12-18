package slack

import (
	"context"
	"errors"
	"sync"
)

// pressReceiptIdentity names one button press: the authenticated workspace
// plus the full action identity of its interactive envelope. A redelivery
// repeats all four action parts; a new press of the same button differs in
// trigger and action time. Every part is required.
type pressReceiptIdentity struct {
	Workspace string
	Action    socketActionIdentity
}

func (id pressReceiptIdentity) complete() bool {
	return id.Workspace != "" && id.Action.Trigger != "" && id.Action.Block != "" &&
		id.Action.Action != "" && id.Action.Time != ""
}

// Tickets are instance-local capabilities, as for event receipts. Copying a
// ticket does not copy its authority to begin, complete or abandon.
type pressReceiptTicket struct{ identity pressReceiptIdentity }

type pressReceiptAdmission struct {
	Status eventReceiptStatus
	Ticket *pressReceiptTicket // only a new admission owns delivery
}

type pressReceipt struct {
	ticket     *pressReceiptTicket
	started    bool
	delivered  bool
	turnedAway bool
}

// pressReceiptLedger admits each button press once for one driver lifetime.
// It has the shape of eventReceiptLedger, keyed by press instead of event, and
// the same rules: the zero value is ready, the same ledger is kept across
// connection generations, entries are never evicted, and all methods are
// concurrency-safe. It does not authenticate, decode, persist across restart,
// or build the choice from the envelope.
type pressReceiptLedger struct {
	mu       sync.Mutex
	receipts map[pressReceiptIdentity]*pressReceipt
}

var (
	errPressReceiptIdentity = errors.New("slack: press receipt requires workspace and full action identity")
	errPressReceiptKind     = errors.New("slack: press receipt requires an interactive envelope")
)

// admit reserves delivery of one press. Statuses and the turned-away rule
// match eventReceiptLedger.admit.
func (l *pressReceiptLedger) admit(id pressReceiptIdentity) (pressReceiptAdmission, error) {
	if !id.complete() {
		return pressReceiptAdmission{}, errPressReceiptIdentity
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.receipts[id]
	if s != nil {
		if s.delivered {
			return pressReceiptAdmission{Status: eventReceiptDelivered}, nil
		}
		if s.ticket != nil {
			s.turnedAway = true
			return pressReceiptAdmission{Status: eventReceiptInFlight}, nil
		}
	} else {
		s = &pressReceipt{}
		if l.receipts == nil {
			l.receipts = make(map[pressReceiptIdentity]*pressReceipt)
		}
		l.receipts[id] = s
	}
	ticket := &pressReceiptTicket{identity: id}
	s.ticket = ticket
	s.turnedAway = false
	return pressReceiptAdmission{Status: eventReceiptNew, Ticket: ticket}, nil
}

// begin commits the sink call immediately before it is made.
func (l *pressReceiptLedger) begin(ticket *pressReceiptTicket) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.current(ticket)
	if s == nil || s.started || s.delivered {
		return false
	}
	s.started = true
	return true
}

// complete is called only after the sink returns. A missing completion keeps
// the press in flight, so later copies are still dropped.
func (l *pressReceiptLedger) complete(ticket *pressReceiptTicket) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.current(ticket)
	if s == nil || !s.started || s.delivered {
		return false
	}
	s.delivered = true
	return true
}

// abandon gives back a reservation whose sink call has not begun, for example
// because its ACK failed and Slack is expected to redeliver. As for events, it
// keeps the reservation when a copy was already turned away meanwhile.
func (l *pressReceiptLedger) abandon(ticket *pressReceiptTicket) eventReceiptAbandonResult {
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
// foreign-ledger tickets.
func (l *pressReceiptLedger) current(ticket *pressReceiptTicket) *pressReceipt {
	if ticket == nil {
		return nil
	}
	s := l.receipts[ticket.identity]
	if s == nil || s.ticket != ticket {
		return nil
	}
	return s
}

// pressOutcome says what receiveInteractivePress did with one envelope.
type pressOutcome uint8

const (
	// pressRefused: no ACK was sent and no sink was called.
	pressRefused pressOutcome = iota
	// pressUnacknowledged: the ACK failed and the reservation was released,
	// so Slack still owns redelivery. No sink was called.
	pressUnacknowledged
	// pressDropped: the press was seen before. The ACK was sent and no sink
	// was called.
	pressDropped
	// pressDelivered: the press is new; deliver was called once.
	pressDelivered
)

// receiveInteractivePress acknowledges one decoded interactive envelope and
// calls deliver only the first time its press is seen. workspace must be the
// authenticated workspace that sent the envelope, not a value read from it.
// A non-interactive envelope or an identity with an empty field is refused
// before ACK. ack receives the encoded ACK frame and must report success only
// after it is written. A duplicate is acknowledged and dropped, even when its
// first copy is still in flight. When a new press's ACK fails, the reservation
// is released and deliver is not called, unless a copy was already turned away
// meanwhile: then nobody else will deliver it, so it is delivered here and the
// ACK error is returned with pressDelivered, so callers check the outcome
// before the error. Releasing on a failed ACK follows the event path and relies
// on Slack redelivering; the captures do not prove that it always does.
// deliver runs synchronously; the ledger's lock never spans it.
func receiveInteractivePress(ctx context.Context, l *pressReceiptLedger, workspace string, env socketEnvelope, ack func(context.Context, []byte) error, deliver func()) (pressOutcome, error) {
	if err := ctx.Err(); err != nil {
		return pressRefused, err
	}
	if l == nil || ack == nil || deliver == nil {
		return pressRefused, errors.New("slack: press receipt requires a ledger, ACK and sink")
	}
	if env.Kind != socketEnvelopeInteractive {
		return pressRefused, errPressReceiptKind
	}
	frame, err := encodeSocketAck(env)
	if err != nil {
		return pressRefused, err
	}
	a, err := l.admit(pressReceiptIdentity{Workspace: workspace, Action: env.Action})
	if err != nil {
		return pressRefused, err
	}
	ackErr := ack(ctx, frame)
	if a.Status != eventReceiptNew {
		return pressDropped, ackErr
	}
	if ackErr != nil && l.abandon(a.Ticket) == eventReceiptAbandoned {
		return pressUnacknowledged, ackErr
	}
	if !l.begin(a.Ticket) {
		// Unreachable while this call alone holds the ticket; never deliver twice.
		return pressDropped, ackErr
	}
	deliver()
	l.complete(a.Ticket)
	return pressDelivered, ackErr
}
