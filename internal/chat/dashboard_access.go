package chat

import (
	"context"
	"errors"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

func (f *FrontEnd) dashboardAccess(ctx context.Context, c surface.Command, action string) error {
	recipient, _ := f.People.Resolve(f.from(c.Author))
	t := newDashboardAccessText(f.MessageLanguage(recipient))
	if t.err != nil {
		return t.err
	}
	r := control.DashboardSetupRequest{Action: action, Key: c.Conv.Channel + ":" + c.ID, Reference: argOf(c, "reference"), Scope: argOf(c, "scope"), Route: argOf(c, "route")}
	if r.Scope == "" && (action == "request" || r.Reference == "") {
		r.Scope = c.Conv.Channel
	}
	api := f.API(control.Caller{Webhook: c.Author.Kind == surface.Webhook, From: f.from(c.Author), Scopes: f.scopesIn(c.Conv.Channel), May: control.OpDashboardRequest})
	s, e := api.DashboardSetup(ctx, r)
	if errors.Is(e, control.ErrForbidden) {
		text := t.render("dashboard.access.forbidden")
		if t.err != nil {
			return t.err
		}
		return f.dashboardAccessGuidance(ctx, c, text)
	}
	if e != nil {
		text := t.render("dashboard.access.unconfirmed")
		if t.err != nil {
			return t.err
		}
		return f.dashboardAccessGuidance(ctx, c, text)
	}
	if action == "request-resume" && s.Granted && s.Ready && s.Grant != nil {
		return f.sendDashboardLinkWithGrant(ctx, c, control.Way(s.Route), s.Grant)
	}
	text := t.status(s, f.Driver.Limits().Commands, f.Trigger)
	if t.err != nil {
		return t.err
	}
	return f.dashboardAccessGuidance(ctx, c, text)
}

// Reuse successful private completion receipts. A failed requester DM leaves
// durable pending state and only a fixed generic hint in a public conversation.
func (f *FrontEnd) dashboardAccessGuidance(ctx context.Context, c surface.Command, text string) error {
	conv, e := f.Driver.OpenDirect(ctx, c.Author.ID)
	if e == nil {
		_, e = f.Driver.Post(ctx, conv, "", surface.Message{Text: text})
	}
	if e == nil {
		return f.dashboardDelivered(ctx, c)
	}
	f.Log.Warn("dashboard request: private status not sent", "client", f.Name, "refused", errors.Is(e, surface.ErrRefused))
	return f.dashboardAccessFailureHint(ctx, c)
}
func (f *FrontEnd) dashboardAccessFailureHint(ctx context.Context, c surface.Command) error {
	t := newDashboardAccessText(f.ScopeLanguage(c.Conv.Channel))
	recoveryID := "dashboard.access.recovery"
	if control.DashboardDecisionAction(argOf(c, "action")) {
		recoveryID = "dashboard.access.owner_recovery"
	}
	hint := t.render("dashboard.access.dm_failed", "recovery", t.render(recoveryID))
	if t.err != nil {
		return t.err
	}
	if c.Reply != nil {
		return f.answer(ctx, c, hint)
	}
	return f.notice(ctx, c.Conv, "dashboard-access-hint:"+c.ID, 0, surface.Message{Text: hint})
}
