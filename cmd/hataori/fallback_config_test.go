package main

import (
	"context"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/instance"
)

func TestSupervisorFallbackStartupRefusesUnsupported(t *testing.T) {
	r, conversations := svRoot(t, true, func(cfg map[string]any) {
		cfg["agent"] = fake.Name
		cfg["adapters"].(map[string]any)[secondAgent] = fake.Config{Command: []string{os.Args[0], "fake"}}
		cfg["scopes"].([]map[string]any)[0]["supervisor"].(map[string]any)["fallback"] = map[string]any{"agent": secondAgent}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := daemon(ctx, r.root, &strings.Builder{})
	if err == nil || !strings.Contains(err.Error(), "scopes[0].supervisor.fallback") {
		t.Fatalf("daemon did not refuse unsupported fallback at startup: %v", err)
	}
	if entries, err := os.ReadDir(conversations); err != nil || len(entries) != 0 {
		t.Fatalf("startup refusal launched a supervisor: %v, %v", entries, err)
	}
}

func TestSupervisorFallbackConfinement(t *testing.T) {
	newAdapter := func(factory agent.Factory, settings string) agent.Adapter {
		t.Helper()
		a, err := factory([]byte(settings))
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	adapters := map[string]agent.Adapter{
		"unconfined": newAdapter(fake.New, `{"command":["fixture-never-executed"]}`),
		"confined":   newAdapter(fake.New, `{"command":["fixture-never-executed"],"confines":true}`),
		"cli":        newAdapter(claudecode.New, `{"command":"fixture-never-executed"}`),
		"catalog":    newAdapter(codex.New, `{"command":"fixture-never-executed"}`),
	}
	// This wrapper implements only the base Adapter contract.
	adapters["undeclared"] = struct{ agent.Adapter }{adapters["confined"]}
	c := &core.Core{Agent: "unconfined", Model: "main-model",
		Agents: map[string]core.AgentDefaults{"catalog": {Model: "gpt-6-astra"}}}
	for _, test := range []struct {
		name         string
		agent, model string
		effort       string
		admitted     bool
	}{
		{"not configured", "", "", "", true},
		{"configured without confinement", "unconfined", "", "", false},
		{"undeclared", "undeclared", "", "", false},
		{"unknown", "missing", "", "", false},
		{"confined fixture", "confined", "", "", true},
		{"model-independent confinement", "cli", "", "", true},
		{"verified adapter defaults", "catalog", "", "", runtime.GOOS == "linux"},
		{"unverified model", "catalog", "unknown-model", "", false},
		{"unverified effort", "catalog", "gpt-6-astra", "unknown-effort", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			scope := instance.Scope{Key: "s", Supervisor: &instance.Supervisor{}}
			if test.agent != "" {
				scope.Supervisor.Fallback = &instance.SupervisorFallback{Agent: test.agent, Model: test.model, Effort: test.effort}
			}
			err := checkSupervisorFallbacks([]instance.Scope{{}, scope}, adapters, c)
			if (err == nil) != test.admitted {
				t.Fatalf("admitted %v, want %v (error %v)", err == nil, test.admitted, err)
			}
			if err != nil && !strings.Contains(err.Error(), "scopes[1].supervisor.fallback") {
				t.Fatalf("error does not identify the choice: %v", err)
			}
		})
	}
}
