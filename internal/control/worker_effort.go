package control

import (
	"context"
	"errors"
)

var (
	ErrPreferenceConflict = errors.New("preference changed; read it again")
	ErrPreferenceInvalid  = errors.New("invalid preference")
)

// WorkerEffortPreferences is an optional, in-process owner dashboard capability.
// It configures only the default effort of future ordinary starts in a scope.
type WorkerEffortPreferences interface {
	WorkerEffort(context.Context, string) (WorkerEffort, error)
	SetWorkerEffort(context.Context, string, string, string) (WorkerEffort, error)
}

type WorkerEffort struct {
	Scope      string `json:"scope"`
	Agent      string `json:"agent"`
	Effort     string `json:"effort"`
	Configured string `json:"configured"`
	Effective  string `json:"effective"`
	Version    string `json:"version"`
}
