package chat

import (
	"context"
	"errors"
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
		return f.answer(ctx, c, renderDashboardSetup(f.dashboardSetupPublicLanguage(c), setupForbidden, nil))
	}
	language := f.dashboardSetupPrivateLanguage(c)
	if errors.Is(err, control.ErrNotSupported) && action == "help" {
		return f.dashboardGuidance(ctx, c, f.dashboardSetupHelpIn(language))
	}
	if err != nil {
		// Never echo a source/service error into a public reply or log.
		return f.dashboardGuidance(ctx, c, renderDashboardSetup(language, setupFailed, map[string]string{"help": f.dashboardSetupHelpIn(language)}))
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
		s.Message = renderDashboardSetup(language, setupChanged, nil)
	}
	message := localDashboardSetupMessage(s.State, s.Message, language)
	text := message
	if s.Reference != "" {
		text = renderDashboardSetup(language, setupStatus, map[string]string{
			"reference": s.Reference, "state": localDashboardSetupState(s.State, language), "listen": s.Listen, "version": s.Version, "message": message})
	}
	if action == "help" {
		text += "\n\n" + dashboardPrivateRouteHelpIn(language)
	}
	route := renderDashboardSetup(language, setupCommandRoute, nil)
	if !f.Driver.Limits().Commands {
		route = renderDashboardSetup(language, setupTextRoute, map[string]string{"trigger": f.Trigger})
	}
	text += renderDashboardSetup(language, setupActions, map[string]string{"route": route})
	return f.dashboardGuidance(ctx, c, text)
}
