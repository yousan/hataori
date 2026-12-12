package chat

import (
	"errors"
	"strings"

	"github.com/yousan/hataori/internal/surface"
)

// agentIntent is what the arguments of /agent ask for: the status, or a
// switch to Agent with Model and Effort. An empty Model or Effort was not
// given and leaves the choice to the core's defaults. The values are the
// text given, never translated, trimmed or evaluated.
type agentIntent struct {
	Status bool
	Agent  string
	Model  string
	Effort string
}

// The names of /agent's arguments, in the order of the grammar
// `/agent <agent> [model] [effort]`.
const (
	agentArgAgent  = "agent"
	agentArgModel  = "model"
	agentArgEffort = "effort"
)

// The errors of decoding /agent's arguments. With any of them there is no
// intent: nothing is shown and nothing is switched.
var (
	errAgentArgUnknown  = errors.New("agent: unknown argument")
	errAgentArgRepeated = errors.New("agent: argument given twice")
	errAgentArgBlank    = errors.New("agent: argument given blank")
	errAgentArgNoAgent  = errors.New("agent: model or effort given without an agent")
	errAgentArgExtra    = errors.New("agent: more than agent, model and effort given")
)

// agentNamedArgs decodes /agent's named arguments, as a driver gives a slash
// command's options. Only agent, model and effort are known, each at most
// once and not blank; model and effort need an agent. None asks for the
// status.
func agentNamedArgs(args []surface.Arg) (agentIntent, error) {
	var in agentIntent
	seen := map[string]bool{}
	for _, a := range args {
		var field *string
		switch a.Name {
		case agentArgAgent:
			field = &in.Agent
		case agentArgModel:
			field = &in.Model
		case agentArgEffort:
			field = &in.Effort
		default:
			return agentIntent{}, errAgentArgUnknown
		}
		if seen[a.Name] {
			return agentIntent{}, errAgentArgRepeated
		}
		seen[a.Name] = true
		if strings.TrimSpace(a.Value) == "" {
			return agentIntent{}, errAgentArgBlank
		}
		*field = a.Value
	}
	return agentIntentOf(in)
}

// agentTextArgs decodes /agent's words after the command's name, as a text
// command gives them: agent, then model, then effort. None asks for the
// status.
func agentTextArgs(words []string) (agentIntent, error) {
	if len(words) > 3 {
		return agentIntent{}, errAgentArgExtra
	}
	names := []string{agentArgAgent, agentArgModel, agentArgEffort}
	args := make([]surface.Arg, len(words))
	for i, w := range words {
		args[i] = surface.Arg{Name: names[i], Value: w}
	}
	return agentNamedArgs(args)
}

// agentIntentOf completes the decoded values: none is the status, and a
// model or effort needs an agent.
func agentIntentOf(in agentIntent) (agentIntent, error) {
	if in.Agent == "" {
		if in.Model != "" || in.Effort != "" {
			return agentIntent{}, errAgentArgNoAgent
		}
		return agentIntent{Status: true}, nil
	}
	return in, nil
}
