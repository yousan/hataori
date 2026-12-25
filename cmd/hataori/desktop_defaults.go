package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/desktopsetup"
	"github.com/yousan/hataori/internal/desktopstate"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/version"
)

func desktopLocalConfig() ([]byte, error) {
	return json.Marshal(map[string]any{
		"owner": "local", "people": []any{map[string]any{"name": "local", "ids": []string{}}},
		"trigger": "!hataori", "idle": "30m", "holder": instance.HolderHost,
		"login_relay": false, "host_terminals": false, "host_input": false,
		"scopes": []any{}, "drivers": map[string]any{}, "adapters": map[string]any{},
	})
}

// desktopPrepare initializes only the app's recognized default. A crash can
// resume missing registration; an existing selection and Stop stay unchanged.
// A default left by an earlier build's unfinished setup holds nothing of the
// person's: it is moved aside under a dated name, never deleted.
func desktopPrepare(ctx context.Context, root, resources string) (desktopstate.Selection, error) {
	if _, err := desktopsetup.SetAsideUnfinished(root, time.Now()); err != nil {
		return desktopstate.Selection{}, err
	}
	r, err := desktopsetup.LocalRoot(root)
	if err != nil {
		return desktopstate.Selection{}, err
	}
	root = r.Name()
	r.Close()
	exists, err := desktopsetup.HasConfig(root, desktopValidateConfig)
	if err == nil && !exists {
		var s *desktopsetup.Setup
		s, err = desktopsetup.Open(root, nil, nil, desktopValidateConfig)
		if err == nil {
			var config []byte
			config, err = desktopLocalConfig()
			if err == nil {
				err = s.CommitLocal(config)
			}
			s.Close()
		}
	}
	if err != nil {
		return desktopstate.Selection{}, err
	}
	state, err := desktopstate.Open(ctx, root)
	if err != nil {
		return desktopstate.Selection{}, err
	}
	defer state.Close()
	selected, err := state.Read(ctx)
	if err == nil {
		return selected, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return desktopstate.Selection{}, err
	}
	selected, err = state.Stage(ctx, resources, version.Version)
	if err != nil {
		return selected, err
	}
	// Only an unregistered first launch starts automatically. Existing Stop is
	// read above, including after restart/update; login launch remains absent.
	selected.Intent = desktopstate.Running
	if err := state.Register(ctx, selected); err != nil {
		// Another first launch may have completed while staging. Never replace it.
		if registered, readErr := state.Read(ctx); readErr == nil {
			return registered, nil
		}
		return desktopstate.Selection{}, err
	}
	return selected, nil
}

func desktopConfigureDefaults(ctx context.Context, root string, cfg *instance.Config) (bool, error) {
	if ctx.Value(nativeDashboardKey{}) != true {
		return false, nil
	}
	owned, err := desktopsetup.IsLocalRoot(root)
	if err != nil {
		return false, fmt.Errorf("native dashboard: desktop root: %w", err)
	}
	if !owned {
		owned, err = desktopstate.RecognizesRoot(root)
	}
	if err != nil {
		return false, fmt.Errorf("native dashboard: desktop root: %w", err)
	}
	if !owned {
		return false, nil
	}
	if err := desktopLoadDiscord(ctx, root, cfg); err != nil {
		return false, err
	}
	if len(cfg.Adapters) == 0 {
		found := desktopAgents(exec.LookPath)
		cfg.Adapters = map[string][]byte{}
		for _, a := range found {
			settings := map[string]string{"command": a.Command}
			if a.Name == codex.Name {
				settings["sandbox"] = "workspace-write"
				settings["approval_policy"] = "on-request"
			}
			cfg.Adapters[a.Name], _ = json.Marshal(settings)
			if cfg.Agent == "" {
				cfg.Agent = a.Name
			}
		}
		for i := range cfg.Machines {
			if cfg.Machines[i].Key == instance.LocalMachine {
				cfg.Machines[i].Agents = nil
				for _, a := range found {
					cfg.Machines[i].Agents = append(cfg.Machines[i].Agents, a.Name)
				}
			}
		}
	}
	for _, scope := range cfg.Scopes {
		if scope.Key == desktopLocalScope {
			return false, errors.New("desktop: reserved local task collection already exists")
		}
	}
	cfg.Scopes = append(cfg.Scopes, instance.Scope{Key: desktopLocalScope, Name: "Local work", Client: desktopLocalClient, FromApp: true, Enabled: true, Agent: cfg.Agent, Machines: []string{instance.LocalMachine}})
	return true, nil
}
