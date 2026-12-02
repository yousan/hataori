package main

import (
	"context"
	"errors"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/runner"
)

func configureVersionNotices(r *runner.Runner, fronts []*chat.FrontEnd) {
	r.TellOwner = func(ctx context.Context, key, text string) error {
		var errs []error
		for _, fe := range fronts {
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
