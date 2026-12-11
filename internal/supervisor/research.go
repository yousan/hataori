package supervisor

// ResearchCapability is trusted loaded adapter metadata, never permission
// from a user's files. Sessions derives it again at launch/config checks.
type ResearchCapability struct {
	Agent     string // the scope's default ordinary-worker adapter
	Supported bool   // whether Agent can omit project settings
	// Agents are the worker agents a research start may name: those that
	// can omit project settings (core's ResearchAgents).
	Agents []string
}

// Available reports whether some research start can run: on the default
// adapter, or on another worker agent the start names.
func (r ResearchCapability) Available() bool {
	return r.Supported || len(r.Agents) > 0
}

func (s *Sessions) researchScope(scope string, sv Scope) Scope {
	sv.WorkerResearch.Agent, sv.WorkerResearch.Supported = s.Core.ResearchCapability(scope)
	sv.WorkerResearch.Agents = s.Core.ResearchAgents(scope)
	sv.WorkerAgent, sv.WorkerAgents = s.Core.WorkerAgents(scope)
	return sv
}
