package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

func textDashboardArgs(prompt string) ([]surface.Arg, bool) {
	words := strings.Fields(prompt)
	if len(words) == 0 || words[0] != dashboardCommand {
		return nil, false
	}
	if len(words) == 1 {
		return nil, true
	}
	args := []surface.Arg{{Name: "action", Value: words[1]}}
	if words[1] == "request" {
		if len(words) > 4 {
			return []surface.Arg{{Name: "action", Value: "invalid"}}, true
		}
		if len(words) > 2 {
			args = append(args, surface.Arg{Name: "scope", Value: words[2]})
		}
		if len(words) > 3 {
			args = append(args, surface.Arg{Name: "route", Value: words[3]})
		}
		return args, true
	}

	if words[1] == "plan" && len(words) == 3 {
		return append(args, surface.Arg{Name: "listen", Value: words[2]}), true
	}
	if len(words) > 2 {
		args = append(args, surface.Arg{Name: "reference", Value: words[2]})
	}
	if len(words) > 3 {
		args = append(args, surface.Arg{Name: "version", Value: words[3]})
	}
	if len(words) > 4 {
		args[0].Value = "invalid"
	}
	return args, true
}

func (f *FrontEnd) dashboardSetup(ctx context.Context, c surface.Command, action string) error {
	api := f.API(control.Caller{Webhook: c.Author.Kind == surface.Webhook, From: f.from(c.Author), May: control.OpSetup})
	r := control.DashboardSetupRequest{Action: action, Key: c.Conv.Channel + ":" + c.ID, Reference: argOf(c, "reference"), Version: argOf(c, "version"), Listen: argOf(c, "listen")}
	s, err := api.DashboardSetup(ctx, r)
	if errors.Is(err, control.ErrForbidden) {
		return f.answer(ctx, c, "Only the current owner may inspect or apply local dashboard setup.")
	}
	if errors.Is(err, control.ErrNotSupported) && action == "help" {
		return f.dashboardGuidance(ctx, c, dashboardSetupHelp(f))
	}
	if err != nil {
		// Never echo a source/service error into a public reply or log.
		return f.dashboardGuidance(ctx, c, "Dashboard setup was not applied: the request may be stale, cancelled, invalid or unavailable. Use this bot's dashboard status action to resume your latest private request, or plan a fresh loopback-only change.\n\n"+dashboardSetupHelp(f))
	}
	if action == "resume" && s.Ready {
		// Another current authorization and exact selected-listener observation
		// precedes minting. Transport/cleanup redelivery stays in dashboardLink.
		latest, e := api.DashboardSetup(ctx, control.DashboardSetupRequest{Action: "status", Reference: s.Reference})
		if e == nil && latest.Ready && latest.Version == s.Version {
			return f.sendDashboardLink(ctx, c, control.WayLocal)
		}
		s.Ready = false
		s.State = "not_ready"
		s.Message = "The selected local listener or current access changed. Resume again after the operator checks it."
	}
	text := s.Message
	if s.Reference != "" {
		text = fmt.Sprintf("Local dashboard setup %s\nState: %s\nListen: %s\nVersion: %s\n%s", s.Reference, s.State, s.Listen, s.Version, s.Message)
	}
	if action == "help" {
		text += "\n\n" + dashboardPrivateRouteHelp()
	}
	route := "this bot's dashboard command with action, reference and version options"
	if !f.Driver.Limits().Commands {
		route = f.Trigger + " dashboard <action> [reference] [version]"
	}
	text += "\nActions: help, plan, apply, status, resume, cancel. Use " + route + ". Status/resume without a reference finds your latest request. Local CLI: hataori dashboard-setup --root <instance-root> <action> [reference] [version]."
	return f.dashboardGuidance(ctx, c, text)
}
