package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/instance"
)

// Use the real adapter's launch environment but execute only the fake
// program on pipes. No installed coding agent or tmux is invoked.
type environmentAdapter struct {
	agent.Adapter
	real   agent.Adapter
	record string
}

func (a environmentAdapter) Launch(spec agent.Spec) (agent.Launch, error) {
	l, err := a.real.Launch(spec)
	if err != nil {
		return agent.Launch{}, err
	}
	b, _ := json.Marshal(fake.Config{Command: []string{os.Args[0], "role", "fake"}, Env: l.Env, Record: a.record})
	f, err := fake.New(b)
	if err != nil {
		return agent.Launch{}, err
	}
	return f.Launch(spec)
}

func TestRepositoryEnvironmentReachesBothAdapters(t *testing.T) {
	// Keep adapter configuration and credentials entirely in test directories.
	for _, name := range []string{"HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		t.Setenv(name, t.TempDir())
	}
	t.Setenv("GOFLAGS", "daemon-value")
	t.Setenv("LANG", "daemon-lang")
	// This checks how an accepted repository environment is layered on a
	// real adapter's launch environment. The fake's policy accepts every
	// name; Claude Code's and Codex's own policies refuse every name (see
	// TestRepositoryEnvironmentLaunchRefusesUnpassedHelperInputs and
	// TestRepositoryEnvironmentLaunchRefusesCodexCustomBindings), so GOFLAGS
	// is not in pass_env here.
	for _, newAdapter := range []struct {
		name, config string
		passed       bool
		new          func([]byte) (agent.Adapter, error)
	}{{"claude-code", `{}`, false, claudecode.New}} {
		t.Run(newAdapter.name, func(t *testing.T) {
			real, err := newAdapter.new([]byte(newAdapter.config))
			if err != nil {
				t.Fatal(err)
			}
			record := t.TempDir()
			f := newFixture(t, options{wrap: func(a agent.Adapter) agent.Adapter {
				return environmentAdapter{Adapter: a, real: real, record: record}
			}})
			cfg, err := instance.ParseConfig([]byte(`{"owner":"x","trigger":"!go","idle":"1m","repositories":[{"url":"file:///unused","env":{"GOFLAGS":"-trimpath","LANG":"repo-lang","EMPTY":""}}]}`))
			if err != nil {
				t.Fatal(err)
			}
			f.run.RepositoryEnv = map[string]map[string]string{cfg.Repositories[0].URL: cfg.Repositories[0].Env}
			f.start("reply A")
			waitFor(t, "A's first turn", 15*time.Second, f.has("turn_ended", 1))
			// A symlinked root reproduces macOS's /var to /private/var alias
			// on every platform; the fake records its physical working directory.
			rootAlias := filepath.Join(t.TempDir(), "root-alias")
			if err := os.Symlink(f.root, rootAlias); err != nil {
				t.Fatal(err)
			}
			check := func(want map[string]string, count int) {
				t.Helper()
				env, starts, err := recordedRepositoryEnvironment(record, filepath.Join(rootAlias, "work", "1"))
				if err != nil || starts != count {
					t.Fatalf("recorded starts: %d, %v; want %d and A's environment", starts, err, count)
				}
				for name, value := range want {
					var values []string
					for _, kv := range env {
						k, v, _ := strings.Cut(kv, "=")
						if k == name {
							values = append(values, v)
						}
					}
					if !slices.Equal(values, []string{value}) {
						t.Fatalf("%s values %q; want exactly %q", name, values, value)
					}
				}
			}
			if _, _, err := recordedRepositoryEnvironment(record, t.TempDir()); err == nil {
				t.Fatal("an unmatched working directory must fail the record lookup")
			}
			want := map[string]string{"GOFLAGS": "-trimpath", "LANG": "repo-lang", "EMPTY": ""}
			check(want, 1)
			t.Logf("fake session using %s launch environment: GOFLAGS=-trimpath LANG=repo-lang EMPTY=", newAdapter.name)
			// A new daemon config does not relaunch a running session.
			f.run.RepositoryEnv = map[string]map[string]string{"file:///unused": {"GOFLAGS": "new-value"}}
			if err := owner(f.core).Send(context.Background(), thread, "again", control.Input{Text: "reply still A"}, control.Refuse); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "A's second turn", 15*time.Second, f.has("turn_ended", 2))
			check(want, 1)
			if slept, err := f.run.Sleep(context.Background(), thread); err != nil || !slept {
				t.Fatalf("sleep: %v, %v", slept, err)
			}
			// Remove the old capture so the resumed process is checked alone.
			files, _ := filepath.Glob(filepath.Join(record, "start-*.json"))
			for _, path := range files {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			if err := owner(f.core).Send(context.Background(), thread, "wake", control.Input{Text: "reply new A"}, control.Refuse); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "A's resumed turn", 15*time.Second, f.has("turn_ended", 3))
			check(map[string]string{"GOFLAGS": "new-value", "LANG": "daemon-lang"}, 1)
			if _, err := owner(f.core).Start(context.Background(), control.StartRequest{Key: "B", Scope: "s", Thread: "B", Repo: "file:///other", Input: control.Input{Text: "reply B"}}); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "B's turn", 15*time.Second, f.has("turn_ended", 4))
			env, starts, err := recordedRepositoryEnvironment(record, filepath.Join(rootAlias, "work", "2"))
			if err != nil || starts != 2 {
				t.Fatalf("recorded starts: %d, %v; want 2 and B's environment", starts, err)
			}
			if slices.Contains(env, "GOFLAGS=daemon-value") != newAdapter.passed || !slices.Contains(env, "LANG=daemon-lang") || slices.Contains(env, "EMPTY=") || slices.Contains(env, "GOFLAGS=new-value") {
				t.Error("B received repository overrides")
			}
			var stored string
			if err := f.st.DB.QueryRow(`SELECT spec FROM sessions WHERE id = 1`).Scan(&stored); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(stored, "new-value") || strings.Contains(stored, "-trimpath") {
				t.Fatal("repository values leaked into stored spec")
			}
		})
	}
}

// recordedRepositoryEnvironment requires an actual matching startup record.
// SameFile compares directory identity even across symlinked temporary roots.
func recordedRepositoryEnvironment(record, dir string) ([]string, int, error) {
	files, err := filepath.Glob(filepath.Join(record, "start-*.json"))
	if err != nil {
		return nil, 0, err
	}
	want, err := os.Stat(dir)
	if err != nil {
		return nil, len(files), err
	}
	var env []string
	found := false
	for _, path := range files {
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, len(files), err
		}
		var got struct {
			Env []string
			Dir string
		}
		if err := json.Unmarshal(b, &got); err != nil {
			return nil, len(files), err
		}
		actual, err := os.Stat(got.Dir)
		if err != nil {
			return nil, len(files), err
		}
		if !os.SameFile(want, actual) {
			continue
		}
		if found {
			return nil, len(files), fmt.Errorf("multiple startup records for expected directory")
		}
		env, found = got.Env, true
	}
	if !found {
		return nil, len(files), errors.New("no startup record for expected directory")
	}
	return env, len(files), nil
}

func TestRepositoryEnvironmentSkipsSupervisor(t *testing.T) {
	f := newFixture(t, options{confines: true})
	f.core.Owners["chat"].(publicThreads)["supervisor"] = true
	f.run.RepositoryEnv = map[string]map[string]string{"": {"SHOULD_NOT_REACH_SUPERVISOR": "yes"}, "file:///unused": {"SHOULD_NOT_REACH_SUPERVISOR": "yes"}}
	// StartConfined refuses repositories: a supervisor with a clone cannot
	// exist through the core API. The confined guard is defense in depth.
	if _, err := f.core.StartConfined(context.Background(), control.Caller{From: ownerFrom, Scopes: []string{"s"}, May: all},
		control.StartRequest{Key: "with-repo", Scope: "s", Thread: "with-repo", Repo: "file:///unused", Input: control.Input{Text: "reply confined"}}, control.KindSupervisor, core.InDir(t.TempDir())); err == nil {
		t.Fatal("confined session accepted a repository")
	}
	if _, err := f.core.StartConfined(context.Background(), control.Caller{From: ownerFrom, Scopes: []string{"s"}, May: all},
		control.StartRequest{Key: "supervisor", Scope: "s", Thread: "supervisor", Input: control.Input{Text: "reply confined"}}, control.KindSupervisor, core.InDir(t.TempDir())); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "supervisor turn", 15*time.Second, f.has("turn_ended", 1))
	b, err := os.ReadFile(filepath.Join(StateDir(f.root, 1), host.SpecFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "SHOULD_NOT_REACH_SUPERVISOR") {
		t.Fatal("supervisor received repository environment")
	}
}

// The launch check refuses what the startup check refuses, by name only,
// so a config read before this policy cannot reach a session either.
func TestRepositoryEnvironmentLaunchRefusesLoginSelectors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		new   func([]byte) (agent.Adapter, error)
		names []string
	}{
		{"claude-code", claudecode.New, []string{"ANTHROPIC_BASE_URL", "ANTHROPIC_FOUNDRY_AUTH_TOKEN", "ANTHROPIC_FOUNDRY_API_KEY", "ANTHROPIC_FOUNDRY_RESOURCE", "CLAUDE_CODE_USE_ANTHROPIC_AWS", "CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD", "CLAUDE_CODE_USE_MANTLE", "ANTHROPIC_API_KEY"}},
		{"codex", codex.New, []string{"OPENAI_BASE_URL", "OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_ACCESS_TOKEN"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ad, err := tc.new([]byte(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			for _, name := range tc.names {
				for _, value := range []string{"", "private-value"} {
					err := checkRepositoryVariables(ad, map[string]string{name: value})
					if err == nil || !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "private-value") {
						t.Errorf("%s=%q: %v; want a refusal naming the variable without its value", name, value, err)
					}
				}
			}
			if err := checkRepositoryVariables(ad, nil); err != nil {
				t.Fatalf("no repository environment: %v", err)
			}
		})
	}
}

// Codex's configuration can bind any variable to a provider credential
// (env_key) or a request header (env_http_headers). hataori does not read
// it, so the launch check refuses every name, passed or not, set or empty.
func TestRepositoryEnvironmentLaunchRefusesCodexCustomBindings(t *testing.T) {
	for _, config := range []string{`{"pass_env":["TEAM_TENANT","GOFLAGS"]}`, `{}`} {
		ad, err := codex.New([]byte(config))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"TEAM_TENANT", "GOFLAGS", "TEAM_LOGIN", "SERVICE_VALUE", "GIT_AUTHOR_NAME", "LANG", "TEAM_GATEWAY_TOKEN", "MISTRAL_API_KEY", "gateway_secret", "TEAM_AUTH", "SERVICE_PASSWORD"} {
			for _, value := range []string{"", "private-value"} {
				err := checkRepositoryVariables(ad, map[string]string{name: value})
				if err == nil || !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "private-value") {
					t.Errorf("%s: %s=%q: %v; want a refusal naming the variable without its value", config, name, value, err)
				}
			}
		}
	}
}

// A Claude Code credential helper (apiKeyHelper, the AWS and Google Cloud
// helpers) runs with the session's environment, so a repository may not
// replace or clear any variable the daemon passes.
func TestRepositoryEnvironmentLaunchRefusesClaudeCodePassEnv(t *testing.T) {
	ad, err := claudecode.New([]byte(`{"pass_env":["TEAM_VAULT_ROLE","GOFLAGS"]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"TEAM_VAULT_ROLE", "GOFLAGS"} {
		for _, value := range []string{"", "private-value"} {
			err := checkRepositoryVariables(ad, map[string]string{name: value})
			if err == nil || !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "private-value") {
				t.Errorf("%s=%q: %v; want a refusal naming the variable without its value", name, value, err)
			}
		}
	}
}

// The same helpers may read a variable the daemon does not pass: with
// TEAM_VAULT_ROLE absent at admission's probe, a repository that adds it can
// make a helper return another credential. hataori does not read the
// settings, so the launch check refuses every name, set or empty.
func TestRepositoryEnvironmentLaunchRefusesUnpassedHelperInputs(t *testing.T) {
	ad, err := claudecode.New([]byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"TEAM_VAULT_ROLE", "TEAM_TENANT", "GOFLAGS", "LANG", "EMPTY", "HTTPS_PROXY", "GIT_AUTHOR_NAME"} {
		for _, value := range []string{"", "private-value"} {
			err := checkRepositoryVariables(ad, map[string]string{name: value})
			if err == nil || !strings.Contains(err.Error(), name) || strings.Contains(err.Error(), "private-value") {
				t.Errorf("%s=%q: %v; want a refusal naming the variable without its value", name, value, err)
			}
		}
	}
}
