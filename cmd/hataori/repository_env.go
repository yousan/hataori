package main

import (
	"fmt"
	"maps"
	"slices"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/instance"
)

// Check before opening a store, probes or listeners. Every configured
// adapter may run a thread on any configured repository.
func checkRepositoryEnvironment(cfg *instance.Config, adapters map[string]agent.Adapter) error {
	for i, repo := range cfg.Repositories {
		for _, name := range slices.Sorted(maps.Keys(repo.Env)) {
			for _, adapter := range slices.Sorted(maps.Keys(adapters)) {
				if err := agent.CheckRepositoryVariable(adapters[adapter], name); err != nil {
					return fmt.Errorf("config: key repositories[%d].env[%q]: %s: %w", i, name, adapter, err)
				}
			}
		}
	}
	return nil
}
