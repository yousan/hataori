package core

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

var errWorkerEffortUnavailable = errors.New("dashboard worker effort unavailable")

type workerEffortSource struct{ fingerprint, generation string }
type workerEffortSources struct {
	mu                  sync.Mutex
	initialized, failed bool
	sources             map[string]workerEffortSource
}

// ObserveWorkerEffort is called once after configuration assembly, before any
// dashboard request or recovery. It records only source metadata, never reads
// the optional effort-value table, and never returns an error to ordinary work.
// In-process embedders must call it explicitly too; an API request cannot
// acquire startup observation authority on behalf of an uninitialized Core.
func (c *Core) ObserveWorkerEffort(ctx context.Context) {
	c.workerEffortSources.mu.Lock()
	defer c.workerEffortSources.mu.Unlock()
	c.observeWorkerEffortLocked(ctx)
}

func (c *Core) observeWorkerEffortLocked(ctx context.Context) {
	state := &c.workerEffortSources
	if state.initialized {
		return
	}
	state.initialized = true
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	sources := make(map[string]workerEffortSource)
	err := c.Store.Update(ctx, func(tx *store.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT scope,source,generation FROM dashboard_worker_effort_sources`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var scope string
			var s workerEffortSource
			if err := rows.Scan(&scope, &s.fingerprint, &s.generation); err != nil {
				rows.Close()
				return err
			}
			sources[scope] = s
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		for scope := range c.Scopes {
			if _, ok := sources[scope]; !ok {
				sources[scope] = workerEffortSource{}
			}
		}
		names := make([]string, 0, len(sources))
		for scope := range sources {
			names = append(names, scope)
		}
		sort.Strings(names)
		for _, scope := range names {
			s := sources[scope]
			fingerprint := c.workerEffortBinding(scope)
			if s.fingerprint != fingerprint || s.generation == "" {
				if _, err := tx.ExecContext(ctx, `INSERT INTO dashboard_worker_effort_sources(scope,source,generation) VALUES(?,?,lower(hex(randomblob(16))))
				 ON CONFLICT(scope) DO UPDATE SET source=excluded.source,generation=excluded.generation`, scope, fingerprint); err != nil {
					return err
				}
				if err := tx.QueryRowContext(ctx, `SELECT source,generation FROM dashboard_worker_effort_sources WHERE scope=?`, scope).Scan(&s.fingerprint, &s.generation); err != nil {
					return err
				}
				sources[scope] = s
			}
		}
		return nil
	})
	if err != nil {
		state.failed = true
		if c.Log != nil {
			c.Log.Warn("dashboard worker effort source observation unavailable")
		}
		return
	}
	state.sources = sources
}

// A cached Core can advance only its own still-current observation. An older
// Core cannot reclaim a generation superseded by another initialized Core.
func (c *Core) workerEffortSource(ctx context.Context, scope string) (workerEffortSource, error) {
	c.workerEffortSources.mu.Lock()
	defer c.workerEffortSources.mu.Unlock()
	state := &c.workerEffortSources
	if !state.initialized || state.failed {
		return workerEffortSource{}, errWorkerEffortUnavailable
	}
	previous, ok := state.sources[scope]
	if !ok {
		return workerEffortSource{}, control.ErrPreferenceConflict
	}
	fingerprint := c.workerEffortBinding(scope)
	if fingerprint == previous.fingerprint {
		return previous, nil
	}
	// After startup, an authorized observed transition commits independently
	// of request validation/cancellation. Never use this path to initialize.
	observationCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	var next workerEffortSource
	err := c.Store.Update(observationCtx, func(tx *store.Tx) error {
		result, err := tx.ExecContext(observationCtx, `UPDATE dashboard_worker_effort_sources SET source=?,generation=lower(hex(randomblob(16))) WHERE scope=? AND source=? AND generation=?`, fingerprint, scope, previous.fingerprint, previous.generation)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return control.ErrPreferenceConflict
		}
		return tx.QueryRowContext(observationCtx, `SELECT source,generation FROM dashboard_worker_effort_sources WHERE scope=?`, scope).Scan(&next.fingerprint, &next.generation)
	})
	if err != nil {
		if errors.Is(err, control.ErrPreferenceConflict) {
			return workerEffortSource{}, err
		}
		state.failed = true
		return workerEffortSource{}, errWorkerEffortUnavailable
	}
	state.sources[scope] = next
	return next, nil
}

func workerEffortValueBinding(s workerEffortSource) string {
	return preferenceSum(s.fingerprint + ":" + s.generation)
}

func (c *Core) workerEffortReadError(err error) {
	// Uncertain journal history disables only this optional feature. Keep the
	// latch until a new explicit startup; ordinary recovery never consults it.
	if errors.Is(err, errWorkerEffortUnavailable) {
		c.workerEffortSources.mu.Lock()
		c.workerEffortSources.failed = true
		c.workerEffortSources.mu.Unlock()
	}
}
