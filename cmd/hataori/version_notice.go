package main

import (
	"context"
	"errors"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/runner"
)

func configureVersionNotices(r *runner.Runner, fronts []*chat.FrontEnd) {
	var owners []*chat.FrontEnd
	for _, fe := range fronts {
		if len(fe.People.IDs(fe.People.Owner(), fe.Name)) == 0 {
			r.Log.Warn("runner: no owner identity for CLI version notices", "client", fe.Name)
			continue
		}
		owners = append(owners, fe)
	}
	r.TellOwner = func(ctx context.Context, key, text string) error {
		var errs []error
		for _, fe := range owners {
			errs = append(errs, fe.TellOwner(ctx, key, text))
		}
		return errors.Join(errs...)
	}
}

func startVersionNotices(ctx context.Context, r *runner.Runner, fronts []*chat.FrontEnd) func() {
	configureVersionNotices(r, fronts)
	nctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.VersionNotices(nctx)
	}()
	return func() { cancel(); <-done }
}
