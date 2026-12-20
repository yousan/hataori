package desktopstate

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/proctest"
)

// The test binary is also the session host: `<test binary> host-role <dir>`
// runs host.Run, as `hataori host` does.
func TestMain(m *testing.M) {
	proctest.EndWithTest()
	if len(os.Args) > 2 && os.Args[1] == "host-role" {
		if err := host.Run(os.Args[2]); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// A held or taken-in session keeps a real relay host in its state
// directory. It runs no command and takes no input, and the check must
// accept it without changing it.
func TestHostCompatibilityAcceptsLiveRelayHost(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, rootFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sessions := filepath.Join(s.state.Name(), "sessions")
	if err := os.Mkdir(sessions, 0o700); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(sessions, "1")
	t.Cleanup(func() {
		host.Stop(dir, time.Second, time.Second)
		proctest.Kill(filepath.Join(dir, host.HostPIDFile))
	})
	if _, err := host.Start(host.Command{Path: os.Args[0], Args: []string{"host-role"}}, dir, host.Spec{Relay: true}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if !host.Running(dir) {
		t.Fatal("the relay host is not running")
	}

	if err := s.CheckHosts(ctx); err != nil {
		t.Fatalf("a live relay host of the current version was refused: %v", err)
	}

	// Read-only: the relay still serves, recorded no end, and was told
	// nothing that stops it.
	if !host.Running(dir) {
		t.Fatal("the relay host stopped after the check")
	}
	if _, err := os.Stat(filepath.Join(dir, host.StatusFile)); !os.IsNotExist(err) {
		t.Fatalf("the relay host recorded an end after the check: %v", err)
	}
	c, err := host.Dial(dir)
	if err != nil {
		t.Fatalf("the relay host does not serve after the check: %v", err)
	}
	defer c.Close()
	if _, err := c.RelayCapability(); err != nil {
		t.Fatalf("the relay host does not answer after the check: %v", err)
	}
	if err := s.CheckHosts(ctx); err != nil {
		t.Fatalf("a second check refused the relay host: %v", err)
	}
}

// A live host that proves neither the input capability nor the current
// relay protocol stays refused, and the refusal names what was unproven.
// Only synthetic scratch peers are used.
func TestHostCompatibilityRefusesUnprovenRelay(t *testing.T) {
	answers := map[string]map[string]any{
		// A relay from before the relay protocol: it knows no such request.
		"old-relay": {
			"input-capability": map[string]any{"ok": false, "error": "idempotent input is unsupported by this host"},
			"relay-capability": map[string]any{"ok": false, "error": `unknown operation "relay-capability"`},
		},
		"other-relay-version": {
			"input-capability": map[string]any{"ok": false, "error": "idempotent input is unsupported by this host"},
			"relay-capability": map[string]any{"ok": true, "relay_capability": host.RelayCapability{Version: "relay-v0"}},
		},
		"other-input-version": {
			"input-capability": map[string]any{"ok": true, "input_capability": host.InputCapability{Version: "input-batch-v0", Run: "r"}},
			"relay-capability": map[string]any{"ok": false, "error": "the host is not a relay"},
		},
	}
	for kind, answer := range answers {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			s, err := Open(ctx, rootFixture(t))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			dir := filepath.Join(s.state.Name(), "sessions/1")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, host.SpecFile), []byte(`{"relay":true}`), 0o600); err != nil {
				t.Fatal(err)
			}
			lease, err := os.OpenFile(filepath.Join(dir, host.LockFile), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Close()
			if err := syscall.Flock(int(lease.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
				t.Fatal(err)
			}
			defer syscall.Flock(int(lease.Fd()), syscall.LOCK_UN)
			endpoint := host.ComputedSocketPath(dir)
			ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: endpoint, Net: "unix"})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(endpoint, 0o600); err != nil {
				t.Fatal(err)
			}
			served := make(chan struct{})
			var ops []string
			go func() {
				defer close(served)
				for {
					conn, err := ln.AcceptUnix()
					if err != nil {
						return
					}
					conn.SetDeadline(time.Now().Add(2 * time.Second))
					dec, enc := json.NewDecoder(conn), json.NewEncoder(conn)
					for {
						var request struct {
							Op string `json:"op"`
						}
						if dec.Decode(&request) != nil {
							break
						}
						ops = append(ops, request.Op)
						reply, ok := answer[request.Op]
						if !ok {
							reply = map[string]any{"ok": false, "error": "unexpected"}
						}
						enc.Encode(reply)
					}
					conn.Close()
				}
			}()
			err = s.CheckHosts(ctx)
			ln.Close()
			<-served
			if err == nil {
				t.Fatal("unproven host accepted")
			}
			if !strings.Contains(err.Error(), "relay protocol") || !strings.Contains(err.Error(), "input capability") {
				t.Fatalf("refusal does not say what could not be proven: %v", err)
			}
			for _, op := range ops {
				if op != "input-capability" && op != "relay-capability" {
					t.Fatalf("the check sent %q, not only read-only capability requests", op)
				}
			}
		})
	}
}
