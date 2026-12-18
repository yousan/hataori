package worker

import (
	"context"
	"time"
)

// baseRetirementEvery, when a test sets it, is the interval of the pass.
var baseRetirementEvery time.Duration

// baseRetirementInterval is a quarter of the retention, at least a second and
// at most ten minutes, as the daemon's purge pass; ten minutes when the
// worker's configuration disables purge.
func (r *Resident) baseRetirementInterval() time.Duration {
	if baseRetirementEvery > 0 {
		return baseRetirementEvery
	}
	retention := r.remover().Retention
	if retention <= 0 {
		return 10 * time.Minute
	}
	return min(max(retention/4, time.Second), 10*time.Minute)
}

// retireBasesPass retires the reflink checkout bases that new workspaces of
// this root no longer use, and purges retired ones whose retention has
// passed, until ctx ends or the resident closes: at the start and then every
// interval. Each pass runs without r.mu, so requests are answered meanwhile;
// Close waits for a pass that is running. A base that cannot be proven stays
// and is tried again on the next pass.
func (r *Resident) retireBasesPass(ctx context.Context, every time.Duration) {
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
	// Only names the removal made are purged: the bases retired here. A
	// registered workspace's trash is named worker-<handle> and is purged
	// only by the main's acknowledged purge operation. A zero retention
	// disables purge here too.
	if rm.Retention > 0 {
		rm.Purge()
	}
	rm.RetireBases(ctx)
	return true
}
