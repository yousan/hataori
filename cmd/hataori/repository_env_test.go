package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/instance"
)

func TestRepositoryEnvironmentLoginPolicy(t *testing.T) {
	for _, tc := range []struct {
		name     string
		new      func([]byte) (agent.Adapter, error)
		reserved []string
	}{
		{"claude-code", claudecode.New, []string{"HOME", "XDG_CONFIG_HOME", "CLAUDE_CONFIG_DIR",
			"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN",
			"CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR", "CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR",
			"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"}},
		{"codex", codex.New, []string{"HOME", "XDG_CONFIG_HOME", "CODEX_HOME", "OPENAI_API_KEY", "CODEX_API_KEY"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ad, err := tc.new([]byte(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			adapters := map[string]agent.Adapter{tc.name: ad}
			for _, name := range tc.reserved {
				cfg := &instance.Config{Repositories: []instance.Repository{{URL: "file:///fixture", Env: map[string]string{name: "private-value"}}}}
				err := checkRepositoryEnvironment(cfg, adapters)
				if err == nil || !strings.Contains(err.Error(), `repositories[0].env["`+name+`"]`) || strings.Contains(err.Error(), "private-value") || strings.Contains(err.Error(), "\n") {
					t.Errorf("%s: %v; want a one-line key-specific refusal without the value", name, err)
				}
			}
			cfg := &instance.Config{Repositories: []instance.Repository{{URL: "file:///fixture", Env: map[string]string{"GOFLAGS": "-trimpath", "LANG": "repo-lang", "PATH": "/fixture/bin", "EMPTY": ""}}}}
			if err := checkRepositoryEnvironment(cfg, adapters); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRepositoryEnvironmentRefusesLoginOverridesBeforeStartup(t *testing.T) {
	for _, name := range []string{"HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		t.Setenv(name, t.TempDir())
	}
	// An empty value counts: it would turn off a login kind the daemon's
	// environment selects, behind subscription admission's probe.
	for _, tc := range []struct{ adapter, name, value string }{
		{"codex", "HOME", "private-value"},
		{"codex", "OPENAI_API_KEY", ""},
		{"codex", "CODEX_API_KEY", "private-value"},
		{"claude-code", "ANTHROPIC_API_KEY", ""},
		{"claude-code", "CLAUDE_CODE_USE_BEDROCK", ""},
		{"claude-code", "CLAUDE_CODE_OAUTH_TOKEN", "private-value"},
	} {
		t.Run(tc.adapter+"/"+tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.Mkdir(filepath.Join(root, "config"), 0700); err != nil {
				t.Fatal(err)
			}
			cfg := map[string]any{
				"owner": "owner", "trigger": "!go", "idle": "1h",
				// A mutation removing the early check still cannot invoke an agent.
				"adapters":     map[string]any{tc.adapter: map[string]string{"command": filepath.Join(t.TempDir(), "missing-agent")}},
				"repositories": []instance.Repository{{URL: "file:///fixture", Env: map[string]string{tc.name: tc.value}}},
			}
			b, _ := json.Marshal(cfg)
			if err := os.WriteFile(filepath.Join(root, instance.ConfigFile), b, 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			err := daemon(ctx, root, io.Discard)
			if err == nil || !strings.Contains(err.Error(), `repositories[0].env["`+tc.name+`"]`) || strings.Contains(err.Error(), "private-value") {
				t.Fatalf("daemon: %v; want repository login configuration refused before startup", err)
			}
		})
	}
}
