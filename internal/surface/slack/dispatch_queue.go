package slack

import (
	"errors"
	"sync"

	"github.com/yousan/hataori/internal/surface"
)

var (
	errDispatchClosed   = errors.New("slack: dispatch queue is closed")
	errDispatchFull     = errors.New("slack: dispatch queue is full")
	errDispatchInvalid  = errors.New("slack: dispatch requires a conversation and callback")
	errDispatchCanceled = errors.New("slack: dispatch canceled before invocation")
	errDispatchRole     = errors.New("slack: a delivery queue does not run inbound callbacks")
)

// dispatchQueue orders already-normalized callbacks for one workspace. It owns
// no connection or event identity. The caller must complete the actual envelope
// ACK before admitting its callback, and handle refusal without claiming delivery.
// Use one queue across reconnects so an old callback cannot overlap a new one.
//
// All methods are concurrency-safe. Capacity bounds queued plus started work,
// with one worker per active conversation. A blocked callback uses its slot but
// holds no queue lock. Workers exit as soon as their conversations become idle.
// Capacity is global: when full, even another conversation is refused promptly.
// This helper reserves no per-conversation quota; overload handling is the caller's.
//
// A queue has one role, fixed when it is made. newDispatchQueue makes an inbound
// queue for acknowledged callbacks; newDeliveryQueue makes a queue that carries
// only deliveryExecutor work. Inbound callbacks await deliveries, so the two must
// never share a queue: see deliveryExecutor.
type dispatchQueue struct {
	mu         sync.Mutex
	capacity   int
	pending    int
	closed     bool
	deliveries bool // immutable after construction
	lanes      map[surface.Conversation]*dispatchLane
	done       chan struct{}
}

type dispatchLane struct {
	first, last *dispatchCall
}

type dispatchCall struct {
	callback func()
	result   chan error
	next     *dispatchCall
}

func newDispatchQueue(capacity int) *dispatchQueue {
	if capacity <= 0 {
		panic("slack: dispatch capacity must be positive")
	}
	return &dispatchQueue{
		capacity: capacity,
		lanes:    make(map[surface.Conversation]*dispatchLane),
		done:     make(chan struct{}),
	}
}

// newDeliveryQueue makes a queue for one deliveryExecutor. It refuses
// acknowledged inbound callbacks, and only it is accepted by deliver.
func newDeliveryQueue(capacity int) *dispatchQueue {
	q := newDispatchQueue(capacity)
	q.deliveries = true
	return q
}

// admit never waits for callback execution or a free slot. Successful admissions
// are ordered by the queue lock; concurrent callers have no earlier ordering.
// The returned buffered channel receives exactly one result, then closes: nil
// after callback returns, or errDispatchCanceled if canceled before invocation
// was committed. Refusal returns no result channel and never invokes callback.
// Callbacks must return normally; they must not wait on this queue's done signal
// or on another callback queued behind them in the same conversation.
func (q *dispatchQueue) admit(conv surface.Conversation, callback func()) (<-chan error, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return nil, errDispatchClosed
	}
	if conv.Channel == "" || callback == nil {
		return nil, errDispatchInvalid
	}
	if q.pending == q.capacity {
		return nil, errDispatchFull
	}
	call := &dispatchCall{callback: callback, result: make(chan error, 1)}
	lane := q.lanes[conv]
	if lane == nil {
		lane = &dispatchLane{}
		q.lanes[conv] = lane
		go q.run(conv, lane)
	}
	if lane.last == nil {
		lane.first = call
	} else {
		lane.last.next = call
	}
	lane.last = call
	q.pending++
	return call.result, nil
}

func (q *dispatchQueue) run(conv surface.Conversation, lane *dispatchLane) {
	for {
		q.mu.Lock()
		call := lane.first
		if call == nil {
			q.retireLocked(conv)
			q.mu.Unlock()
			return
		}
		// Removing the call commits its invocation. Cancellation can no longer
		// report it as unstarted, including before the function's first line.
		lane.first = call.next
		if lane.first == nil {
			lane.last = nil
		}
		call.next = nil
		q.mu.Unlock()

		call.callback()

		q.mu.Lock()
		q.pending--
		call.result <- nil
		close(call.result)
		if lane.first == nil {
			// Retire the lane in the same critical section that releases its
			// last capacity slot, before another conversation can use it.
			q.retireLocked(conv)
			q.mu.Unlock()
			return
		}
		q.mu.Unlock()
	}
}

func (q *dispatchQueue) retireLocked(conv surface.Conversation) {
	delete(q.lanes, conv)
	if q.closed && len(q.lanes) == 0 {
		close(q.done)
	}
}

// close refuses new work and drains accepted callbacks in order. It returns
// immediately; done closes only once all workers finish their accepted work.
// A callback that never returns keeps done open. close is idempotent.
func (q *dispatchQueue) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closeLocked()
}

func (q *dispatchQueue) closeLocked() {
	if !q.closed {
		q.closed = true
		if len(q.lanes) == 0 {
			close(q.done)
		}
	}
}

// cancel closes admission and cancels all still-queued calls with an explicit
// result. It never waits for, interrupts, or completes a started callback. It may
// be used after close to cancel the remaining drain, and is idempotent. Work
// whose invocation was committed must not be retried merely because of cancel.
func (q *dispatchQueue) cancel() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closeLocked()
	for _, lane := range q.lanes {
		for call := lane.first; call != nil; {
			next := call.next
			call.next = nil
			call.callback = nil
			call.result <- errDispatchCanceled
			close(call.result)
			q.pending--
			call = next
		}
		lane.first, lane.last = nil, nil
	}
}
