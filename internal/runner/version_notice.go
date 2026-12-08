package runner

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/store"
)

func (r *Runner) recordVersionResult(ctx context.Context, name string, launch agent.Launch, launchErr error) {
	var mismatch *agent.UnverifiedVersionError
	var verified *agent.VersionVerifiedError
	if !errors.As(launchErr, &mismatch) && !(launchErr == nil && launch.Confined) && !errors.As(launchErr, &verified) {
		return
	}
	// Persist before the caller records the failed launch, including when its
	// request was cancelled. Episode IDs do not depend on clock resolution.
	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	err := r.Store.Update(dctx, func(tx *store.Tx) error {
		if mismatch != nil {
			_, err := tx.ExecContext(dctx, `INSERT INTO agent_version_outages (agent, installed, verified)
				VALUES (?, ?, ?) ON CONFLICT DO NOTHING`, name, mismatch.Installed, mismatch.Verified)
			return err
		}
		_, err := tx.ExecContext(dctx, `UPDATE agent_version_outages SET closed = 1 WHERE agent = ? AND closed = 0`, name)
		return err
	})
	if err != nil {
		r.Log.Error("runner: recording a CLI version outage", "agent", name, "err", err)
	}
}

// VersionNotices retries pending owner notices until ctx ends. Closed episodes
// whose notice was not queued yet remain pending, also after a daemon restart.
// The daemon starts this once, and cancels and joins it before closing the store.
func (r *Runner) VersionNotices(ctx context.Context) error {
	wait := time.Second
	for {
		err := r.sendVersionNotices(ctx)
		if err != nil && ctx.Err() == nil {
			r.Log.Warn("runner: the owner could not be told about an unverified CLI; trying again", "err", err, "in", wait)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
		if err != nil {
			wait = min(wait*2, time.Minute)
		} else {
			wait = time.Second
		}
	}
}

// UnverifiedCLI is what the owner is told when a confined launch was refused
// because the installed CLI is not the verified one. It is data only: the
// chat side picks and formats the text in the owner's language.
type UnverifiedCLI struct {
	Agent, Installed, Verified string
}

func (r *Runner) sendVersionNotices(ctx context.Context) error {
	if r.TellOwner == nil {
		return nil
	}
	type outage struct {
		id                         int64
		agent, installed, verified string
	}
	rows, err := r.Store.DB.QueryContext(ctx, `SELECT id, agent, installed, verified FROM agent_version_outages WHERE told = 0 ORDER BY id`)
	if err != nil {
		return err
	}
	var pending []outage
	for rows.Next() {
		var o outage
		if err := rows.Scan(&o.id, &o.agent, &o.installed, &o.verified); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, o)
	}
	err = rows.Err()
	rows.Close() // TellOwner writes through the same store.
	if err != nil {
		return err
	}
	var errs []error
	for _, o := range pending {
		if err := ctx.Err(); err != nil {
			return err
		}
		key := fmt.Sprintf("unverified-cli:%d", o.id)
		err := r.TellOwner(ctx, key, UnverifiedCLI{Agent: o.agent, Installed: o.installed, Verified: o.verified})
		if err != nil {
			errs = append(errs, err)
			continue // One unreachable service must not starve later incidents.
		}
		if _, err := r.Store.DB.ExecContext(ctx, `UPDATE agent_version_outages SET told = 1 WHERE id = ?`, o.id); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
