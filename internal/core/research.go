package core

import "cmp"

// ResearchCapability describes the configured ordinary worker adapter, not
// the supervisor's separately selected confined adapter. Unknown support is
// false. The runner must still check the actual launch's attestation.
func (c *Core) ResearchCapability(scope string) (string, bool) {
	name := cmp.Or(c.Scopes[scope].Agent, c.Agent)
	_, known := c.Agents[name]
	if c.Agents == nil {
		known = name != "" && name == c.Agent
	}
	return name, known && c.CanOmitProjectSettings != nil && c.CanOmitProjectSettings(name)
}

// ResearchAgents returns the agents a research start in scope may name:
// those of WorkerAgents that can omit project settings, sorted by name. A
// research start is checked against the agent it chooses (Start), so these
// work even when the scope's default does not.
func (c *Core) ResearchAgents(scope string) []string {
	if c.CanOmitProjectSettings == nil {
		return nil
	}
	_, agents := c.WorkerAgents(scope)
	var names []string
	for _, name := range agents {
		if c.CanOmitProjectSettings(name) {
			names = append(names, name)
		}
	}
	return names
}
