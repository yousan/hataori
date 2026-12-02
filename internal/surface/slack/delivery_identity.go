package slack

import (
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/surface"
)

const deliveryEventType = "hataori_outbox"

// deliveryMetadata is an outbound envelope, not a service response decoder.
// The caller supplies an opaque outbox key, never message content or a secret.
// This encoder preserves that supplied identity; it does not sanitize arbitrary
// user data into a key or establish which keys the service preserves/accepts.
type deliveryMetadata struct {
	EventType    string            `json:"event_type"`
	EventPayload map[string]string `json:"event_payload"`
}

func encodeDeliveryMetadata(key string) ([]byte, error) {
	if !validDeliveryKey(key) {
		return nil, errors.New("slack: invalid delivery key")
	}
	return json.Marshal(deliveryMetadata{deliveryEventType, map[string]string{"key": key}})
}

// deliveryMetadataKey checks an already normalized envelope. Only our exact
// envelope is an identity; extra payload fields and foreign events are refused.
// A future decoder must independently reject ambiguous raw fields; unmarshalling
// arbitrary service JSON into this outbound struct is not that validation.
func deliveryMetadataKey(m deliveryMetadata) (string, bool) {
	key, ok := m.EventPayload["key"]
	return key, m.EventType == deliveryEventType && len(m.EventPayload) == 1 && ok && validDeliveryKey(key)
}

func validDeliveryKey(key string) bool { return key != "" && utf8.ValidString(key) }

type deliveryAction uint8

const (
	deliveryWait deliveryAction = iota
	deliveryReconcile
	deliveryPost
	deliveryReuse
)

type deliveryIdentity struct {
	conv surface.Conversation
	key  string
}

// A ticket binds one result to one issued operation. Pointer identity prevents
// replay across operations or planner instances, including after restart.
type deliveryTicket struct {
	identity deliveryIdentity
	action   deliveryAction
}

type deliveryPlan struct {
	action deliveryAction
	ticket *deliveryTicket
	ref    surface.MessageRef
}

type deliveryState struct {
	ticket *deliveryTicket
	ready  bool
	ref    surface.MessageRef
}

// deliveryPlanner is an in-memory, offline state calculation for one adapter
// instance. The zero value starts with no delivery evidence. Its caller must
// serialize access, execute each issued ticket at most once, and finish/abandon
// that operation before reporting its result. No new operation is issued while
// a ticket is outstanding. Planning a post never records success.
// To abandon a finished operation, report an empty history/result for its ticket.
// A false result is a refusal, not a retry instruction; the caller diagnoses
// invalid/ambiguous inputs instead of blindly looping. Accepted references are
// retained for this planner's lifetime; integration owns its lifetime policy.
//
// Each previously unseen conversation/key requires its own reconciliation.
// This conservative helper does not implement a conversation-wide history
// cache, durable outbox, service decoding, retry loop or exactly-once transport.
type deliveryPlanner struct {
	states map[deliveryIdentity]deliveryState
}

func (p *deliveryPlanner) plan(conv surface.Conversation, key string) (deliveryPlan, error) {
	if conv.Channel == "" || !validDeliveryKey(key) {
		return deliveryPlan{}, errors.New("slack: delivery requires a conversation and key")
	}
	id := deliveryIdentity{conv, key}
	s := p.states[id]
	if s.ref.ID != "" {
		return deliveryPlan{action: deliveryReuse, ref: s.ref}, nil
	}
	if s.ticket != nil {
		return deliveryPlan{action: deliveryWait}, nil
	}
	action := deliveryReconcile
	if s.ready {
		action = deliveryPost
	}
	ticket := &deliveryTicket{identity: id, action: action}
	if p.states == nil {
		p.states = make(map[deliveryIdentity]deliveryState)
	}
	// Consume no-match evidence before returning a post plan. Repeated calls
	// cannot issue the same write, even before its outcome is reported.
	p.states[id] = deliveryState{ticket: ticket}
	return deliveryPlan{action: action, ticket: ticket}, nil
}

// deliveryCandidate is trusted normalized identity evidence. Integration must
// verify the configured app's authorship and decode metadata before supplying
// it; a matching public metadata key alone does not authenticate a message.
type deliveryCandidate struct {
	Ref surface.MessageRef
	Key string
}

// Complete means an authoritative search for this exact conversation/key, not
// merely one page with no match. Unknown, partial, failed or inaccessible reads
// must leave it false. The evidence must cover any earlier writes for this
// identity, including an uncertain post: a lagging read cannot prove no-match.
// Integration must establish service key preservation and search consistency
// before asserting completeness. No service payload is accepted here.
type deliveryHistory struct {
	Conv       surface.Conversation
	Key        string
	Complete   bool
	Candidates []deliveryCandidate
}

// reconciled consumes the current read ticket. Malformed/uncertain evidence
// leaves reconciliation required; stale tickets cannot change any state.
func (p *deliveryPlanner) reconciled(ticket *deliveryTicket, history deliveryHistory) bool {
	if !p.current(ticket, deliveryReconcile) {
		return false
	}
	id := ticket.identity
	delete(p.states, id)
	if history.Conv != id.conv || history.Key != id.key || !history.Complete {
		return false
	}
	var found surface.MessageRef
	for _, candidate := range history.Candidates {
		if candidate.Ref.Conv != id.conv || candidate.Ref.ID == "" || !validDeliveryKey(candidate.Key) {
			return false
		}
		if candidate.Key != id.key {
			continue
		}
		// Even identical duplicate candidates require the integration layer to
		// resolve its observation; never choose arbitrarily among matches.
		if found.ID != "" {
			return false
		}
		found = candidate.Ref
	}
	p.states[id] = deliveryState{ready: found.ID == "", ref: found}
	return true
}

// deliveryResult describes a positively accepted post, or an uncertain/error
// outcome. A returned reference accompanying an error is not acceptance.
type deliveryResult struct {
	Accepted bool
	Key      string
	Ref      surface.MessageRef
}

func (p *deliveryPlanner) posted(ticket *deliveryTicket, result deliveryResult) bool {
	if !p.current(ticket, deliveryPost) {
		return false
	}
	id := ticket.identity
	delete(p.states, id)
	if !result.Accepted || result.Key != id.key || result.Ref.Conv != id.conv || result.Ref.ID == "" {
		return false
	}
	p.states[id] = deliveryState{ref: result.Ref}
	return true
}

func (p *deliveryPlanner) current(ticket *deliveryTicket, action deliveryAction) bool {
	return ticket != nil && ticket.action == action && p.states[ticket.identity].ticket == ticket
}
