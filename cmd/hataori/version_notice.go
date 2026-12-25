package main

import (
	"context"
	"errors"
	"time"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/surface"
)

func configureVersionNotices(r *runner.Runner, fronts []*chat.FrontEnd, timeout time.Duration) {
	var owners []*chat.FrontEnd
	for _, fe := range fronts {
		if len(fe.People.IDs(fe.People.Owner(), fe.Name)) == 0 {
			r.Log.Warn("runner: no owner identity for CLI version notices", "client", fe.Name)
			continue
		}
		owners = append(owners, fe)
	}
	r.TellOwner = func(ctx context.Context, key string, n runner.UnverifiedCLI) error {
		var errs []error
		for _, fe := range owners {
			tctx, cancel := context.WithTimeout(ctx, timeout)
			errs = append(errs, fe.TellOwnerUnverifiedCLI(tctx, key, n.Agent, n.Installed, n.Verified))
			cancel()
		}
		return errors.Join(errs...)
	}
	r.TellUncheckedCLI = func(ctx context.Context, key string, n runner.UncheckedCLI) error {
		var errs []error
		for _, fe := range owners {
			tctx, cancel := context.WithTimeout(ctx, timeout)
			err := fe.TellOwnerUncheckedCLI(tctx, key, n.Agent, n.Version, n.Checked)
			cancel()
			// A service that cannot be used before its settings change is
			// told at the next start, which reads the version again.
			if !surface.Unusable(err) {
				errs = append(errs, err)
			}
		}
		return errors.Join(errs...)
	}
}

func startVersionNotices(ctx context.Context, r *runner.Runner, fronts []*chat.FrontEnd, timeout time.Duration) func() {
	configureVersionNotices(r, fronts, timeout)
	nctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{}, 2)
	go func() {
		defer func() { done <- struct{}{} }()
		r.VersionNotices(nctx)
	}()
	go func() {
		defer func() { done <- struct{}{} }()
		r.CheckCLIVersions(nctx)
	}()
	return func() { cancel(); <-done; <-done }
}
