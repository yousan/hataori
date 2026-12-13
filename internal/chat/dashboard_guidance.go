package chat

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"

	"github.com/yousan/hataori/internal/surface"
)

func dashboardSetupHelp(f *FrontEnd) string {
	// Surfaces may add their own configured prefix to the displayed name.
	// Refer to this bot rather than inventing an unqualified slash command.
	help, again := "this bot's dashboard command with action set to help", "this bot's dashboard command"
	if !f.Driver.Limits().Commands {
		help, again = f.Trigger+" dashboard help", f.Trigger+" dashboard"
	}
	return "For local-only setup, ask the instance operator to add or merge \"dashboard\": {\"listen\": \"127.0.0.1:7466\"} in this instance's config/hataori.json, preserving any existing dashboard.web settings, then apply the configuration and restart the instance. " +
		"This request changes no configuration and starts no listener. On the instance host, hataori signin --root <instance-root> checks the local listener; hataori signin --web --root <instance-root> keeps an explicitly configured web selection. " +
		"For setup help from chat, use " + help + ". After setup, use " + again + " again to check the selected listener and request a personal link. This does not verify access from another device.\n\n" + dashboardPrivateRouteHelp()
}

func dashboardPrivateRouteHelp() string {
	return "This instance machine: open an instance localhost URL on the machine running hataori. localhost refers to the device where the browser runs.\n" +
		"Another computer: with hataori and SSH available, run hataori connect <instance-ssh-host> --root <instance-root> there, using the root path on the instance machine, or ask the operator about SSH forwarding. An SSH-forwarded localhost URL works on the client computer running the SSH forward; keep that connection open. It is not a phone URL.\n" +
		"Phone: ask the operator about a private VPN or an internal HTTPS dashboard address configured for this instance and reachable from the phone. This does not require phone SSH or a particular VPN product.\n" +
		"This help does not verify remote reachability, grant access or configure a route; it starts no listener or proxy. Keep the route private. Never forward someone else's personal sign-in link."
}

// dashboardSetupHelpIn is dashboardSetupHelp in language, for the
// requester's direct conversation. A language the catalog cannot render
// falls back to the English reference.
func (f *FrontEnd) dashboardSetupHelpIn(language string) string {
	text, err := renderDashboardSetupHelp(language, f.Driver.Limits().Commands, f.Trigger)
	if err != nil {
		return dashboardSetupHelp(f)
	}
	return text
}

// dashboardPrivateRouteHelpIn is dashboardPrivateRouteHelp in language, with
// the same English fallback.
func dashboardPrivateRouteHelpIn(language string) string {
	text, err := renderDashboardPrivateRouteHelp(language)
	if err != nil {
		return dashboardPrivateRouteHelp()
	}
	return text
}

// dashboardLinkTextFor is dashboardLinkText in language. It refuses the same
// links; a language the catalog cannot render falls back to the English.
func (f *FrontEnd) dashboardLinkTextFor(language, link string) (string, bool) {
	text, err := dashboardLinkTextIn(language, link, f.SignInHost)
	if errors.Is(err, errUnusableDashboardLink) {
		return "", false
	}
	if err != nil {
		return f.dashboardLinkText(link)
	}
	return text, true
}

// Guidance contains no private host, scope or URL. Deliver it privately on
// every surface; a rejected DM leaves only a generic command/public hint.
func (f *FrontEnd) dashboardGuidance(ctx context.Context, c surface.Command, text string) error {
	conv, err := f.Driver.OpenDirect(ctx, c.Author.ID)
	if err == nil {
		_, err = f.Driver.Post(ctx, conv, "", surface.Message{Text: text})
	}
	if err != nil {
		f.Log.Warn("dashboard help: not sent", "client", f.Name, "id", c.Author.ID, "refused", errors.Is(err, surface.ErrRefused))
		return f.answer(ctx, c, "Dashboard help could not be delivered privately. Allow direct messages and try the dashboard command again.")
	}
	return f.dashboardDelivered(ctx, c)
}

func (f *FrontEnd) dashboardLinkText(link string) (string, bool) {
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", false
	}
	text := "Your personal dashboard sign-in link. It works once, and only for a short while.\n"
	host := u.Hostname()
	ip := net.ParseIP(host)
	if strings.EqualFold(host, "localhost") || (ip != nil && ip.IsLoopback()) {
		label := f.SignInHost
		if !validDashboardHost(label) {
			text += "The instance host name is unavailable. Open this URL on the machine running this hataori instance. "
		} else {
			text += "Open this URL on the instance host " + label + ", where this hataori instance is running. "
		}
		text += "localhost on another computer or phone refers to that device, not this instance.\n"
	} else {
		text += "This keeps the selected web listener. Its remote reachability is not verified by this command.\n"
	}
	return text + link, true
}

func validDashboardHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	for _, c := range host {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '_') {
			return false
		}
	}
	return true
}
