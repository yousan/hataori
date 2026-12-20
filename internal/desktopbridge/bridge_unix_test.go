//go:build unix

package desktopbridge

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"sync"
	"syscall"
	"testing"
	"time"
)

// The helper's standard input is a blocking descriptor that Electron keeps
// open. When the daemon ends the connection, relay must return, whether or not
// the input Read was already waiting, and nothing read afterwards may reach a
// connection.
func TestRelayReturnsWhenPeerEndsWithBlockingInputOpen(t *testing.T) {
	for _, delay := range []time.Duration{0, 100 * time.Millisecond, 300 * time.Millisecond} {
		t.Run(delay.String(), func(t *testing.T) {
			input, electron := blockingPipe(t)
			defer electron.Close()
			client, server := net.Pipe()
			conn := &recordingConn{Conn: client, attempt: make(chan struct{}, 1)}
			var output bytes.Buffer
			done := make(chan error, 1)
			go func() { done <- relay(context.Background(), conn, input, &output) }()
			go func() {
				server.Write([]byte("response"))
				time.Sleep(delay) // lets the input Read block first
				server.Close()
			}()
			select {
			case err := <-done:
				if err != nil || output.String() != "response" {
					t.Fatalf("response or result: %q, %v", output.String(), err)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("peer ended after %v but relay kept waiting for the open input", delay)
			}
			if _, err := electron.Write([]byte("must never replay")); err != nil {
				return // the input was closed before its Read started
			}
			select {
			case <-conn.attempt:
			case <-time.After(2 * time.Second):
				t.Fatal("the late input was never read")
			}
			if written := conn.written(); len(written) != 0 {
				t.Fatalf("input read after the peer ended reached the connection: %q", written)
			}
		})
	}
}

// recordingConn records what reaches the connection and signals each write.
type recordingConn struct {
	net.Conn
	attempt chan struct{}
	mu      sync.Mutex
	got     []byte
}

func (c *recordingConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.mu.Lock()
	c.got = append(c.got, p[:n]...)
	c.mu.Unlock()
	select {
	case c.attempt <- struct{}{}:
	default:
	}
	return n, err
}

func (c *recordingConn) written() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return bytes.Clone(c.got)
}

// blockingPipe returns a pipe whose read end is a blocking descriptor, as the
// helper's standard input is. Go's own pipe ends are non-blocking, and closing
// one of those does wake a waiting Read.
func blockingPipe(t *testing.T) (io.ReadCloser, *os.File) {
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
	return os.NewFile(uintptr(fd), "electron pipe"), w
}
