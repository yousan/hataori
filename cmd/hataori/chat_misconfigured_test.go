package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/desktopsetup"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/surface"
	chatfake "github.com/yousan/hataori/internal/surface/fake"
	"github.com/yousan/hataori/internal/wire"
)

// refusingSurface is a chat service that does not take its settings.
const refusingSurface = "refusing"

func init() {
	if err := surface.Register(refusingSurface, func(*os.Root, []byte) (surface.Driver, error) {
		d := chatfake.New()
		d.Fail(chatfake.OpRun, 1, fmt.Errorf("put the token right: %w", surface.ErrMisconfigured))
		return d, nil
	}); err != nil {
		panic(err)
	}
}

func storeDriver(t *testing.T, id string, d *chatfake.Driver) {
	drivers.Store(id, d)
	t.Cleanup(func() { drivers.Delete(id) })
}

// A chat service that does not take its settings ends the daemon only when
// nothing else would go on: with another chat service, and in the desktop
// app with its local work, the daemon serves on (#3053).
func TestMisconfiguredChatService(t *testing.T) {
	for name, c := range map[string]struct {
		desktop bool
		drivers []string
		ends    bool
	}{
		"the only one":            {drivers: []string{refusingSurface}, ends: true},
		"beside another one":      {drivers: []string{refusingSurface, fakeSurface}},
		"beside the desktop work": {drivers: []string{refusingSurface}, desktop: true},
	} {
		t.Run(name, func(t *testing.T) {
			parent, err := os.MkdirTemp("/tmp", "misconfigured-") // short, for the sockets
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(parent) })
			r, err := desktopsetup.LocalRoot(filepath.Join(parent, "default"))
			if err != nil {
				t.Fatal(err)
			}
			root := r.Name()
			r.Close()
			drivers, scopes := map[string]any{}, []map[string]any{}
			for _, d := range c.drivers {
				drivers[d] = struct{}{}
				if d == fakeSurface { // its factory takes a driver a test made
					id := parent
					storeDriver(t, id, chatfake.New())
					drivers[d] = map[string]any{"ID": id}
				}
				scopes = append(scopes, map[string]any{"key": d + "-scope", "client": d, "enabled": true})
			}
			b, _ := json.Marshal(map[string]any{
				"owner": "owner", "trigger": "!go", "idle": "1h", "holder": instance.HolderHost,
				"scopes": scopes, "drivers": drivers,
				"adapters": map[string]any{fake.Name: fake.Config{Command: []string{os.Args[0], "fake"}}},
			})
			if err := os.MkdirAll(filepath.Join(root, "config"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, instance.ConfigFile), b, 0o600); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithCancel(context.Background())
			if c.desktop {
				ctx = context.WithValue(ctx, nativeDashboardKey{}, true)
			}
			var mu sync.Mutex
			var log strings.Builder
			logged := func() string { mu.Lock(); defer mu.Unlock(); return log.String() }
			done := make(chan struct{})
			var ran error
			go func() {
				defer close(done)
				ran = daemon(ctx, root, lockedWriter{&mu, io.Writer(&log)})
			}()
			defer func() { cancel(); <-done; killSessions(root) }()

			deadline := time.After(20 * time.Second)
			if c.ends {
				select {
				case <-done:
					if !errors.Is(ran, surface.ErrMisconfigured) {
						t.Fatalf("the daemon ended with %v", ran)
					}
				case <-deadline:
					t.Fatalf("the daemon did not end:\n%s", logged())
				}
				return
			}
			const gone = "this chat service is not used until it is fixed"
			for !strings.Contains(logged(), gone) {
				select {
				case <-done:
					t.Fatalf("the daemon ended with %v:\n%s", ran, logged())
				case <-deadline:
					t.Fatalf("not logged: %s\n%s", gone, logged())
				case <-time.After(10 * time.Millisecond):
				}
			}
			// It serves on: what ends it would have by now.
			select {
			case <-done:
				t.Fatalf("the daemon ended with %v:\n%s", ran, logged())
			case <-time.After(200 * time.Millisecond):
			}
			conn, err := wire.Dial(root)
			if err != nil {
				t.Fatalf("the daemon does not serve: %v\n%s", err, logged())
			}
			conn.Close()
		})
	}
}
