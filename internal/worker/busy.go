package worker

import (
	"context"
	"encoding/json"

	"github.com/yousan/hataori/internal/workerproto"
)

// A workspace clone, fetch or removal can take as long as its remote download
// (up to check_timeout_seconds for a removal proof). It runs that work without
// r.mu, so health, inventory and other runs' requests are answered meanwhile.
// Its run is busy until it reacquires r.mu: every request naming that run waits
// first, so no two operations on one run or its workspace overlap, and Close
// keeps the resident lock until the work has recorded its outcome.

// slow runs work without r.mu, which the caller holds, with target busy.
// work must not read or change r.state; it reacquires r.mu itself when it must.
func (r *Resident) slow(target workerproto.Target, work func() error) error {
	key := targetKey(target)
	r.busy[key] = true
	r.inflight++
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.busy, key)
		r.inflight--
		r.idle.Broadcast()
	}()
	return work()
}

// locked runs f with r.mu from inside slow's work.
func (r *Resident) locked(f func() error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return f()
}

// awaitTargets waits, with r.mu held, until no slow operation runs for any of
// targets. It reports false when ctx ends first. A closing resident does not
// end the wait: Close itself waits for the same operation, and the caller's
// closed check refuses afterwards.
func (r *Resident) awaitTargets(ctx context.Context, targets ...workerproto.Target) bool {
	busy := func() bool {
		for _, t := range targets {
			if r.busy[targetKey(t)] {
				return true
			}
		}
		return false
	}
	if !busy() {
		return true
	}
	stop := context.AfterFunc(ctx, func() {
		r.mu.Lock()
		r.idle.Broadcast()
		r.mu.Unlock()
	})
	defer stop()
	for busy() && !r.closed && ctx.Err() == nil {
		r.idle.Wait()
	}
	return r.closed || !busy()
}

// routedTargets lists the runs a request may change or read, from its
// preliminary JSON: its own target and, for a workspace transfer, the run it
// takes the workspace from. They are used only as in-memory wait keys.
func routedTargets(route workerproto.Message) []workerproto.Target {
	if route.Target == nil {
		return nil
	}
	targets := []workerproto.Target{*route.Target}
	if route.Op == "bind_workspace" {
		var b workerproto.BindWorkspace
		if json.Unmarshal(route.Body, &b) == nil {
			targets = append(targets, b.Previous)
		}
	}
	return targets
}
