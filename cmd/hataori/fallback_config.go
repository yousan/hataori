package main

import (
	"cmp"
	"fmt"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/supervisor"
)

// checkSupervisorFallbacks validates choices after the adapter factories and
// model defaults have been loaded, before any supervisor is started.
func checkSupervisorFallbacks(scopes []instance.Scope, adapters map[string]agent.Adapter, c *core.Core) error {
	for i, scope := range scopes {
		if scope.Supervisor == nil || scope.Supervisor.Fallback == nil {
			continue
		}
		f := scope.Supervisor.Fallback
		model, effort := c.ModelOf(scope.Key, f.Agent, f.Model, cmp.Or(f.Effort, supervisor.DefaultEffort))
		if err := agent.CheckConfined(adapters[f.Agent], model, effort); err != nil {
			return fmt.Errorf("config: scopes[%d].supervisor.fallback: agent %q: %w", i, f.Agent, err)
		}
	}
	return nil
}
