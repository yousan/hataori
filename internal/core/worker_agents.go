package core

import (
	"cmp"
	"slices"
	"strings"
)

// WorkerAgents returns the agent an ordinary thread of scope runs when its
// start names none, and every agent such a start may name instead: the
// configured adapters that local's machines[].agents permits, sorted by
// name.
func (c *Core) WorkerAgents(scope string) (string, []string) {
	def := cmp.Or(c.Scopes[scope].Agent, c.Agent)
	var names []string
	if c.Agents == nil {
		if c.Agent != "" {
			names = []string{c.Agent}
		}
	} else {
		for name := range c.Agents {
			names = append(names, name)
		}
		slices.Sort(names)
	}
	return def, slices.DeleteFunc(names, c.localForbids)
}

// knownAgent reports whether the instance has an adapter for agent.
func (c *Core) knownAgent(agent string) bool {
	if c.Agents == nil {
		return agent == c.Agent
	}
	_, ok := c.Agents[agent]
	return ok
}

// localForbids reports whether local's machines[].agents forbids an
// ordinary thread running agent. Without worker placement every ordinary
// thread runs on local; with it, placement chooses among the machines that
// permit the agent.
func (c *Core) localForbids(agent string) bool {
	return c.Placement == nil && c.LocalAgents != nil && !slices.Contains(c.LocalAgents, agent)
}

// agentList is names for a message: "none" when there are none.
func agentList(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}
