package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/dashboard"
	"github.com/yousan/hataori/internal/desktopstate"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/relay"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/discord"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
)

// misconfigure makes every Run of d end as when the service does not take
// the credential.
func misconfigure(d *fakesurface.Driver) {
	d.Fail(fakesurface.OpRun, 1<<30, toChange("put another token there"))
}

// toChange is a surface.ErrMisconfigured whose text is only what to change,
// as a driver's is.
type toChange string

func (e toChange) Error() string        { return string(e) }
func (e toChange) Is(target error) bool { return target == surface.ErrMisconfigured }

// The desktop app's local work needs no chat service: one that does not take
// its settings leaves the daemon and the app's window as they are (#3058).
func TestDesktopLocalWorkGoesOnWithoutTheChatService(t *testing.T) {
	_, root, _ := localTaskFixture(t)
	d := fakesurface.New()
	misconfigure(d)
	drivers.Store(root, d)
	t.Cleanup(func() { drivers.Delete(root) })
	config := fmt.Sprintf(`{"owner": "local", "people": [{"name": "local", "ids": []}], "trigger": "!hataori", "idle": "30m",
		"holder": "host", "login_relay": false, "host_terminals": false, "host_input": false,
		"scopes": [{"key": "c1", "client": %q, "enabled": true}], "drivers": {%q: {"id": %q}},
		"adapters": {%q: {"command": [%q, "fake"]}}}`, fakeSurface, fakeSurface, root, fake.Name, os.Args[0])
	if err := os.Mkdir(filepath.Join(root, "config"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, instance.ConfigFile), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	hooksAt(t, root).frontEnd = func(fe *chat.FrontEnd) { fe.Driver = &ends{Driver: d, ended: ended} }
	c, _, stop := runNativeFixture(t, root)
	defer stop()
	<-ended
	time.Sleep(300 * time.Millisecond) // a daemon that ends for it has ended by then
	if code, b := getNativeFixture(t, c, dashboard.ThreadsPath); code != 200 {
		t.Fatalf("the app's window after the chat service refused its settings: %d %s", code, b)
	}
}

// ends tells when Run has returned.
type ends struct {
	*fakesurface.Driver
	ended chan struct{}
}

func (e *ends) Run(ctx context.Context, sink surface.Sink) error {
	defer close(e.ended)
	return e.Driver.Run(ctx, sink)
}

// Of two chat services, one that does not take its settings leaves the other
// connected; when the last one does not either, the daemon ends (#3058).
func TestOneMisconfiguredChatServiceLeavesTheOther(t *testing.T) {
	for name, both := range map[string]bool{"one": false, "both": true} {
		t.Run(name, func(t *testing.T) {
			var second *fakesurface.Driver
			r := newChatRoot(t, func(cfg map[string]any) {
				id := cfg["drivers"].(map[string]any)[fakeSurface].(map[string]any)["id"].(string) + "/two"
				second = fakesurface.New()
				drivers.Store(id, second)
				t.Cleanup(func() { drivers.Delete(id) })
				cfg["drivers"].(map[string]any)[secondSurface] = map[string]any{"id": id}
			})
			misconfigure(second)
			if both {
				misconfigure(r.driver)
				// The time limit only ends a daemon that wrongly goes on.
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				var errOut bytes.Buffer
				if code := runCtx(ctx, []string{"run", "--root", r.root}, io.Discard, &errOut); code != exitError || !strings.HasSuffix(errOut.String(), "hataori: put another token there\n") {
					t.Fatalf("no chat service takes its settings: exit %d\n%s", code, errOut.String())
				}
				return
			}
			logged := startDaemonLog(t, r.root)
			eventually(t, "the line about the second service", 10*time.Second, func() bool {
				return strings.Contains(logged(), "level=ERROR") && strings.Contains(logged(), "put another token there")
			})
			r.connected(t)
			if second.Runs() != 1 {
				t.Errorf("the service was tried %d times, want once", second.Runs())
			}
			if n := strings.Count(logged(), "put another token there"); n != 1 {
				t.Errorf("%d lines say what to change, want one:\n%s", n, logged())
			}
		})
	}
}

// With settings that the service does not take, the owner cannot be told
// either. The start says once what to change: a notice that fails for the
// same reason logs no warning. Another failure still does (#3058).
func TestOwnerNoticesDoNotBuryWhatToChange(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		warns bool
	}{
		{"misconfigured", toChange("put another token there"), false},
		{"another identity", fmt.Errorf("open: %w", surface.ErrOtherIdentity), false},
		{"another failure", errors.New("no answer"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, root := context.Background(), t.TempDir()
			if err := os.Mkdir(filepath.Join(root, "state"), 0o700); err != nil {
				t.Fatal(err)
			}
			st, err := store.Open(ctx, root)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			cfg, err := instance.ParseConfig([]byte(`{"owner": "owner", "trigger": "!go", "idle": "30m", "people": [{"name": "owner", "ids": ["chat:o"]}, {"name": "other", "ids": ["chat:p"]}],
				"scopes": [{"key": "s", "client": "chat", "enabled": true, "people": ["other"]}], "drivers": {"chat": {}}}`))
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			lg := slog.New(slog.NewTextHandler(&out, nil))
			c := &core.Core{Store: st, Log: lg, People: cfg.People, Agent: "agent", Scopes: map[string]core.Scope{"s": {Enabled: true, Owner: "chat"}}, Subscriptions: &core.Subscriptions{}}
			c.Subscriptions.Probe = func(context.Context, core.LoginAccount) bool { return false }
			d := fakesurface.New()
			d.Fail(fakesurface.OpOpenDirect, 1<<30, tc.err)
			fronts := []*chat.FrontEnd{{Name: "chat", People: cfg.People, Driver: d, Log: lg, Outbox: &chat.Outbox{Store: st, Client: "chat", Driver: d, Log: lg}}}

			subscriptionStartupNotice(ctx, c, fronts)
			if got := strings.Contains(out.String(), "subscription owner notice failed"); got != tc.warns {
				t.Errorf("the subscription notice warns: %v, want %v\n%s", got, tc.warns, out.String())
			}
			r := &runner.Runner{Log: lg}
			configureVersionNotices(r, fronts, time.Second)
			err = r.TellUncheckedCLI(ctx, "unchecked-cli:a:1", runner.UncheckedCLI{Agent: "a", Version: "1", Checked: "0"})
			if (err != nil) != tc.warns {
				t.Errorf("the version notice is tried again: %v, want %v", err, tc.warns)
			}
			if got := strings.Contains(out.String(), "the owner could not be told"); got != tc.warns {
				t.Errorf("the version notice warns: %v, want %v\n%s", got, tc.warns, out.String())
			}
		})
	}
}

const appSurface = "app-configured"

func init() {
	if err := surface.Register(appSurface, func(*os.Root, []byte) (surface.Driver, error) {
		return &appDriver{Driver: fakesurface.New()}, nil
	}); err != nil {
		panic(err)
	}
}

type appDriver struct {
	*fakesurface.Driver
	byApp bool
}

func (a *appDriver) ConfiguredByApp() { a.byApp = true }

// A channel that the desktop app added stands in no config file: nobody is
// told to correct a key of it, and the driver knows that (#3058).
func TestScopeOfTheDesktopAppNamesNoConfigKey(t *testing.T) {
	for _, fromApp := range []bool{false, true} {
		cfg, err := instance.ParseConfig([]byte(`{"owner": "me", "trigger": "!go", "idle": "1h", "adapters": {"a": {}},
			"drivers": {"` + appSurface + `": {}}, "scopes": [{"key": "c1", "client": "` + appSurface + `", "enabled": true}]}`))
		if err != nil {
			t.Fatal(err)
		}
		cfg.Scopes[0].FromApp = fromApp
		fronts, err := frontEnds(t.TempDir(), nil, cfg, nil, &core.Core{Owners: map[string]control.ScopeOwner{}}, &relay.Relay{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err != nil {
			t.Fatal(err)
		}
		want := "scopes[0].key"
		if fromApp {
			want = ""
		}
		if got := fronts[0].Scopes["c1"].Setting; got != want {
			t.Errorf("from the app: %v: the channel's setting is %q, want %q", fromApp, got, want)
		}
		if got := fronts[0].Driver.(*appDriver).byApp; got != fromApp {
			t.Errorf("from the app: %v: the driver was told %v", fromApp, got)
		}
	}
}

// What the app adds to the config is marked as its own (#3058).
func TestDesktopScopesAreMarkedAsTheApps(t *testing.T) {
	ctx, root, state := localTaskFixture(t)
	config, err := desktopLocalConfig()
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Mkdir(filepath.Join(root, "config"), 0o700), os.WriteFile(filepath.Join(root, instance.ConfigFile), config, 0o600)); err != nil {
		t.Fatal(err)
	}
	record := desktopstate.Integration{Client: discord.Name, Key: desktopstate.NewLocalKey(), ConfigSHA: desktopstate.Digest(config), Owner: "local",
		Account: "1000000000000000001", Name: "a name", Bot: "1000000000000000007", Channel: "1000000000000000005"}
	if err := state.CommitIntegration(ctx, record, "inert-desktop-fixture-token"); err != nil {
		t.Fatal(err)
	}
	cfg, err := instance.ParseConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	if local, err := desktopConfigureDefaults(context.WithValue(ctx, nativeDashboardKey{}, true), root, cfg); err != nil || !local {
		t.Fatal(local, err)
	}
	if len(cfg.Scopes) != 2 {
		t.Fatalf("%d scopes, want the channel and the local work", len(cfg.Scopes))
	}
	for _, s := range cfg.Scopes {
		if !s.FromApp {
			t.Errorf("scope %s is not marked as the app's", s.Key)
		}
	}
}
