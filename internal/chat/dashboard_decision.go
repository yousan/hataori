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
		text := "The decision could not be confirmed. Only the current owner may privately decide an exact current request/version. Use request-review to inspect it; stale, superseded, denied or revoked actions cannot grant access."
		return f.dashboardAccessGuidance(ctx, c, f.dashboardDecisionLanguage(c, "dashboard.decision.unconfirmed", nil, text))
	}
	text := fmt.Sprintf("Dashboard request %s\nVersion: %s\nRequester: %q\nDistinct identity: %q\nScope: %q\nRoute: %s\nDecision: %s\n%s\nUse this bot's dashboard request-review, approve, deny or revoke action with the exact reference/version. The requester resumes privately for their own link; never forward yours.", s.Reference, s.Version, s.Requester, s.Identity, s.Scope, s.Route, s.State, s.Message)
	language, err := f.dashboardDecisionRecipientLanguage(c)
	if err != nil {
		return f.dashboardAccessGuidance(ctx, c, text)
	}
	// Every successful decision carries the backend's fixed durable-decision
	// explanation, so it is composed in the wrapper's language whatever the
	// outcome; the outcome itself stays opaque and nothing is read from the
	// backend's English text.
	explanation, err := renderAccessExplanation(language, accessExplanation{Base: accessExplanationDurable})
	if err != nil {
		return f.dashboardAccessGuidance(ctx, c, text)
	}
	text = dashboardDecisionRender(language, "dashboard.decision.status", map[string]string{
		"reference": s.Reference, "version": s.Version,
		"requesterQuoted": fmt.Sprintf("%q", s.Requester),
		"identityQuoted":  fmt.Sprintf("%q", s.Identity),
		"scopeQuoted":     fmt.Sprintf("%q", s.Scope),
		"route":           s.Route, "decision": dashboardDecisionStateLabel(language, s.State), "message": explanation,
	}, text)
	return f.dashboardAccessGuidance(ctx, c, text)
}
