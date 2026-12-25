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

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/desktopstate"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/relay"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/discord"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
)

// toChange is a surface.ErrMisconfigured whose text is only what to change,
// as a driver's is.
type toChange string

func (e toChange) Error() string        { return string(e) }
func (e toChange) Is(target error) bool { return target == surface.ErrMisconfigured }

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
			// Cut off because hataori ends, which has its own line.
			out.Reset()
			ending, cancel := context.WithCancel(ctx)
			cancel()
			if err := fronts[0].TellOwner(ending, "key", "text"); err == nil || out.Len() > 0 {
				t.Errorf("while hataori ends: error %v, logged %q", err, out.String())
			}
		})
	}
}

// A channel that the desktop app added stands in no config file: nobody is
// told to correct a key of it (#3058).
func TestScopeOfTheDesktopAppNamesNoConfigKey(t *testing.T) {
	storeDriver(t, "from-app", fakesurface.New())
	for _, fromApp := range []bool{false, true} {
		cfg, err := instance.ParseConfig([]byte(`{"owner": "me", "trigger": "!go", "idle": "1h", "adapters": {"a": {}},
			"drivers": {"` + fakeSurface + `": {"id": "from-app"}}, "scopes": [{"key": "c1", "client": "` + fakeSurface + `", "enabled": true}]}`))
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
