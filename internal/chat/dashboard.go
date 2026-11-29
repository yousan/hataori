package chat

import (
	"context"
	"errors"
	"strings"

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
	api := f.API(control.Caller{From: f.from(c.Author), May: control.OpSignIn})
	link, err := api.SignInLink(ctx, f.SignInWay)
	switch {
	case errors.Is(err, control.ErrForbidden):
		return f.answer(ctx, c, "You may not sign in to this dashboard.")
	case errors.Is(err, control.ErrNoDashboard):
		return f.answer(ctx, c, "This hataori instance has no dashboard.")
	case err != nil:
		f.Log.Error("dashboard link: not made", "client", f.Name, "id", c.Author.ID, "err", err)
		return f.answer(ctx, c, "No link: an error, which is in the log.")
	}
	conv, err := f.Driver.OpenDirect(ctx, c.Author.ID)
	if err == nil {
		_, err = f.Driver.Post(ctx, conv, "", surface.Message{Text: "Your dashboard sign-in link. It works once, and only for a short while:\n" + link})
	}
	if err != nil {
		// The service's error may repeat what was posted: the link is
		// taken out of it before it is logged.
		f.Log.Warn("dashboard link: not sent", "client", f.Name, "id", c.Author.ID, "err", redact(err.Error(), link))
		return f.answer(ctx, c, "No link: a direct message could not be sent to you.")
	}
	f.Log.Info("dashboard link sent", "client", f.Name, "id", c.Author.ID)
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

// redact takes link, and the token in its fragment, out of s.
func redact(s, link string) string {
	if link == "" {
		return s
	}
	s = strings.ReplaceAll(s, link, "<link>")
	if _, token, ok := strings.Cut(link, "#t="); ok && token != "" {
		s = strings.ReplaceAll(s, token, "<token>")
	}
	return s
}
