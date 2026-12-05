package chat

import (
	"context"
	"fmt"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

func (f *FrontEnd) dashboardDecision(ctx context.Context, c surface.Command, action string) error {
	a := f.API(control.Caller{Webhook: c.Author.Kind == surface.Webhook, From: f.from(c.Author), May: control.OpDashboardDecision})
	s, e := a.DashboardSetup(ctx, control.DashboardSetupRequest{Action: action, Reference: argOf(c, "reference"), Version: argOf(c, "version"), Scope: argOf(c, "scope")})
	if e != nil {
		return f.dashboardAccessGuidance(ctx, c, "The decision could not be confirmed. Only the current owner may privately decide an exact current request/version. Use request-review to inspect it; stale, superseded, denied or revoked actions cannot grant access.")
	}
	text := fmt.Sprintf("Dashboard request %s\nVersion: %s\nRequester: %q\nDistinct identity: %q\nScope: %q\nRoute: %s\nDecision: %s\n%s\nUse this bot's dashboard request-review, approve, deny or revoke action with the exact reference/version. The requester resumes privately for their own link; never forward yours.", s.Reference, s.Version, s.Requester, s.Identity, s.Scope, s.Route, s.State, s.Message)
	return f.dashboardAccessGuidance(ctx, c, text)
}
