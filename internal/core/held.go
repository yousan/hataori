package core

import (
	"sync"
	"time"

	"github.com/yousan/hataori/internal/control"
)

// HeldFor is how long an input refused because a wake's conversation ran
// counts as held after its last refusal (InputHeld). Its client tries
// again well within it, every few seconds; one that gave up holds wakes
// back no longer than this.
const HeldFor = 30 * time.Second

// heldInputs remembers, per thread, when an input other than a wake was
// last refused because a wake's conversation of the thread ran (#1411).
// It is the daemon's memory only: after a restart its client tries again
// and is refused again, or taken.
type heldInputs struct {
	mu  sync.Mutex
	at  map[control.ThreadID]time.Time
	now func() time.Time // nil for time.Now; set by tests
}

func (h *heldInputs) clock() time.Time {
	if h.now != nil {
		return h.now()
	}
	return time.Now()
}

func (h *heldInputs) refused(id control.ThreadID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.at == nil {
		h.at = map[control.ThreadID]time.Time{}
	}
	h.at[id] = h.clock()
}

func (h *heldInputs) taken(id control.ThreadID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.at, id)
}

func (h *heldInputs) held(id control.ThreadID) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	at, ok := h.at[id]
	if !ok {
		return false
	}
	if h.clock().Sub(at) >= HeldFor {
		delete(h.at, id)
		return false
	}
	return true
}

// InputHeld reports whether an input to thread id, such as a person's
// message, was refused because a wake's conversation of the thread ran
// (AsFresh), was refused so within HeldFor, and was not taken since. The
// supervisor's waker sends no wake while it is: a person waiting for an
// answer goes before a wake (#1411).
func (c *Core) InputHeld(id control.ThreadID) bool {
	return c.held.held(id)
}
