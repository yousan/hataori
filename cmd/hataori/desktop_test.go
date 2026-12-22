package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/desktopstate"
)

func TestDesktopChildLifetimePipeCancelsOnlyDaemonAndJoins(t *testing.T) {
	t.Parallel()
	input, launcher := io.Pipe()
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- desktopChild(context.Background(), "isolated-root", input, func(ctx context.Context, root string) int {
			if root != "isolated-root" {
				t.Error("root changed")
			}
			close(started)
			<-ctx.Done()
			return 0
		})
	}()
	<-started
	launcher.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("closed launcher pipe retained daemon or reader")
	}
}

// The launcher hands the child a blocking OS pipe and keeps its end open
// until it stops the daemon. A daemon that fails on its own must still end
// the child, or the launcher never sees the failure.
func TestDesktopChildReturnsWhenDaemonFailsWithLauncherPipeOpen(t *testing.T) {
	t.Parallel()
	for _, delay := range []time.Duration{0, 100 * time.Millisecond, 300 * time.Millisecond} {
		input, launcher := blockingPipe(t)
		t.Cleanup(func() { launcher.Close() }) // only now may the reader see EOF
		done := make(chan error, 1)
		go func() {
			done <- desktopChild(context.Background(), "isolated-root", input, func(context.Context, string) int {
				time.Sleep(delay)
				return 1
			})
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("child failure hidden")
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("daemon failed after %v but the child kept waiting for the launcher's pipe", delay)
		}
	}
}

// blockingPipe returns a pipe whose read end is a blocking descriptor, as the
// child's standard input is. Go's own pipe ends are non-blocking, and closing
// one of those does wake a waiting Read.
func blockingPipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	fd, err := syscall.Dup(int(r.Fd())) // Fd makes the shared description blocking
	r.Close()
	if err != nil {
		w.Close()
		t.Fatal(err)
	}
	return os.NewFile(uintptr(fd), "launcher pipe"), w
}

const desktopChildFixtureEnv = "HATAORI_DESKTOP_CHILD_FIXTURE"

// As the launcher's managed daemon, this test binary runs the real
// `hataori desktop child`, whose `hataori run --native` refuses an instance
// root without a config, and says why on stderr.
func init() {
	if os.Getenv(desktopChildFixtureEnv) == "1" && len(os.Args) > 1 && os.Args[1] == "desktop" {
		os.Exit(desktopMain(context.Background(), os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
}

// A daemon that refuses to start is counted as a failure by the launcher's
// controller and started again once its backoff has passed.
func TestDesktopLauncherRestartsFailedDaemonAfterBackoff(t *testing.T) {
	t.Setenv(desktopChildFixtureEnv, "1")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	now := time.Unix(1_700_000_000, 0)
	var children []desktopstate.Child
	c := &desktopstate.Controller{
		Read: func(context.Context) (desktopstate.Selection, error) {
			return desktopstate.Selection{Intent: desktopstate.Running, Version: "test", Binary: filepath.Clean(binary)}, nil
		},
		Launch: func(_ context.Context, d desktopstate.Selection) (desktopstate.Child, error) {
			child, err := desktopStartChild(d.Binary, root, io.Discard, io.Discard)
			if err == nil {
				children = append(children, child)
			}
			return child, err
		},
		Now: func() time.Time { return now },
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c.Close(ctx)
	})
	ctx := context.Background()
	exited := func() {
		t.Helper()
		select {
		case <-children[len(children)-1].Done():
		case <-time.After(5 * time.Second):
			t.Fatal("the failed daemon's child did not exit while the launcher held its pipe")
		}
	}
	if err := c.Tick(ctx); err != nil || len(children) != 1 {
		t.Fatalf("first start: %v, %d children", err, len(children))
	}
	exited()
	if err := c.Tick(ctx); err != nil || len(children) != 1 {
		t.Fatalf("failure not counted: %v, %d children", err, len(children))
	}
	now = now.Add(time.Second) // within the first backoff
	if err := c.Tick(ctx); err != nil || len(children) != 1 {
		t.Fatalf("restarted before backoff: %v, %d children", err, len(children))
	}
	now = now.Add(2 * time.Second)
	if err := c.Tick(ctx); err != nil || len(children) != 2 {
		t.Fatalf("not restarted after backoff: %v, %d children", err, len(children))
	}
	exited()
}
