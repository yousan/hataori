package core

import (
	"context"

	"github.com/yousan/hataori/internal/control"
)

// HostStatus is supplied only by a daemon-bound client wrapper.
func (a *api) HostStatus(context.Context) (control.HostStatus, error) {
	return control.HostStatus{}, control.ErrNotSupported
}
