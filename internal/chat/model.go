package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

const modelCommand = "model"

func modelCommandSpec() surface.CommandSpec {
	return surface.CommandSpec{Name: modelCommand, Description: "Read or change model preferences for an explicit target", Private: true,
		Args: []surface.ArgSpec{
			{Name: "target", Description: "scope; thread and supervisor controls are not available yet", Required: true},
			{Name: "action", Description: "read, set, or clear; read when omitted"},
			{Name: "scope", Description: "A served scope; may be omitted in a channel with one scope"},
			{Name: "model", Description: "Exact model to store; omitted retains the field"},
			{Name: "effort", Description: "Exact effort to store; omitted retains the field"},
			{Name: "field", Description: "For clear: model, effort, or both"},
			{Name: "version", Description: "Exact version from the last read; required for set/clear"},
		}}
}

// textModelArgs consumes even malformed model commands. They must not fall
// through to an agent prompt or implicitly start a thread.
func textModelArgs(text string) ([]surface.Arg, bool) {
	words := strings.Fields(text)
	if len(words) == 0 || words[0] != modelCommand {
		return nil, false
	}
	var args []surface.Arg
	for _, word := range words[1:] {
		name, value, ok := strings.Cut(word, ":")
		if !ok {
			return []surface.Arg{{Name: "invalid"}}, true
		}
		args = append(args, surface.Arg{Name: name, Value: value})
	}
	return args, true
}

func (f *FrontEnd) modelPreferences(ctx context.Context, command surface.Command) error {
	// Author kind is authenticated by the surface. A webhook ID that happens
	// to equal a person's ID is not a human identity or a model-control grant.
	if command.Author.Kind != surface.Person {
		return nil
	}
	values := map[string]string{}
	for _, arg := range command.Args {
		switch arg.Name {
		case "target", "action", "scope", "model", "effort", "field", "version":
		default:
			return f.modelReply(ctx, command, "Invalid model command. Use target:scope action:read first.")
		}
		if _, duplicate := values[arg.Name]; duplicate || arg.Value == "" {
			return f.modelReply(ctx, command, "Invalid or duplicate model argument. Use an explicit clear action to reset a field.")
		}
		values[arg.Name] = arg.Value
	}
	// One dispatcher owns target syntax. Future target owners add handlers
	// here; an absent handler never reaches Start, Send or a native command.
	if values["target"] != "scope" {
		return f.modelReply(ctx, command, "This model target is not supported. Only explicit target:scope is available here.")
	}
	scopes := f.scopesIn(command.Conv.Channel)
	scope := values["scope"]
	if scope == "" && len(scopes) == 1 {
		scope = scopes[0]
	}
	if scope == "" {
		return f.modelReply(ctx, command, "Specify one scope served by this channel.")
	}
	bound := f.API(control.Caller{From: f.from(command.Author), Scopes: scopes, May: control.OpRead | control.OpModelControl})
	api, supported := bound.(control.ModelPreferences)
	if !supported {
		return f.modelReply(ctx, command, "Model preferences are not supported by this server.")
	}
	target := control.ModelTarget{Kind: control.ModelOrdinaryDefault, Scope: scope}
	var view control.ModelPreferenceView
	var err error
	switch values["action"] {
	case "", "read":
		if values["model"] != "" || values["effort"] != "" || values["field"] != "" || values["version"] != "" {
			return f.modelReply(ctx, command, "A read accepts no update fields. Specify action:set or action:clear for an explicit change.")
		}
		view, err = api.ModelPreferences(ctx, target)
	case "set", "clear":
		if command.ID == "" {
			return f.modelReply(ctx, command, "This command has no repeat-safe identity; nothing was changed.")
		}
		data, _ := json.Marshal([]string{f.Name, command.Conv.Channel, command.ID})
		sum := sha256.Sum256(data)
		r := control.ModelPreferenceChange{Target: target, Version: values["version"], Key: "chat-model:" + hex.EncodeToString(sum[:])}
		if values["action"] == "set" {
			if values["field"] != "" {
				return f.modelReply(ctx, command, "The field argument is for action:clear only.")
			}
			if value, ok := values["model"]; ok {
				r.Model = &value
			}
			if value, ok := values["effort"]; ok {
				r.Effort = &value
			}
		} else {
			if values["model"] != "" || values["effort"] != "" {
				return f.modelReply(ctx, command, "A clear uses field:model, field:effort, or field:both, with no replacement values.")
			}
			empty := ""
			switch values["field"] {
			case "model":
				r.Model = &empty
			case "effort":
				r.Effort = &empty
			case "both":
				r.Model, r.Effort = &empty, &empty
			default:
				return f.modelReply(ctx, command, "Choose field:model, field:effort, or field:both for the explicit clear.")
			}
		}
		view, err = api.SetModelPreferences(ctx, r)
	default:
		return f.modelReply(ctx, command, "Unknown model action. Use read, set, or clear.")
	}
	if err != nil {
		message := "Model preferences could not be confirmed. Read them again before retrying."
		switch {
		case errors.Is(err, control.ErrForbidden):
			message = "You may not perform this model preference operation."
		case errors.Is(err, control.ErrNotSupported):
			message = "Model preferences are not supported by this server."
		case errors.Is(err, control.ErrModelPreferenceConflict):
			message = "Model preferences changed. Read the current version and explicitly retry."
		case errors.Is(err, control.ErrModelPreferenceInvalid):
			message = "Invalid model update. Read first, then provide the version and at least one explicit field."
		case errors.Is(err, control.ErrModelSelectionUnknown):
			message = "The adapter cannot verify this selection. No preference was changed."
		case errors.Is(err, control.ErrModelSelectionUnsupported):
			message = "The adapter does not support this selection. No preference was changed."
		}
		return f.modelReply(ctx, command, message)
	}
	label := "Current preferences"
	if values["action"] == "set" || values["action"] == "clear" {
		label = "Committed receipt for this command; read again for current state"
	}
	return f.modelReply(ctx, command, fmt.Sprintf("%s\nScope: %q; agent: %q\nModel: stored=%q configured=%q requested=%q source=%q stale=%t\nEffort: stored=%q configured=%q requested=%q source=%q\nResolved next start: model=%q effort=%q\nCompatibility: %s (%s)\nApplicability: %s\nVersion: %s",
		label, view.Target.Scope, view.Agent, view.Model.Stored, view.Model.Configured, view.Model.Requested, view.Model.Source, view.Model.Stale,
		view.Effort.Stored, view.Effort.Configured, view.Effort.Requested, view.Effort.Source, view.ResolvedModel, view.ResolvedEffort, view.Compatibility, view.Reason, view.Applicability, view.Version))
}

// Model readback is sent directly to the authenticated person, never into a
// shared conversation. Delivery errors cannot disclose target or model data.
func (f *FrontEnd) modelReply(ctx context.Context, command surface.Command, text string) error {
	conv, err := f.Driver.OpenDirect(ctx, command.Author.ID)
	if err == nil {
		_, err = f.Driver.Post(ctx, conv, "", surface.Message{Text: text})
	}
	if err != nil {
		return f.answer(ctx, command, "The model response could not be delivered privately. Allow direct messages and read the current preferences again.")
	}
	return f.answer(ctx, command, "The model response was sent privately.")
}
