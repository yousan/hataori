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
