package wire

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func restartRoot(t *testing.T) (string, string) {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "hwr-") // Short enough for macOS Unix sockets.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	path := filepath.Join(root, SocketFile)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	return root, path
}

func restartDaemon(t *testing.T, path string, h hello, handle func(net.Conn, *json.Decoder)) net.Listener {
	t.Helper()
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(5 * time.Second))
				dec := json.NewDecoder(conn)
				var got hello
				if dec.Decode(&got) != nil || got.Token != "test-token" {
					return
				}
				if json.NewEncoder(conn).Encode(h) == nil && handle != nil {
					handle(conn, dec)
				}
			}()
		}
	}()
	return ln
}

func TestDialTokenWaitDuringRestart(t *testing.T) {
	for _, refused := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing", true: "refused"}[refused], func(t *testing.T) {
			root, path := restartRoot(t)
			if refused {
				ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
				if err != nil {
					t.Fatal(err)
				}
				ln.SetUnlinkOnClose(false)
				ln.Close()
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			result := make(chan error, 1)
			go func() {
				c, err := DialTokenWait(ctx, root, "test-token", 2*time.Second)
				if err == nil {
					defer c.Close()
					err = c.call(ctx, "EditFile", nil, nil)
				}
				result <- err
			}()
			select {
			case err := <-result:
				t.Fatalf("returned before the daemon restarted: %v", err)
			case <-time.After(150 * time.Millisecond):
			}
			if refused {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			restartDaemon(t, path, hello{Version: Version}, func(conn net.Conn, dec *json.Decoder) {
				var req request
				if dec.Decode(&req) == nil {
					json.NewEncoder(conn).Encode(response{ID: req.ID})
				}
			})
			if err := <-result; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDialTokenWaitBoundAndCancellation(t *testing.T) {
	root, _ := restartRoot(t)
	for _, canceled := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		wait := 50 * time.Millisecond
		want := context.DeadlineExceeded
		if canceled {
			wait, want = time.Second, context.Canceled
			time.AfterFunc(20*time.Millisecond, cancel)
		}
		start := time.Now()
		_, err := DialTokenWait(ctx, root, "test-token", wait)
		cancel()
		if !errors.Is(err, want) || !strings.Contains(err.Error(), "restarting") || !strings.Contains(err.Error(), "retry the tool call") {
			t.Fatalf("bounded actionable error: %v", err)
		}
		if time.Since(start) > 500*time.Millisecond {
			t.Fatal("ignored the wait bound or cancellation")
		}
	}
	if _, err := DialToken(root, "test-token"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ordinary token clients should still fail immediately: %v", err)
	}
}

func TestDialTokenWaitRefusalsAreNotRetried(t *testing.T) {
	for _, h := range []hello{{Version: Version, Error: "invalid token"}, {Version: "99.0"}} {
		root, path := restartRoot(t)
		restartDaemon(t, path, h, nil)
		start := time.Now()
		_, err := DialTokenWait(context.Background(), root, "test-token", time.Second)
		if err == nil || strings.Contains(err.Error(), "restarting") {
			t.Fatalf("hello refusal: %v", err)
		}
		if time.Since(start) > 500*time.Millisecond {
			t.Fatal("retried a hello refusal")
		}
	}
	root, _ := restartRoot(t)
	_, err := DialTokenWait(context.Background(), root, "", time.Second)
	if err == nil || !strings.Contains(err.Error(), "no token") {
		t.Fatalf("missing credential: %v", err)
	}
	// A non-socket path is a configuration error, not a restart window.
	_, path := restartRoot(t)
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	c := &Client{path: filepath.Join(path, "socket"), dialWait: time.Second}
	start := time.Now()
	conn, _, _, err := c.connect(context.Background())
	if conn != nil || err == nil || strings.Contains(err.Error(), "restarting") || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("non-transient dial error should fail immediately: %v", err)
	}
}

func TestDialTokenWaitReconnectsWithoutReplaying(t *testing.T) {
	root, path := restartRoot(t)
	var requests atomic.Int32
	ln := restartDaemon(t, path, hello{Version: Version}, func(conn net.Conn, dec *json.Decoder) {
		var req request
		if dec.Decode(&req) == nil {
			requests.Add(1)
			// Drop the response after receiving a mutating request.
		}
	})
	c, err := DialTokenWait(context.Background(), root, "test-token", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := c.call(ctx, "EditFile", nil, nil); err == nil {
		t.Fatal("a lost response must fail, not replay the edit")
	}
	if requests.Load() != 1 {
		t.Fatalf("request was replayed: %d", requests.Load())
	}
	<-c.peer.done
	ln.Close()
	result := make(chan error, 1)
	go func() { result <- c.call(ctx, "WriteFile", nil, nil) }()
	select {
	case err := <-result:
		t.Fatalf("reconnect did not wait for restart: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	restartDaemon(t, path, hello{Version: Version}, func(conn net.Conn, dec *json.Decoder) {
		var req request
		if dec.Decode(&req) == nil {
			requests.Add(1)
			json.NewEncoder(conn).Encode(response{ID: req.ID})
		}
	})
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 2 {
		t.Fatalf("want one attempt per call, got %d", requests.Load())
	}
}
