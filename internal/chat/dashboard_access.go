package chat

import (
	"context"
	"errors"
	"fmt"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

func (f *FrontEnd) dashboardAccess(ctx context.Context, c surface.Command, action string) error {
	r := control.DashboardSetupRequest{Action: action, Key: c.Conv.Channel + ":" + c.ID, Reference: argOf(c, "reference"), Scope: argOf(c, "scope"), Route: argOf(c, "route")}
	if r.Scope == "" && (action == "request" || r.Reference == "") {
		r.Scope = c.Conv.Channel
	}
	api := f.API(control.Caller{Webhook: c.Author.Kind == surface.Webhook, From: f.from(c.Author), Scopes: f.scopesIn(c.Conv.Channel), May: control.OpDashboardRequest})
	s, e := api.DashboardSetup(ctx, r)
	if errors.Is(e, control.ErrForbidden) {
		return f.dashboardAccessGuidance(ctx, c, "Only a named person already allowed in the requested scope may inspect their own pending request. A reference grants no permission. No dashboard access was granted.")
	}
	if e != nil {
		return f.dashboardAccessGuidance(ctx, c, "Dashboard request status could not be confirmed. Use this bot's request-status action to recover your latest authenticated request; do not forward another person's link.")
	}
	if action == "request-resume" && s.Granted && s.Ready && s.Grant != nil {
		return f.sendDashboardLinkWithGrant(ctx, c, control.Way(s.Route), s.Grant)
	}
	text := s.Message
	if s.Reference != "" {
		text = fmt.Sprintf("Dashboard access request %s\nScope: %q\nRoute: %s\nVersion: %s\nState: %s\nApproval: %t\nSelected listener observed ready: %t\nOwner notification: %s\nLast delivery outcome: %s\nAttempts: %d\n%s", s.Reference, s.Scope, s.Route, s.Version, s.State, s.Granted, s.Ready, s.Notification, s.NotificationOutcome, s.Attempts, s.Message)
	}
	if s.RetryAt != 0 {
		text += fmt.Sprintf("\nretry_at: %d (Unix seconds)", s.RetryAt)
	}
	route := "this bot's dashboard command with action request-status or request-resume"
	if !f.Driver.Limits().Commands {
		route = f.Trigger + " dashboard request-status [reference] or " + f.Trigger + " dashboard request-resume [reference]"
	}
	text += "\nUse " + route + ". Without a reference, these recover your latest request in the current authenticated scope. Status sends no owner notice; resume can retry only a confirmed non-delivery within finite limits."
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
	recovery := "request-status or request-resume"
	if control.DashboardDecisionAction(argOf(c, "action")) {
		recovery = "request-review with the exact reference/version you retained privately"
	}
	hint := "Dashboard response could not be delivered privately. This delivery failure does not confirm the current access decision. Allow direct messages and use this bot's dashboard " + recovery + " command to check the current private state."
	if c.Reply != nil {
		return f.answer(ctx, c, hint)
	}
	return f.notice(ctx, c.Conv, "dashboard-access-hint:"+c.ID, 0, surface.Message{Text: hint})
}
