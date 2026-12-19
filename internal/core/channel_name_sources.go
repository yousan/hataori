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

var errChannelNamesUnavailable = errors.New("dashboard channel names unavailable")

type channelNameSource struct{ fingerprint, generation string }
type channelNameSources struct {
	mu                  sync.Mutex
	initialized, failed bool
	sources             map[string]channelNameSource
}

// ObserveChannelNames is called once after configuration assembly, before any
// dashboard request or recovery. It records only source metadata, never reads
// the optional label-value table, and never returns an error to ordinary work.
// In-process embedders must call it explicitly too; an API request cannot
// acquire startup observation authority on behalf of an uninitialized Core.
func (c *Core) ObserveChannelNames(ctx context.Context) {
	c.channelNames.mu.Lock()
	defer c.channelNames.mu.Unlock()
	c.observeChannelNamesLocked(ctx)
}

func (c *Core) observeChannelNamesLocked(ctx context.Context) {
	state := &c.channelNames
	if state.initialized {
		return
	}
	state.initialized = true
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	sources := make(map[string]channelNameSource)
	err := c.Store.Update(ctx, func(tx *store.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT scope,source,generation FROM dashboard_channel_name_sources`)
		if err != nil {
			return err
		}
		for rows.Next() {
			var scope string
			var s channelNameSource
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
				sources[scope] = channelNameSource{}
			}
		}
		names := make([]string, 0, len(sources))
		for scope := range sources {
			names = append(names, scope)
		}
		sort.Strings(names)
		for _, scope := range names {
			s := sources[scope]
			fingerprint := c.channelNameBinding(scope)
			if s.fingerprint != fingerprint || s.generation == "" {
				if _, err := tx.ExecContext(ctx, `INSERT INTO dashboard_channel_name_sources(scope,source,generation) VALUES(?,?,lower(hex(randomblob(16))))
				 ON CONFLICT(scope) DO UPDATE SET source=excluded.source,generation=excluded.generation`, scope, fingerprint); err != nil {
					return err
				}
				if err := tx.QueryRowContext(ctx, `SELECT source,generation FROM dashboard_channel_name_sources WHERE scope=?`, scope).Scan(&s.fingerprint, &s.generation); err != nil {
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
			c.Log.Warn("dashboard channel name source observation unavailable")
		}
		return
	}
	state.sources = sources
}

// A cached Core can advance only its own still-current observation. An older
// Core cannot reclaim a generation superseded by another initialized Core.
func (c *Core) channelNameSource(ctx context.Context, scope string) (channelNameSource, error) {
	c.channelNames.mu.Lock()
	defer c.channelNames.mu.Unlock()
	state := &c.channelNames
	if !state.initialized || state.failed {
		return channelNameSource{}, errChannelNamesUnavailable
	}
	previous, ok := state.sources[scope]
	if !ok {
		return channelNameSource{}, control.ErrSettingConflict
	}
	fingerprint := c.channelNameBinding(scope)
	if fingerprint == previous.fingerprint {
		return previous, nil
	}
	// After startup, an authorized observed transition commits independently
	// of request validation/cancellation. Never use this path to initialize.
	observationCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	var next channelNameSource
	err := c.Store.Update(observationCtx, func(tx *store.Tx) error {
		result, err := tx.ExecContext(observationCtx, `UPDATE dashboard_channel_name_sources SET source=?,generation=lower(hex(randomblob(16))) WHERE scope=? AND source=? AND generation=?`, fingerprint, scope, previous.fingerprint, previous.generation)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return control.ErrSettingConflict
		}
		return tx.QueryRowContext(observationCtx, `SELECT source,generation FROM dashboard_channel_name_sources WHERE scope=?`, scope).Scan(&next.fingerprint, &next.generation)
	})
	if err != nil {
		if errors.Is(err, control.ErrSettingConflict) {
			return channelNameSource{}, err
		}
		state.failed = true
		return channelNameSource{}, errChannelNamesUnavailable
	}
	state.sources[scope] = next
	return next, nil
}

func channelNameValueBinding(s channelNameSource) string {
	return channelNameSum(s.fingerprint + ":" + s.generation)
}

func (c *Core) channelNameReadError(err error) {
	// Uncertain journal history disables only this optional feature. Keep the
	// latch until a new explicit startup; ordinary recovery never consults it.
	if errors.Is(err, errChannelNamesUnavailable) {
		c.channelNames.mu.Lock()
		c.channelNames.failed = true
		c.channelNames.mu.Unlock()
	}
}
