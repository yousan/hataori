package core

import (
	"cmp"
	"slices"
	"strings"
)

// WorkerAgents returns the agent an ordinary thread of scope runs when its
// start names none, and every agent such a start may name instead: the
// configured adapters, sorted by name.
func (c *Core) WorkerAgents(scope string) (string, []string) {
	def := cmp.Or(c.Scopes[scope].Agent, c.Agent)
	if c.Agents == nil {
		if c.Agent == "" {
			return def, nil
		}
		return def, []string{c.Agent}
	}
	names := make([]string, 0, len(c.Agents))
	for name := range c.Agents {
		names = append(names, name)
	}
	slices.Sort(names)
	return def, names
}

// knownAgent reports whether a start may run agent: whether it is one of
// WorkerAgents.
func (c *Core) knownAgent(agent string) bool {
	if c.Agents == nil {
		return agent == c.Agent
	}
	_, ok := c.Agents[agent]
	return ok
}

// agentList is names for a message: "none" when there are none.
func agentList(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}
