package main

import (
	"context"
	"errors"

	"github.com/yousan/hataori/internal/chat"
)

// tellOwner tells the owner text in each front end's direct conversation,
// once for key: a front end that told it before, also before a restart,
// posts nothing.
func tellOwner(fronts []*chat.FrontEnd) func(ctx context.Context, key, text string) error {
	return func(ctx context.Context, key, text string) error {
		var errs []error
		for _, fe := range fronts {
			errs = append(errs, fe.TellOwner(ctx, key, text))
		}
		return errors.Join(errs...)
	}
}
