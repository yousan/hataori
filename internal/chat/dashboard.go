package chat

import (
	"context"
	"errors"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

// dashboardCommand asks for a dashboard sign-in link (design, sections 7.2
// and 10): `/dashboard`, or `<trigger> dashboard` on a surface without
// commands. Who may get one is the core's to decide (SignInLink); the front
// end checks nothing of its own.
const dashboardCommand = "dashboard"

// dashboardLink makes a sign-in link for the author of c and sends it to
// them in a direct conversation. The link is posted at once, as the login
// relay's is (section 4.7): never through the outbox, never logged, never
// in the conversation c was used in. A command response is dismissed on
// success; failures answer privately where the driver supports it. Each
// command makes one link however often it is delivered.
func (f *FrontEnd) dashboardLink(ctx context.Context, c surface.Command) error {
	first, err := f.once(ctx, c.Conv.Channel, "dashboard:"+c.ID, true)
	if err != nil {
		return err
	}
	if !first {
		var delivered int
		if err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM chat_notices WHERE client = ? AND channel = ? AND message = ?`,
			f.Name, c.Conv.Channel, "dashboard-delivered:"+c.ID).Scan(&delivered); err != nil {
			return err
		}
		if delivered > 0 {
			return f.finishDashboard(ctx, c)
		}
		return nil
	}
	if action := argOf(c, "action"); action != "" {
		if control.DashboardDecisionAction(action) {
			return f.dashboardDecision(ctx, c, action)
		}
		if control.DashboardAccessAction(action) {
			return f.dashboardAccess(ctx, c, action)
		}
		return f.dashboardSetup(ctx, c, action)
	}
	return f.sendDashboardLink(ctx, c, f.SignInWay)
}

func (f *FrontEnd) sendDashboardLink(ctx context.Context, c surface.Command, way control.Way) error {
	return f.sendDashboardLinkWithGrant(ctx, c, way, nil)
}
func (f *FrontEnd) sendDashboardLinkWithGrant(ctx context.Context, c surface.Command, way control.Way, g *control.DashboardGrant) error {
	api := f.API(control.Caller{Webhook: c.Author.Kind == surface.Webhook, From: f.from(c.Author), May: control.OpSignIn, Scopes: f.scopesIn(c.Conv.Channel), DashboardGrant: g})
	link, err := api.SignInLink(ctx, way)
	// Help and the link go only to the requester's direct conversation.
	language := f.dashboardSetupPrivateLanguage(c)
	if g != nil && err != nil {
		return f.dashboardAccessGuidance(ctx, c, f.dashboardLinkPrivate(c, linkApprovalUnavailable, ""))
	}
	switch {
	case errors.Is(err, control.ErrForbidden):
		if c.Reply == nil {
			return f.dashboardAccessGuidance(ctx, c, f.dashboardLinkPrivate(c, linkRequestAccess, ""))
		}
		return f.answer(ctx, c, f.dashboardLinkPublic(c, linkForbidden))
	case errors.Is(err, control.ErrNoDashboard):
		return f.dashboardGuidance(ctx, c, f.dashboardLinkPrivate(c, linkNoDashboard, f.dashboardSetupHelpIn(language)))
	case err != nil:
		f.Log.Error("dashboard link: not made", "client", f.Name, "id", c.Author.ID)
		return f.dashboardGuidance(ctx, c, f.dashboardLinkPrivate(c, linkListenerUnavailable, f.dashboardSetupHelpIn(language)))
	}
	text, ok := f.dashboardLinkTextFor(language, link)
	if !ok {
		return f.dashboardGuidance(ctx, c, f.dashboardLinkPrivate(c, linkInvalidURL, f.dashboardSetupHelpIn(language)))
	}
	conv, err := f.Driver.OpenDirect(ctx, c.Author.ID)
	if err == nil {
		_, err = f.Driver.Post(ctx, conv, "", surface.Message{Text: text})
	}
	if err != nil {
		// A service may echo the private link and host label in its error.
		f.Log.Warn("dashboard link: not sent", "client", f.Name, "id", c.Author.ID, "refused", errors.Is(err, surface.ErrRefused))
		if g != nil {
			return f.dashboardAccessFailureHint(ctx, c)
		}
		return f.answer(ctx, c, f.dashboardLinkPublic(c, linkDMFailed))
	}
	f.Log.Info("dashboard link sent", "client", f.Name, "id", c.Author.ID)
	return f.dashboardDelivered(ctx, c)
}

func (f *FrontEnd) dashboardDelivered(ctx context.Context, c surface.Command) error {
	// Only a receipt is durable: no link or service response credential.
	_, receiptErr := f.once(ctx, c.Conv.Channel, "dashboard-delivered:"+c.ID, true)
	return errors.Join(receiptErr, f.finishDashboard(ctx, c))
}

func (f *FrontEnd) finishDashboard(ctx context.Context, c surface.Command) error {
	if d, ok := f.Driver.(surface.CommandFinisher); ok && c.Reply != nil {
		return d.FinishCommand(ctx, *c.Reply)
	}
	return nil
}
