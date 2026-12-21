package main

import (
	"context"
	"encoding/json"
	"fmt"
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
			// Credentials.
			"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN",
			"CLAUDE_CODE_OAUTH_REFRESH_TOKEN", "CLAUDE_CODE_OAUTH_SCOPES",
			"CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR", "CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR",
			"ANTHROPIC_PROFILE", "ANTHROPIC_FEDERATION_RULE_ID", "ANTHROPIC_ORGANIZATION_ID", "ANTHROPIC_WORKSPACE_ID",
			"CLAUDE_CODE_CLIENT_CERT", "CLAUDE_CODE_CLIENT_KEY", "CLAUDE_CODE_CLIENT_KEY_PASSPHRASE",
			"ANTHROPIC_CUSTOM_HEADERS", "ANTHROPIC_FOUNDRY_API_KEY", "ANTHROPIC_FOUNDRY_AUTH_TOKEN",
			"ANTHROPIC_AWS_API_KEY", "ANTHROPIC_AWS_WORKSPACE_ID", "AWS_BEARER_TOKEN_BEDROCK",
			"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_PROFILE",
			"AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "GOOGLE_APPLICATION_CREDENTIALS",
			"CLOUDSDK_CONFIG", "AZURE_CLIENT_SECRET",
			// Providers.
			"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY",
			"CLAUDE_CODE_USE_MANTLE", "CLAUDE_CODE_USE_ANTHROPIC_AWS", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD",
			"CLAUDE_CODE_SKIP_BEDROCK_AUTH", "CLAUDE_CODE_SKIP_MANTLE_AUTH", "CLAUDE_CODE_SKIP_VERTEX_AUTH",
			"CLAUDE_CODE_SKIP_FOUNDRY_AUTH", "CLAUDE_CODE_SKIP_ANTHROPIC_AWS_AUTH",
			"CLAUDE_CODE_SKIP_ANTHROPIC_GOOGLE_CLOUD_AUTH", "CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST",
			// Endpoints, regions and projects.
			"ANTHROPIC_BASE_URL", "ANTHROPIC_BEDROCK_BASE_URL", "ANTHROPIC_BEDROCK_MANTLE_BASE_URL",
			"ANTHROPIC_VERTEX_BASE_URL", "ANTHROPIC_VERTEX_PROJECT_ID", "ANTHROPIC_FOUNDRY_BASE_URL",
			"ANTHROPIC_FOUNDRY_RESOURCE", "ANTHROPIC_AWS_BASE_URL", "ANTHROPIC_GOOGLE_CLOUD_BASE_URL",
			"ANTHROPIC_GOOGLE_CLOUD_LOCATION", "ANTHROPIC_GOOGLE_CLOUD_PROJECT", "ANTHROPIC_GOOGLE_CLOUD_WORKSPACE_ID",
			"ANTHROPIC_BEDROCK_REGION_PREFIX", "ANTHROPIC_SMALL_FAST_MODEL_AWS_REGION",
			"AWS_REGION", "AWS_DEFAULT_REGION", "CLOUD_ML_REGION", "VERTEX_REGION_CLAUDE_5_5_OPUS",
			"GOOGLE_CLOUD_PROJECT", "GCLOUD_PROJECT",
			// Endpoint trust.
			"NODE_EXTRA_CA_CERTS", "NODE_TLS_REJECT_UNAUTHORIZED", "CLAUDE_CODE_CERT_STORE", "SSL_CERT_FILE", "SSL_CERT_DIR",
			// A settings credential helper may read any variable, passed or
			// not, so Claude Code refuses every one too.
			"TEAM_VAULT_ROLE", "TEAM_TENANT", "GOFLAGS", "LANG", "PATH", "EMPTY", "HTTPS_PROXY", "NO_PROXY",
			"ANTHROPIC_MODEL", "GIT_AUTHOR_NAME", "NPM_TOKEN"}},
		{"codex", codex.New, []string{"HOME", "XDG_CONFIG_HOME", "CODEX_HOME",
			"CODEX_API_KEY", "CODEX_ACCESS_TOKEN", "OPENAI_API_KEY", "OPENAI_BASE_URL",
			"OPENAI_FEDERATION_RULE_ID", "OPENAI_IDENTITY_TOKEN_FILE", "OPENAI_WORKLOAD_IDENTITY_CONTEXT",
			"AZURE_OPENAI_API_KEY", "AWS_PROFILE", "AWS_REGION", "AWS_ACCESS_KEY_ID",
			"GOOGLE_APPLICATION_CREDENTIALS", "GOOGLE_CLOUD_PROJECT", "GOOGLE_CLOUD_LOCATION",
			"GCLOUD_PROJECT", "CLOUDSDK_CONFIG", "CODEX_CA_CERTIFICATE", "SSL_CERT_FILE", "SSL_CERT_DIR",
			// Codex's config may bind any name (env_key, env_http_headers), so
			// it refuses every one, credential-shaped or not.
			"TEAM_TENANT", "TEAM_LOGIN", "SERVICE_VALUE", "GOFLAGS", "LANG", "PATH", "EMPTY", "HTTPS_PROXY"}},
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
			// A configuration without repository environment still starts.
			cfg := &instance.Config{Repositories: []instance.Repository{{URL: "file:///fixture"}}}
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
	for _, tc := range []struct {
		adapter, name, value string
		passEnv              []string
	}{
		{"codex", "HOME", "private-value", nil},
		{"codex", "OPENAI_API_KEY", "", nil},
		{"codex", "CODEX_API_KEY", "private-value", nil},
		{"claude-code", "ANTHROPIC_API_KEY", "", nil},
		{"claude-code", "CLAUDE_CODE_USE_BEDROCK", "", nil},
		{"claude-code", "CLAUDE_CODE_OAUTH_TOKEN", "private-value", nil},
		// Endpoint, provider and provider credentials the probe never saw.
		{"claude-code", "ANTHROPIC_BASE_URL", "https://private-value.invalid", nil},
		{"claude-code", "ANTHROPIC_BASE_URL", "", nil},
		{"claude-code", "ANTHROPIC_FOUNDRY_AUTH_TOKEN", "private-value", nil},
		{"claude-code", "ANTHROPIC_FOUNDRY_API_KEY", "", nil},
		{"claude-code", "ANTHROPIC_FOUNDRY_RESOURCE", "private-value", nil},
		{"claude-code", "ANTHROPIC_FOUNDRY_BASE_URL", "", nil},
		{"claude-code", "CLAUDE_CODE_USE_ANTHROPIC_AWS", "", nil},
		{"claude-code", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", "1", nil},
		{"claude-code", "CLAUDE_CODE_USE_MANTLE", "", nil},
		{"claude-code", "AWS_BEARER_TOKEN_BEDROCK", "private-value", nil},
		{"codex", "OPENAI_BASE_URL", "", nil},
		{"codex", "CODEX_ACCESS_TOKEN", "private-value", nil},
		// Names a Codex config can bind through env_key or env_http_headers.
		{"codex", "TEAM_GATEWAY_TOKEN", "private-value", nil},
		{"codex", "TEAM_GATEWAY_TOKEN", "", nil},
		{"codex", "TEAM_TENANT", "private-value", []string{"TEAM_TENANT"}},
		{"codex", "TEAM_TENANT", "", []string{"TEAM_TENANT"}},
		// A name Codex's config may bind that the daemon does not pass and
		// that does not look like a credential.
		{"codex", "TEAM_TENANT", "private-value", nil},
		{"codex", "TEAM_TENANT", "", nil},
		{"codex", "TEAM_LOGIN", "private-value", nil},
		{"codex", "TEAM_LOGIN", "", nil},
		// A Claude Code credential helper may read any passed variable.
		{"claude-code", "TEAM_VAULT_ROLE", "private-value", []string{"TEAM_VAULT_ROLE"}},
		{"claude-code", "TEAM_VAULT_ROLE", "", []string{"TEAM_VAULT_ROLE"}},
		// It may also read a variable the daemon does not pass: adding one
		// can change the credential as much as replacing one.
		{"claude-code", "TEAM_VAULT_ROLE", "private-value", nil},
		{"claude-code", "TEAM_VAULT_ROLE", "", nil},
	} {
		t.Run(fmt.Sprintf("%s/%s=%s/pass_env=%v", tc.adapter, tc.name, map[bool]string{true: "empty", false: "set"}[tc.value == ""], tc.passEnv != nil), func(t *testing.T) {
			root := t.TempDir()
			if err := os.Mkdir(filepath.Join(root, "config"), 0700); err != nil {
				t.Fatal(err)
			}
			// A mutation removing the early check still cannot invoke an agent.
			adapter := map[string]any{"command": filepath.Join(t.TempDir(), "missing-agent")}
			if tc.passEnv != nil {
				adapter["pass_env"] = tc.passEnv
			}
			cfg := map[string]any{
				"owner": "owner", "trigger": "!go", "idle": "1h",
				"adapters":     map[string]any{tc.adapter: adapter},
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
