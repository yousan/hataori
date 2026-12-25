package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/instance"
)

// probed is an adapter of which a probe finds h.
type probed struct {
	agent.Adapter
	h   agent.Health
	err error
}

func (p probed) Probe(context.Context, agent.Spec) (agent.Health, error) { return p.h, p.err }

// advised is one that says what to do about it.
type advised struct{ probed }

func (advised) Advice(h agent.Health) string { return "do this" }

// slow is an adapter whose probe ends only with its context.
type slow struct{ agent.Adapter }

func (slow) Probe(ctx context.Context, _ agent.Spec) (agent.Health, error) {
	<-ctx.Done()
	return agent.Health{Detail: "killed"}, nil
}

// What a probe establishes is one ERROR line, with the adapter's advice;
// what it does not is none (#3054).
func TestAgentCheck(t *testing.T) {
	for name, c := range map[string]struct {
		ad   agent.Adapter
		want string // in the only ERROR line
	}{
		"ready":                         {ad: advised{probed{h: agent.Health{Installed: true, LoggedIn: true}}}},
		"not installed":                 {ad: advised{probed{h: agent.Health{Detail: "gone"}}}, want: `agent=it err="do this"`},
		"not logged in":                 {ad: advised{probed{h: agent.Health{Installed: true}}}, want: `agent=it err="do this"`},
		"not logged in, no advice":      {ad: probed{h: agent.Health{Installed: true, Detail: "log in"}}, want: `agent=it err="log in"`},
		"unknown":                       {ad: advised{probed{h: agent.Health{Unknown: true}}}},
		"installed, unknown whether in": {ad: advised{probed{h: agent.Health{Installed: true, Unknown: true}}}},
		"error":                         {ad: advised{probed{err: errors.New("no answer")}}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var log bytes.Buffer
				stop := startAgentCheck(t.Context(), map[string]agent.Adapter{"it": c.ad}, slog.New(slog.NewTextHandler(&log, nil)))
				synctest.Wait()
				stop()
				n := 0
				if c.want != "" {
					n = 1
				}
				if got := log.String(); strings.Count(got, "level=ERROR") != n || strings.Count(got, "\n") != n || !strings.Contains(got, c.want) {
					t.Errorf("logged %q, want %d lines with %q", got, n, c.want)
				}
			})
		})
	}
}

// A probe that does not answer delays neither the start nor the stop, and
// one that the stop ends says nothing.
func TestAgentCheckEndsWithTheDaemon(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var log bytes.Buffer
		began := time.Now()
		startAgentCheck(t.Context(), map[string]agent.Adapter{"it": slow{}}, slog.New(slog.NewTextHandler(&log, nil)))()
		if log.Len() != 0 || time.Since(began) != 0 {
			t.Errorf("logged %q after %s", log.String(), time.Since(began))
		}
	})
}

// `hataori run` goes on without the programs of its agents, and says which
// are missing and which setting names them.
func TestRunNamesAMissingAgent(t *testing.T) {
	t.Parallel()
	root := newRoot(t)
	path := filepath.Join(root, instance.ConfigFile)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "none")
	cfg["agent"] = claudecode.Name
	cfg["adapters"] = map[string]any{claudecode.Name: map[string]any{"command": missing}, codex.Name: map[string]any{"command": missing}}
	b, _ = json.Marshal(cfg)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	logged := startDaemonLog(t, root)
	for _, name := range []string{claudecode.Name, codex.Name} {
		eventually(t, "the line about "+name, 10*time.Second, func() bool {
			for l := range strings.Lines(logged()) {
				if strings.Contains(l, "level=ERROR") && strings.Contains(l, "agent="+name) && strings.Contains(l, missing) && strings.Contains(l, "adapters."+name+".command") {
					return true
				}
			}
			return false
		})
	}
	if !strings.Contains(logged(), "hataori runs") {
		t.Errorf("the start did not go on:\n%s", logged())
	}
}
