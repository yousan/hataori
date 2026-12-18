package worker

import (
	"context"
	"time"
)

// defaultBaseRetention keeps retired checkout bases in trash/ when the
// worker's configuration names no retention, as the daemon's default does.
const defaultBaseRetention = 7 * 24 * time.Hour

// baseRetirementEvery, when a test sets it, is the interval of the pass.
var baseRetirementEvery time.Duration

// retireBasesPass retires the reflink checkout bases that new workspaces of
// this root no longer use, and purges retired ones whose retention has
// passed, until ctx ends or the resident closes: at the start and then every
// quarter of the retention, at least every second and at most every ten
// minutes. Each pass runs without r.mu, so requests are answered meanwhile;
// Close waits for a pass that is running. A base that cannot be proven stays
// and is tried again on the next pass.
func (r *Resident) retireBasesPass(ctx context.Context) {
	every := min(max(r.baseRetention()/4, time.Second), 10*time.Minute)
	if baseRetirementEvery > 0 {
		every = baseRetirementEvery
	}
	for {
		if !r.retireBases(ctx) {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// retireBases runs one pass. It reports false when the resident is closed.
func (r *Resident) retireBases(ctx context.Context) bool {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return false
	}
	r.inflight++
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		r.inflight--
		r.idle.Broadcast()
		r.mu.Unlock()
	}()
	// The remover reads only what Open fixed: the root and the workspace
	// configuration. RetireBases takes the mirror lock and the removal
	// proof's own lock, as on the daemon, so a creation copying from a base
	// is never disturbed.
	rm := r.remover()
	rm.Retention = r.baseRetention()
	// Only names the removal made are purged: the bases retired here. A
	// registered workspace's trash is named worker-<handle> and is purged
	// only by the main's acknowledged purge operation.
	rm.Purge()
	rm.RetireBases(ctx)
	return true
}

func (r *Resident) baseRetention() time.Duration {
	if s := r.workspaceConfig.RetentionSeconds; s > 0 {
		return time.Duration(s) * time.Second
	}
	return defaultBaseRetention
}
