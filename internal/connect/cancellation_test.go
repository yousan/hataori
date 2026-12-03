package connect

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Use a short directory name to fit Unix socket paths on every supported OS.
func startAskRunningPeer(t *testing.T, ctx context.Context) (net.Conn, <-chan error) {
	t.Helper()
	dir, err := os.MkdirTemp("", "connect-ipc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "ipc")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	ln.SetDeadline(time.Now().Add(5 * time.Second))
	callCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	c := &conn{opts: Options{Target: "synthetic", Log: io.Discard}, ipc: path}
	go func() { done <- c.askRunning(callCtx); close(done) }()
	// Even a failed assertion or the reverted implementation must be joined.
	var peer net.Conn
	t.Cleanup(func() {
		cancel()
		ln.Close()
		if peer != nil {
			peer.Close()
		}
		<-done
	})
	peer, err = ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	peer.SetDeadline(time.Now().Add(5 * time.Second))
	request, err := bufio.NewReader(peer).ReadString('\n')
	if err != nil || request != reqOpen+"\n" {
		t.Fatalf("request = %q, error = %v", request, err)
	}
	return peer, done
}

func TestAskRunningCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	peer, done := startAskRunningPeer(t, ctx)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context cancellation", err)
		}
	case <-time.After(time.Second):
		t.Fatal("askRunning stayed blocked after context cancellation")
	}
	peer.SetReadDeadline(time.Now().Add(time.Second))
	var b [1]byte
	if n, err := peer.Read(b[:]); n != 0 || err != io.EOF {
		t.Fatalf("cancelled connection read = %d, %v; want EOF", n, err)
	}
}

func TestAskRunningReplies(t *testing.T) {
	for _, delay := range []time.Duration{0, 300 * time.Millisecond} {
		t.Run(delay.String(), func(t *testing.T) {
			peer, done := startAskRunningPeer(t, context.Background())
			if delay > 0 {
				select {
				case err := <-done:
					t.Fatalf("returned before startup completed: %v", err)
				case <-time.After(delay):
				}
			}
			if _, err := io.WriteString(peer, repOK+"\n"); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				t.Fatal("askRunning did not accept an ok reply")
			}
		})
	}
}
