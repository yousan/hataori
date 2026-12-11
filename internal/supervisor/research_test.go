package supervisor

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/runner"
)

func TestResearchCapabilityInstructionsRefreshWithWorkerAdapter(t *testing.T) {
	var log bytes.Buffer
	s, _ := layerSessions(t, &log)
	svThread(t, s.Core)
	s.Core.Agent = "blocked"
	s.Core.Agents = map[string]core.AgentDefaults{"blocked": {}, "supervisor-only": {}}
	s.Core.Scopes = map[string]core.Scope{"c1": {Agent: "blocked"}}
	s.Core.CanOmitProjectSettings = func(name string) bool { return name == "supported" }
	sv := s.Scopes["c1"]
	sv.Agent, sv.Autonomy = "supervisor-only", Act
	// A stale claim on the scope copy cannot override adapter metadata.
	sv.WorkerResearch = ResearchCapability{Agent: "supported", Supported: true}
	s.Scopes["c1"] = sv
	launch := runner.ConfinedLaunch{Session: 1, Thread: 1, Scope: "c1", StateDir: t.TempDir(), Dir: t.TempDir()}
	was, _ := s.Config("c1", "supervisor-only")
	first, err := s.Confine(context.Background(), launch)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`ordinary-worker adapter "blocked" cannot omit`, "not a missing repository", "existing worker evidence attributed to that worker", "bounded read-only check"} {
		if !strings.Contains(first.Instructions, want) {
			t.Fatalf("missing %q", want)
		}
	}
	if strings.Contains(first.Instructions, "; when a person needs the check, start a `research` thread for it") {
		t.Fatal("unsupported worker was advertised as the forge fallback")
	}
	// Another configured worker agent that can omit project settings is the
	// route a research start takes by naming it (#2196).
	s.Core.Agents["supported"] = core.AgentDefaults{}
	named, _ := s.Config("c1", "supervisor-only")
	if !slices.Contains(named.Changed(was), "the config's instructions") {
		t.Fatal("a newly configured research agent did not refresh instructions")
	}
	other, err := s.Confine(context.Background(), launch)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(other.Instructions, "supported can: a research start runs only when `start_thread`'s `agent` names one of these") ||
		!strings.Contains(other.Instructions, "; when a person needs the check, start a `research` thread for it") ||
		strings.Contains(other.Instructions, "Research starts are refused") {
		t.Fatalf("another research agent was not offered as the route:\n%s", other.Instructions)
	}
	s.Core.Scopes["c1"] = core.Scope{Agent: "supported"}
	now, _ := s.Config("c1", "supervisor-only")
	if !slices.Contains(now.Changed(named), "the config's instructions") {
		t.Fatal("worker selection did not refresh instructions")
	}
	second, err := s.Confine(context.Background(), launch)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(second.Instructions, `ordinary-worker adapter "supported" supports omitting`) || !strings.Contains(second.Instructions, "; when a person needs the check, start a `research` thread for it") {
		t.Fatal("supported worker was not offered as an available route")
	}
	// A changed adapter configuration is visible even if its name is unchanged.
	s.Core.CanOmitProjectSettings = func(string) bool { return false }
	changed, _ := s.Config("c1", "supervisor-only")
	if !slices.Contains(changed.Changed(now), "the config's instructions") {
		t.Fatal("capability change did not refresh instructions")
	}
}

func TestResearchToolInformationRequiresLoadedCapability(t *testing.T) {
	for _, tool := range tools {
		if tool.Name != ToolStart {
			continue
		}
		research := tool.InputSchema["properties"].(map[string]any)["research"].(map[string]any)["description"].(string)
		for _, want := range []string{"loaded configuration", "selected ordinary-worker adapter", "refused before a worker is created", "Confined supervisor support does not establish"} {
			if !strings.Contains(research, want) {
				t.Fatalf("research tool info lacks %q", want)
			}
		}
		return
	}
	t.Fatal("start tool missing")
}

// The config's layer lists the agents start_thread may name, and the
// scope's default among them (#2140).
func TestConfigLayerListsWorkerAgents(t *testing.T) {
	got := ConfigLayer(Scope{WorkerAgent: "codex", WorkerAgents: []string{"claude-code", "codex"}}, nil)
	want := "- worker agents: claude-code, codex. A thread you start runs codex unless `start_thread`'s `agent` names another of these;"
	if !strings.Contains(got, want) {
		t.Fatalf("the config's layer lacks %q:\n%s", want, got)
	}
	if got := ConfigLayer(Scope{}, nil); strings.Contains(got, "worker agents") {
		t.Fatalf("a scope without agents lists some:\n%s", got)
	}
}

// Without worker placement, the config's layer lists only the agents
// local's machines[].agents permits (#2195).
func TestConfigLayerWorkerAgentsFollowLocalAgents(t *testing.T) {
	var log bytes.Buffer
	s, _ := layerSessions(t, &log)
	svThread(t, s.Core)
	s.Core.Agent = "codex"
	s.Core.Agents = map[string]core.AgentDefaults{"codex": {}, "claude-code": {}}
	s.Core.LocalAgents = []string{"codex"}
	s.Core.Scopes = map[string]core.Scope{"c1": {}}
	sv := s.Scopes["c1"]
	sv.Agent, sv.Autonomy = "codex", Act
	s.Scopes["c1"] = sv
	launch := runner.ConfinedLaunch{Session: 1, Thread: 1, Scope: "c1", StateDir: t.TempDir(), Dir: t.TempDir()}
	got, err := s.Confine(context.Background(), launch)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Instructions, "- worker agents: codex. A thread you start runs codex unless") {
		t.Fatalf("the worker agents line is not codex alone:\n%s", got.Instructions)
	}
	if strings.Contains(got.Instructions, "claude-code") {
		t.Fatal("the instructions offer claude-code, which local's machines[].agents forbids")
	}
}

// A scope whose default agent cannot omit project settings while another
// worker agent can is told to name that agent for research, not that
// research is refused (#2196).
func TestConfigLayerOffersResearchOnAnotherWorkerAgent(t *testing.T) {
	repos := []Repo{{Address: "https://example.test/unserved/repo"}}
	base := Scope{Autonomy: Act, Repos: repos, WorkerAgent: "codex", WorkerAgents: []string{"claude-code", "codex"}}
	hint := "; when a person needs the check, start a `research` thread for it"

	sv := base
	sv.WorkerResearch = ResearchCapability{Agent: "codex", Agents: []string{"claude-code"}}
	got := ConfigLayer(sv, nil)
	for _, want := range []string{
		`ordinary-worker adapter "codex" cannot omit repository project settings and hooks, so a research start that names no agent is refused before creating a worker.`,
		"claude-code can: a research start runs only when `start_thread`'s `agent` names one of these.",
		hint,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("the config's layer lacks %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"Research starts are refused", "switch providers", "bounded read-only check"} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("the config's layer says %q:\n%s", unwanted, got)
		}
	}

	// With no worker agent able to omit project settings, the refusal stays.
	sv = base
	sv.WorkerResearch = ResearchCapability{Agent: "codex"}
	got = ConfigLayer(sv, nil)
	refusal := "- settings-free research: ordinary-worker adapter \"codex\" cannot omit repository project settings and hooks. Research starts are refused before creating a worker; this is an adapter capability limit, not a missing repository. Do not retry them or switch providers or weaken settings isolation.\n" +
		"If no configured forge can supply the check, use existing worker evidence attributed to that worker; when an independent check is needed, ask the operator for a bounded read-only check and attribute its result. Do not claim an independent verification without that evidence.\n"
	if !strings.Contains(got, refusal) {
		t.Fatalf("the refusal changed:\n%s", got)
	}
	if strings.Contains(got, hint) {
		t.Fatalf("an unsupported research route was offered:\n%s", got)
	}
}
