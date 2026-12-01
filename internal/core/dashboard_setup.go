package core

import (
	"context"

	"github.com/yousan/hataori/internal/control"
)

// DashboardSetup is supplied by the instance. Its authorization reads current
// configuration too, so an old daemon caller cannot apply after an owner change.
type DashboardSetup interface {
	Authorize(context.Context, control.Caller) error
	Handle(context.Context, control.Caller, control.DashboardSetupRequest) (control.DashboardSetupStatus, error)
}

func (a *api) DashboardSetup(ctx context.Context, r control.DashboardSetupRequest) (control.DashboardSetupStatus, error) {
	if control.DashboardDecisionAction(r.Action) {
		if err := a.check(control.OpDashboardDecision, "DashboardSetup", ""); err != nil {
			return control.DashboardSetupStatus{}, err
		}
		if a.c.People == nil || a.caller.Principal == "" || string(a.caller.Principal) != a.c.People.Owner() {
			return control.DashboardSetupStatus{}, a.refused("DashboardSetup", "", "only the current owner may decide a dashboard request")
		}
		if a.c.Setup == nil {
			return control.DashboardSetupStatus{}, control.ErrNotSupported
		}
		return a.c.Setup.Handle(ctx, a.caller, r)
	}
	if control.DashboardAccessAction(r.Action) {
		if err := a.check(control.OpDashboardRequest, "DashboardSetup", ""); err != nil {
			return control.DashboardSetupStatus{}, err
		}
		if a.c.Setup == nil {
			return control.DashboardSetupStatus{}, control.ErrNotSupported
		}
		return a.c.Setup.Handle(ctx, a.caller, r)
	}
	if err := a.check(control.OpSetup, "DashboardSetup", ""); err != nil {
		return control.DashboardSetupStatus{}, err
	}
	if a.c.People == nil || a.caller.Principal == "" || string(a.caller.Principal) != a.c.People.Owner() {
		return control.DashboardSetupStatus{}, a.refused("DashboardSetup", "", "only the current owner may set up the dashboard")
	}
	if a.c.Setup == nil {
		return control.DashboardSetupStatus{}, control.ErrNotSupported
	}
	return a.c.Setup.Handle(ctx, a.caller, r)
}
