package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/desktopstate"
)

func desktopLogFixture(t *testing.T) (string, *desktopstate.State) {
	t.Helper()
	// A private root, as the desktop app creates it.
	root, err := os.MkdirTemp("/tmp", "desktop-log-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	if root, err = filepath.EvalSymlinks(root); err != nil {
		t.Fatal(err)
	}
	s, err := desktopstate.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return root, s
}

func readDesktopLog(t *testing.T, root, name string) string {
	t.Helper()
	path := filepath.Join(root, "state", "log", name)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("%s is %v, not private", name, info.Mode().Perm())
	}
	dir, err := os.Stat(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if dir.Mode().Perm() != 0o700 {
		t.Fatalf("state/log is %v, not private", dir.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A daemon that refuses to start says why on stderr. That reason, and its
// exit status, must be readable afterwards instead of being discarded.
func TestDesktopManagedDaemonOutputReachesPrivateLog(t *testing.T) {
	t.Setenv(desktopChildFixtureEnv, "1")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root, s := desktopLogFixture(t)
	output, err := s.OpenLog("daemon.log")
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	events, err := s.OpenLog("launcher.log")
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	// The instance root has no config: the real `hataori desktop child`
	// refuses it on stderr and exits.
	child, err := desktopStartChild(binary, root, output, events)
	if err != nil {
		t.Fatal(err)
	}
	defer child.Stop()
	select {
	case <-child.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the refusing daemon did not exit")
	}
	if got := readDesktopLog(t, root, "daemon.log"); !strings.Contains(got, "Desktop operation refused") {
		t.Fatalf("daemon stderr missing from its log: %q", got)
	}
	if got := readDesktopLog(t, root, "launcher.log"); !strings.Contains(got, "managed daemon ended: exit status") {
		t.Fatalf("daemon exit status missing from the launcher log: %q", got)
	}
}

type desktopFailedChild struct{ done chan struct{} }

func (c desktopFailedChild) Stop() error           { return nil }
func (c desktopFailedChild) Done() <-chan struct{} { return c.done }

// When the launcher gives up restarting a daemon that keeps failing, the
// reason must reach its log, not only its discarded stderr.
func TestDesktopLauncherLogsWhyItStopsRestarting(t *testing.T) {
	t.Parallel()
	root, s := desktopLogFixture(t)
	events, err := s.OpenLog("launcher.log")
	if err != nil {
		t.Fatal(err)
	}
	defer events.Close()
	now := time.Unix(1_700_000_000, 0)
	c := &desktopstate.Controller{
		Read: func(context.Context) (desktopstate.Selection, error) {
			return desktopstate.Selection{Intent: desktopstate.Running, Version: "test", Binary: "/isolated/bin/test/hataori"}, nil
		},
		Launch: func(context.Context, desktopstate.Selection) (desktopstate.Child, error) {
			done := make(chan struct{})
			close(done) // exits at once
			return desktopFailedChild{done: done}, nil
		},
		Now: func() time.Time { now = now.Add(time.Minute); return now }, // every backoff has passed
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = desktopSupervise(ctx, c, events, time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "repeated daemon failure") {
		t.Fatalf("launcher did not give up: %v", err)
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatal("launcher kept restarting")
	}
	if got := readDesktopLog(t, root, "launcher.log"); !strings.Contains(got, "launcher stopped: desktop: repeated daemon failure; explicit intervention required") {
		t.Fatalf("stop reason missing from the launcher log: %q", got)
	}
}
