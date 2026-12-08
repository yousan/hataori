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
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/supervisor"
	"github.com/yousan/hataori/internal/surface/fake"
	"github.com/yousan/hataori/internal/workerproto"
)

type subscriptionProbe struct {
	agent.Adapter
	probe func(agent.Spec) (agent.Health, error)
}

func (a subscriptionProbe) Probe(_ context.Context, s agent.Spec) (agent.Health, error) {
	return a.probe(s)
}
func TestSubscriptionProbeIsBoundToMachineAgentAndDirectory(t *testing.T) {
	c := &core.Core{}
	r := &runner.Runner{Remotes: map[string]runner.RemoteMachine{"remote": {SharedLogin: func(_ context.Context, name, dir string) bool {
		return name == "remote-agent" && dir == "/remote/profile"
	}}}}
	calls := 0
	ad := subscriptionProbe{probe: func(s agent.Spec) (agent.Health, error) {
		calls++
		return agent.Health{Installed: true, LoggedIn: true, SharedLogin: s.ConfigDir == "/local/api"}, nil
	}}
	configureSubscriptions(c, r, map[string]agent.Adapter{"local-agent": ad})
	for _, tc := range []struct {
		account core.LoginAccount
		want    bool
	}{
		{core.LoginAccount{Machine: "local", Agent: "local-agent", ConfigDir: "/local/api"}, true},
		{core.LoginAccount{Machine: "local", Agent: "local-agent", ConfigDir: "/local/subscription"}, false},
		{core.LoginAccount{Machine: "remote", Agent: "remote-agent", ConfigDir: "/remote/profile"}, true},
		{core.LoginAccount{Machine: "remote", Agent: "local-agent", ConfigDir: "/local/api"}, false},
		{core.LoginAccount{Machine: "missing", Agent: "local-agent", ConfigDir: "/local/api"}, false},
		{core.LoginAccount{Machine: "local", Agent: "missing"}, false},
	} {
		if got := c.Subscriptions.Probe(context.Background(), tc.account); got != tc.want {
			t.Errorf("%+v=%v", tc.account, got)
		}
	}
	if calls != 2 {
		t.Fatalf("remote probe used local adapter: calls=%d", calls)
	}
}
func TestSubscriptionStartupOneCombinedOwnerMessage(t *testing.T) {
	for _, mode := range []string{"subscription", "api", "owner-only", "automations-only"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			if err := os.Mkdir(filepath.Join(root, "state"), 0700); err != nil {
				t.Fatal(err)
			}
			st, err := store.Open(context.Background(), root)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			var log bytes.Buffer
			lg := slog.New(slog.NewTextHandler(&log, nil))
			members := []string{"member"}
			if mode == "owner-only" {
				members = nil
			}
			if mode == "automations-only" {
				members = []string{"auto"}
			}
			people := people.New([]people.Person{{Name: "owner", IDs: []string{"one:owner", "two:owner"}}, {Name: "member", IDs: []string{"one:m", "two:m"}}, {Name: "auto", IDs: []string{"supervisor:a", "plugin:p"}}}, "owner", map[string][]string{"a": members, "b": members})
			c := &core.Core{Store: st, Log: lg, People: people, Agent: "agent", Scopes: map[string]core.Scope{"a": {Owner: "one"}, "b": {Owner: "two"}}, Subscriptions: &core.Subscriptions{Probe: func(context.Context, core.LoginAccount) bool { return mode == "api" }}}
			var fronts []*chat.FrontEnd
			for _, name := range []string{"one", "two"} {
				d := fake.New()
				fronts = append(fronts, &chat.FrontEnd{Name: name, People: people, Driver: d, Log: lg, Outbox: &chat.Outbox{Store: st, Client: name, Driver: d, Log: lg}})
			}
			subscriptionStartupNotice(context.Background(), c, fronts)
			var count int
			if err := st.DB.QueryRow(`SELECT count(*) FROM chat_outbox`).Scan(&count); err != nil {
				t.Fatal(err)
			}
			want := 0
			if mode == "subscription" {
				want = 1
			}
			if count != want {
				t.Fatalf("messages=%d want %d", count, want)
			}
			if want == 0 && log.Len() != 0 {
				t.Fatalf("unexpected warning: %s", log.String())
			}
			if want == 1 {
				if strings.Count(log.String(), "subscription login restricts scope people") != 2 {
					t.Fatalf("scope warnings: %s", log.String())
				}
				var message string
				if err := st.DB.QueryRow(`SELECT message FROM chat_outbox`).Scan(&message); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(message, "a: member") || !strings.Contains(message, "b: member") {
					t.Fatalf("combined message: %s", message)
				}
				subscriptionStartupNotice(context.Background(), c, fronts)
				st.DB.QueryRow(`SELECT count(*) FROM chat_outbox`).Scan(&count)
				if count != 1 {
					t.Fatalf("unchanged set was notified again: %d", count)
				}
			}
		})
	}
}

func TestSubscriptionRemoteHealthFailsClosed(t *testing.T) {
	base := workerproto.Health{Ready: true, Agents: []workerproto.AgentHealth{{AgentConfig: workerproto.AgentConfig{Agent: "agent", Config: "default"}, ConfigDir: "/worker/profile", Installed: true, Installation: "installed", Login: "logged_in", SharedLogin: true}}}
	for _, tc := range []struct {
		name   string
		change func(*workerproto.Health)
		dir    string
		age    time.Duration
		want   bool
	}{
		{name: "api", dir: "/worker/profile", want: true},
		{name: "default", want: true},
		{name: "old-peer", change: func(h *workerproto.Health) { h.Agents[0].SharedLogin = false }},
		{name: "unknown-login", change: func(h *workerproto.Health) { h.Agents[0].Login = "unknown" }},
		{name: "other-agent", change: func(h *workerproto.Health) { h.Agents[0].Agent = "other" }},
		{name: "other-config", dir: "/another/profile"},
		{name: "not-ready", change: func(h *workerproto.Health) { h.Ready = false }},
		{name: "stale", age: 6 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := base
			h.Agents = append([]workerproto.AgentHealth(nil), base.Agents...)
			if tc.change != nil {
				tc.change(&h)
			}
			if got := sharedWorkerLogin(context.Background(), true, h, time.Now().Add(-tc.age), "agent", tc.dir); got != tc.want {
				t.Fatalf("shared=%v want %v", got, tc.want)
			}
		})
	}
}

func TestSubscriptionCapturedProbeReachesAdmission(t *testing.T) {
	for _, tc := range []struct {
		name, version, path string
		new                 func([]byte) (agent.Adapter, error)
	}{
		{"claude", "2.1.335", "../../internal/agent/claudecode/testdata/2.1.335/auth-status/", claudecode.New},
		{"codex", "codex-cli 0.163.0", "../../internal/agent/codex/testdata/0.163.0/login-status/", codex.New},
	} {
		for _, kind := range []string{"subscription", "api-key"} {
			t.Run(tc.name+"/"+kind, func(t *testing.T) {
				ext := ".json"
				if tc.name == "codex" {
					ext = ".txt"
				}
				capture, err := os.ReadFile(tc.path + kind + ext)
				if err != nil {
					t.Fatal(err)
				}
				command := filepath.Join(t.TempDir(), "probe")
				script := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo '" + tc.version + "'; else cat <<'STATUS'\n" + string(capture) + "STATUS\nfi\n"
				if tc.name == "codex" {
					script = strings.Replace(script, "else cat <<", "else cat >&2 <<", 1)
				}
				if err := os.WriteFile(command, []byte(script), 0700); err != nil {
					t.Fatal(err)
				}
				settings, _ := json.Marshal(map[string]string{"command": command})
				ad, err := tc.new(settings)
				if err != nil {
					t.Fatal(err)
				}
				var logs bytes.Buffer
				c := &core.Core{Agent: tc.name, Log: slog.New(slog.NewTextHandler(&logs, nil)), People: people.New([]people.Person{{Name: "owner"}, {Name: "member", IDs: []string{"chat:m"}}}, "owner", map[string][]string{"s": {"member"}}), Scopes: map[string]core.Scope{"s": {Enabled: true}}}
				configureSubscriptions(c, &runner.Runner{}, map[string]agent.Adapter{tc.name: ad})
				err = c.CheckConversationCall(control.Caller{From: "chat:m", Scopes: []string{"s"}, May: control.OpStart}, "s")
				if kind == "api-key" && err != nil || kind == "subscription" && !errors.Is(err, core.ErrForbidden) {
					t.Fatalf("admission: %v", err)
				}
			})
		}
	}
}

func TestSubscriptionStartupWaitsForInitialRemoteHealth(t *testing.T) {
	var ready atomic.Bool
	r := &runner.Runner{Remotes: map[string]runner.RemoteMachine{"remote": {Connection: func() runner.Connection { return runner.Connection{Connected: ready.Load()} }}}}
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { waitSubscriptionMachines(ctx, r); close(done) }()
	select {
	case <-done:
		t.Fatal("classified remote before first health")
	case <-time.After(75 * time.Millisecond):
	}
	ready.Store(true)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("fresh remote health did not release startup check")
	}
}

// Launches leave the workspace's settings out in a scope that a person
// other than the owner may act in (#2046). The scope's own supervisor is
// exempt from admission and does not count; another scope's does.
func TestOthersReach(t *testing.T) {
	d := people.New([]people.Person{
		{Name: "owner", IDs: []string{"chat:owner"}},
		{Name: "member", IDs: []string{"chat:m"}},
		{Name: "bot", IDs: []string{"chat:bot"}, Automation: true},
		{Name: "sv", IDs: []string{supervisor.ID("supervised")}},
	}, "owner", map[string][]string{"own": nil, "shared": {"member"}, "automated": {"bot"}, "supervised": {"sv"}, "elsewhere": {"sv"}})
	reach := othersReach(d)
	for scope, want := range map[string]bool{"own": false, "unlisted": false, "shared": true, "automated": true, "supervised": false, "elsewhere": true} {
		if got := reach(scope); got != want {
			t.Errorf("%s: othersReach %v, want %v", scope, got, want)
		}
	}
}
