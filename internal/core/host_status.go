package core

import (
	"context"
	"fmt"

	"github.com/yousan/hataori/internal/control"
)

// HostStatus is supplied only by a daemon-bound client wrapper.
func (a *api) HostStatus(context.Context) (control.HostStatus, error) {
	if a.c.Log != nil {
		a.c.Log.Warn("control call refused", "op", "HostStatus", "principal", string(a.caller.Principal), "from", a.caller.From,
			"reason", "only a supervisor's connection reads host status")
	}
	return control.HostStatus{}, fmt.Errorf("core: HostStatus: only a supervisor's connection reads host status: %w", control.ErrNotSupported)
}
