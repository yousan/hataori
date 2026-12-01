package core

import (
	"context"

	"github.com/yousan/hataori/internal/control"
)

func (a *api) memberSignInLink(ctx context.Context, way control.Way) (string, error) {
	authority, ok := a.c.Setup.(interface {
		AuthorizeMemberLink(context.Context, control.Caller, control.Way) (control.DashboardGrant, error)
	})
	if !ok || a.caller.DashboardGrant == nil {
		return "", a.refused("SignInLink", "", "the person may not sign in to the dashboard")
	}
	if way == "" {
		way = control.Way(a.caller.DashboardGrant.Route)
	}
	g, err := authority.AuthorizeMemberLink(ctx, a.caller, way)
	if err != nil {
		return "", control.ErrForbidden
	}
	if a.c.SignIn == nil {
		return "", ErrNoDashboard
	}
	mint, ok := a.c.SignIn.(interface {
		NewMemberLink(context.Context, control.DashboardGrant, control.Way) (string, error)
	})
	if !ok {
		return "", control.ErrNotSupported
	}
	return mint.NewMemberLink(ctx, g, way)
}
