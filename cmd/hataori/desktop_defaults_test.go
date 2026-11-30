package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
	resources := filepath.Join(root, "fixture-resources")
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
