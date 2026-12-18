package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/desktopsetup"
	"github.com/yousan/hataori/internal/desktopstate"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/version"
	"github.com/yousan/hataori/internal/wire"
)

func TestDesktopDefaultsUnsafeRootKeepsNativeContext(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &instance.Config{Owner: "retained"}
	before := *cfg
	ctx := context.WithValue(context.Background(), nativeDashboardKey{}, true)
	local, err := desktopConfigureDefaults(ctx, root, cfg)
	if local || err == nil || !strings.Contains(err.Error(), "native dashboard") {
		t.Fatalf("unsafe native root: local=%v err=%v", local, err)
	}
	if !reflect.DeepEqual(cfg, &before) {
		t.Fatal("refused root changed the configuration")
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatal("refused root created state", entries, err)
	}
	info, err := os.Stat(root)
	if err != nil || info.Mode().Perm() != 0o755 {
		t.Fatal("refused root changed its permissions", err)
	}
}

func TestDesktopPrepareReopensRunningRootAndPreservesStoppedIntentAndConfiguration(t *testing.T) {
	ctx, root, s := localTaskFixture(t)
	old := version.Version
	version.Version = "1.0.0"
	t.Cleanup(func() { version.Version = old })
	resources := desktopResourcesFixture(t, filepath.Join(root, "fixture-resources"))
	selected, err := desktopPrepare(ctx, root, resources)
	if err != nil || selected.Intent != desktopstate.Running {
		t.Fatal(selected, err)
	}
	before, err := os.ReadFile(filepath.Join(root, instance.ConfigFile))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := instance.ParseConfig(before)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.People.Owner() != "local" || len(cfg.Drivers) != 0 || len(cfg.Scopes) != 0 || len(cfg.Adapters) != 0 || cfg.LoginRelay || cfg.HostInput || cfg.HostTerminals {
		t.Fatal("defaults invent an external connection", cfg)
	}
	held, err := desktopsetup.Open(root, nil, nil, desktopValidateConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	reopened, err := desktopPrepare(ctx, root, resources)
	if err != nil || reopened != selected {
		t.Fatal("reopen competed with daemon lease", reopened, err)
	}
	if err := s.SetIntent(ctx, desktopstate.Stopped); err != nil {
		t.Fatal(err)
	}
	reopened, err = desktopPrepare(ctx, root, resources)
	if err != nil || reopened.Intent != desktopstate.Stopped {
		t.Fatal("reopen undid Stop", reopened, err)
	}
	after, err := os.ReadFile(filepath.Join(root, instance.ConfigFile))
	if err != nil || string(after) != string(before) {
		t.Fatal("configuration changed", err)
	}
	if _, err := s.ReadLogin(context.Background()); err == nil {
		t.Fatal("opening the window registered login launch")
	}
}

func TestDesktopPrepareRegistrationFailure(t *testing.T) {
	old := version.Version
	version.Version = "1.0.0"
	t.Cleanup(func() { version.Version = old })
	for _, concurrent := range []bool{false, true} {
		name := "empty registration"
		if concurrent {
			name = "concurrent first launch"
		}
		t.Run(name, func(t *testing.T) {
			ctx, root, state := localTaskFixture(t)
			resources := desktopResourcesFixture(t, filepath.Join(root, "fixture-resources"))
			db, err := sql.Open("sqlite", filepath.Join(root, "state", "desktop", "launcher.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			const refusal = "injected registration failure"
			body := ""
			if concurrent {
				// RAISE(FAIL) retains earlier writes in the statement, so the
				// re-read sees a winner without relying on goroutine timing.
				body = `INSERT INTO desired(id,intent,version,binary)
					VALUES(1,'stopped','registered-first',NEW.binary);`
			}
			_, err = db.ExecContext(ctx, `CREATE TRIGGER fail_registration BEFORE INSERT ON desired
				WHEN NOT EXISTS (SELECT 1 FROM desired WHERE id=1)
				BEGIN `+body+` SELECT RAISE(FAIL, '`+refusal+`'); END`)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := state.Read(ctx); !errors.Is(err, sql.ErrNoRows) {
				t.Fatal("fixture already has a registration", err)
			}
			selected, err := desktopPrepare(ctx, root, resources)
			registered, readErr := state.Read(ctx)
			if concurrent {
				if err != nil || readErr != nil || selected != registered || selected.Intent != desktopstate.Stopped || selected.Version != "registered-first" {
					t.Fatalf("concurrent registration changed: selected=%+v registered=%+v err=%v readErr=%v", selected, registered, err, readErr)
				}
				return
			}
			if err == nil || errors.Is(err, sql.ErrNoRows) || !strings.Contains(err.Error(), refusal) {
				t.Fatalf("lost registration error: %v", err)
			}
			if !errors.Is(readErr, sql.ErrNoRows) {
				t.Fatal("failed registration left a selection", registered, readErr)
			}
		})
	}
}

// desktopResourcesFixture writes inert bytes with a matching manifest, so
// prepare can stage them without running anything.
func desktopResourcesFixture(t *testing.T, resources string) string {
	t.Helper()
	if err := os.Mkdir(resources, 0700); err != nil {
		t.Fatal(err)
	}
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x64"
	}
	m := desktopstate.Manifest{Format: 1, Version: version.Version, Commit: strings.Repeat("1", 40), Platform: "darwin", Arch: arch, Schema: store.SchemaVersion(), ControlProtocol: wire.Version, HostCapability: host.InputBatchVersion, Files: map[string]string{}}
	for _, name := range []string{"hataori", "hataori-desktop-transport"} {
		data := []byte("inert bytes, never executed: " + name)
		hash := sha256.Sum256(data)
		m.Files[name] = hex.EncodeToString(hash[:])
		if err := os.WriteFile(filepath.Join(resources, name), data, 0700); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := json.Marshal(m)
	if err := os.WriteFile(filepath.Join(resources, "desktop-manifest.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	return resources
}

// unfinishedDefault1193 writes exactly the files an earlier desktop build left
// when its setup form was closed without finishing (issue #1193).
func unfinishedDefault1193(t *testing.T) (instances, root string) {
	t.Helper()
	parent, err := os.MkdirTemp("/tmp", "desktop-unfinished-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(parent) })
	instances = filepath.Join(parent, "instances")
	root = filepath.Join(instances, "default")
	for _, dir := range []string{instances, root, filepath.Join(root, "config"), filepath.Join(root, "state")} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string][]byte{
		"state/desktop.setup-database":          []byte("hataori desktop setup database v1\n"),
		"state/desktop.setup-database-complete": []byte("hataori desktop setup database v1\n"),
		"state/hataori.db":                      make([]byte, 544768),
		"state/lock":                            nil,
		"state/native-http.lock":                nil,
		"state/native-http.json":                []byte(`{"version":"hataori 0.0.0-dev.fcfd034b","format":1}`),
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(root, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return instances, root
}

func TestDesktopPrepareSetsAsideAnEarlierBuildsUnfinishedDefaultAndStartsFresh(t *testing.T) {
	old := version.Version
	version.Version = "1.0.0"
	t.Cleanup(func() { version.Version = old })
	instances, root := unfinishedDefault1193(t)
	resources := desktopResourcesFixture(t, filepath.Join(instances, "..", "resources"))
	selected, err := desktopPrepare(context.Background(), root, resources)
	if err != nil || selected.Intent != desktopstate.Running {
		t.Fatal("first launch is a dead end:", selected, err)
	}
	if _, err := os.Stat(filepath.Join(root, instance.ConfigFile)); err != nil {
		t.Fatal("no fresh default was created", err)
	}
	entries, err := os.ReadDir(instances)
	if err != nil || len(entries) != 2 {
		t.Fatal("expected the fresh default and one set-aside directory", entries, err)
	}
	var aside string
	for _, e := range entries {
		if e.Name() != "default" {
			aside = filepath.Join(instances, e.Name())
		}
	}
	if !strings.HasPrefix(filepath.Base(aside), "default.unfinished-") {
		t.Fatal("the old directory has no dated name", aside)
	}
	if info, err := os.Stat(filepath.Join(aside, "state", "hataori.db")); err != nil || info.Size() != 544768 {
		t.Fatal("the old database was not kept", err)
	}
	// Reopening the fresh default never sets it aside again.
	if _, err := desktopPrepare(context.Background(), root, resources); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(instances); len(entries) != 2 {
		t.Fatal("a configured, registered default was moved", entries)
	}
}

func TestDesktopPrepareRefusesAnUnfinishedLookingDefaultThatHoldsConfiguration(t *testing.T) {
	old := version.Version
	version.Version = "1.0.0"
	t.Cleanup(func() { version.Version = old })
	instances, root := unfinishedDefault1193(t)
	config := filepath.Join(root, instance.ConfigFile)
	if err := os.WriteFile(config, []byte(`{"owner":"someone"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	resources := desktopResourcesFixture(t, filepath.Join(instances, "..", "resources"))
	if _, err := desktopPrepare(context.Background(), root, resources); err == nil {
		t.Fatal("a root with configuration was adopted")
	}
	if data, err := os.ReadFile(config); err != nil || string(data) != `{"owner":"someone"}` {
		t.Fatal("configuration changed", err)
	}
	if entries, _ := os.ReadDir(instances); len(entries) != 1 {
		t.Fatal("a root with configuration was moved", entries)
	}
}
