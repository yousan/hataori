package slack

import (
	"context"
	"sync"
	"time"
)

// pacer schedules admissions for one workspace. Keys and Retry-After durations
// are already decoded by the caller; this helper performs no service calls.
// The driver must share one pacer across concurrent calls in that workspace.
type pacer struct {
	mu           sync.Mutex
	postInterval time.Duration
	channels     map[string]time.Time
	methods      map[string]time.Time
}

// newPacer takes the channel post interval (time.Second for Slack).
func newPacer(postInterval time.Duration) *pacer {
	if postInterval <= 0 {
		panic("slack: post interval must be positive")
	}
	return &pacer{
		postInterval: postInterval,
		channels:     make(map[string]time.Time),
		methods:      make(map[string]time.Time),
	}
}

// wait admits one call. For a post, channel is the channel key shared by all
// its threads; for other methods, pass an empty channel. Method is always the
// decoded method key. The caller must call wait again for every retry and start
// its call promptly on success. Already admitted calls cannot be recalled by a
// later retryAfter or cancellation. Waiting does not reserve a future slot.
// Admission is not FIFO; callers must serialize posts that require ordering.
func (p *pacer) wait(ctx context.Context, channel, method string) error {
	for {
		p.mu.Lock()
		if err := ctx.Err(); err != nil {
			p.mu.Unlock()
			return err
		}
		now := time.Now()
		deadline := p.methods[method]
		if channel != "" && p.channels[channel].After(deadline) {
			deadline = p.channels[channel]
		}
		if !deadline.After(now) {
			if channel != "" {
				p.channels[channel] = now.Add(p.postInterval)
			}
			p.mu.Unlock()
			return nil
		}
		// Make the timer against the same clock while holding the lock. On wake,
		// recheck both deadlines: another caller may have extended either one.
		timer := time.NewTimer(deadline.Sub(now))
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// retryAfter delays all subsequent admissions of method, across channels.
// Concurrent or shorter retry delays never shorten an existing deadline.
func (p *pacer) retryAfter(method string, delay time.Duration) {
	if delay <= 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	deadline := time.Now().Add(delay)
	if deadline.After(p.methods[method]) {
		p.methods[method] = deadline
	}
}
