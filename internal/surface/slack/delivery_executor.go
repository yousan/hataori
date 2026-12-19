package slack

import (
	"context"
	"errors"
	"sync"

	"github.com/yousan/hataori/internal/surface"
)

var (
	errDeliveryHistory   = errors.New("slack: delivery history is not authoritative and unambiguous")
	errDeliveryUncertain = errors.New("slack: post was not confirmed accepted; reconciliation required")
	errDeliveryTicket    = errors.New("slack: delivery ticket is not executable")
	// errDeliveryInboundQueue refuses a queue that may also run inbound
	// callbacks, where a reply awaited from its own conversation would wait
	// behind the awaiting callback until the caller's context ends.
	errDeliveryInboundQueue = errors.New("slack: delivery executor requires its own delivery queue, not the inbound dispatch queue")
)

type deliveryCallbacks struct {
	history func(context.Context, surface.Conversation, string) (deliveryHistory, error)
	post    func(context.Context, surface.Conversation, string) (deliveryResult, error)
}

// deliveryExecutor owns one planner and one delivery queue (newDeliveryQueue).
// Keep both across reconnects. The queue may be shared only with work of this
// executor, never with the inbound dispatch queue that admitAcknowledged feeds:
// an inbound callback posts its replies synchronously, and a delivery to a
// conversation must never be awaited from that conversation's inbound callback
// on the same queue, where it is queued behind the callback awaiting it. deliver
// refuses any other queue at once with errDeliveryInboundQueue. With its own
// queue, a delivery awaited from any inbound callback, for its own conversation
// or another, runs in that delivery lane's order.
//
// The callbacks supply authenticated, normalized evidence under
// deliveryHistory's contract; this helper neither decodes nor authenticates
// service responses. In particular, Complete must cover previous uncertain
// writes, not merely a lagging or partial read.
//
// The queue serializes a conversation through reconciliation and posting. The
// mutex protects planner and ticket state across independent conversations;
// no callback runs under it. Each ticket can start once, including while its
// callback is outstanding. Completed tickets cannot be replayed.
type deliveryExecutor struct {
	queue   *dispatchQueue
	mu      sync.Mutex
	planner deliveryPlanner
	running map[*deliveryTicket]bool
}

// deliver executes at most one reconciliation followed by at most one post.
// It never retries a failed/uncertain operation. A later explicit call must
// reconcile again unless this executor already holds an accepted reference.
// Queue refusal/cancellation and unconfirmed posts return no reference.
//
// Callbacks must return normally, honor ctx when blocking, and obey the queue's
// no-wait-on-following-work contract. A caller canceled after admission may
// return before its callback finishes; the queue still owns that work. A
// positively accepted result is retained even if that caller stopped waiting.
func (e *deliveryExecutor) deliver(ctx context.Context, conv surface.Conversation, key string, callbacks deliveryCallbacks) (surface.MessageRef, error) {
	if err := ctx.Err(); err != nil {
		return surface.MessageRef{}, err
	}
	if e.queue == nil || conv.Channel == "" || !validDeliveryKey(key) || callbacks.history == nil || callbacks.post == nil {
		return surface.MessageRef{}, errors.New("slack: delivery requires a queue, conversation, key and callbacks")
	}
	if !e.queue.deliveries {
		return surface.MessageRef{}, errDeliveryInboundQueue
	}
	var ref surface.MessageRef
	var callErr error
	done, err := e.queue.admit(conv, func() { ref, callErr = e.run(ctx, conv, key, callbacks) })
	if err != nil {
		return surface.MessageRef{}, err
	}
	select {
	case err := <-done:
		if err != nil {
			return surface.MessageRef{}, err
		}
		return ref, callErr
	case <-ctx.Done():
		return surface.MessageRef{}, ctx.Err()
	}
}

func (e *deliveryExecutor) plan(conv surface.Conversation, key string) (deliveryPlan, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.planner.plan(conv, key)
}

func (e *deliveryExecutor) run(ctx context.Context, conv surface.Conversation, key string, callbacks deliveryCallbacks) (surface.MessageRef, error) {
	if err := ctx.Err(); err != nil {
		return surface.MessageRef{}, err
	}
	plan, err := e.plan(conv, key)
	if err != nil {
		return surface.MessageRef{}, err
	}
	if plan.action == deliveryReconcile {
		if err := e.read(ctx, plan.ticket, callbacks.history); err != nil {
			return surface.MessageRef{}, err
		}
		plan, err = e.plan(conv, key)
		if err != nil {
			return surface.MessageRef{}, err
		}
	}
	switch plan.action {
	case deliveryReuse:
		return plan.ref, nil
	case deliveryPost:
		return e.post(ctx, plan.ticket, callbacks.post)
	default:
		return surface.MessageRef{}, errDeliveryTicket
	}
}

func (e *deliveryExecutor) claim(ticket *deliveryTicket, action deliveryAction) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.planner.current(ticket, action) || e.running[ticket] {
		return false
	}
	if e.running == nil {
		e.running = make(map[*deliveryTicket]bool)
	}
	e.running[ticket] = true
	return true
}

func (e *deliveryExecutor) read(ctx context.Context, ticket *deliveryTicket, callback func(context.Context, surface.Conversation, string) (deliveryHistory, error)) error {
	if !e.claim(ticket, deliveryReconcile) {
		return errDeliveryTicket
	}
	var history deliveryHistory
	err := ctx.Err()
	if err == nil {
		history, err = callback(ctx, ticket.identity.conv, ticket.identity.key)
	}
	if err != nil {
		history = deliveryHistory{}
	}
	e.mu.Lock()
	valid := e.planner.reconciled(ticket, history)
	delete(e.running, ticket)
	e.mu.Unlock()
	if err != nil {
		return err
	}
	if !valid {
		return errDeliveryHistory
	}
	return nil
}

func (e *deliveryExecutor) post(ctx context.Context, ticket *deliveryTicket, callback func(context.Context, surface.Conversation, string) (deliveryResult, error)) (surface.MessageRef, error) {
	if !e.claim(ticket, deliveryPost) {
		return surface.MessageRef{}, errDeliveryTicket
	}
	var result deliveryResult
	err := ctx.Err()
	if err == nil {
		result, err = callback(ctx, ticket.identity.conv, ticket.identity.key)
	}
	if err != nil {
		// Even a matching reference accompanying an error is uncertain.
		result = deliveryResult{}
	}
	e.mu.Lock()
	accepted := e.planner.posted(ticket, result)
	delete(e.running, ticket)
	e.mu.Unlock()
	if err != nil {
		return surface.MessageRef{}, err
	}
	if !accepted {
		return surface.MessageRef{}, errDeliveryUncertain
	}
	return result.Ref, nil
}
