package wire

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// stalledHello accepts and reads the client's hello, but sends no reply.
// The next read observes the client's deadline closing the socket, without
// any server close or retry causing that failure.
func stalledHello(t *testing.T, path string) (<-chan error, <-chan error) {
	t.Helper()
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	helloRead, closed := make(chan error, 1), make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			helloRead <- err
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		dec := json.NewDecoder(conn)
		var h hello
		err = dec.Decode(&h)
		if err == nil && (h.Token != "test-token" || h.Version != Version) {
			err = errors.New("unexpected hello identity")
		}
		helloRead <- err
		var req request
		closed <- dec.Decode(&req)
	}()
	return helloRead, closed
}

func TestRestartGraceExpiresDuringHello(t *testing.T) {
	for _, route := range []string{"initial", "reconnect", "stream"} {
		t.Run(route, func(t *testing.T) {
			root, path := restartRoot(t)
			c := &Client{path: path, version: Version, token: "test-token", dialWait: 500 * time.Millisecond}
			if route == "reconnect" {
				ln := restartDaemon(t, path, hello{Version: Version}, nil)
				if err := c.open(context.Background()); err != nil {
					t.Fatal(err)
				}
				<-c.peer.done
				ln.Close()
			}
			helloRead, closed := stalledHello(t, path)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var err error
			switch route {
			case "initial":
				var client *Client
				client, err = DialTokenWait(ctx, root, "test-token", c.dialWait)
				if client != nil {
					client.Close()
				}
			case "reconnect":
				err = c.call(ctx, "EditFile", nil, nil)
			case "stream":
				conn, _, openErr := c.openStream(ctx, "Events", nil)
				err = openErr
				if conn != nil {
					conn.Close()
				}
			}
			if readErr := <-helloRead; readErr != nil {
				t.Fatalf("hello was not delivered before expiry: %v", readErr)
			}
			if closeErr := <-closed; closeErr != io.EOF {
				t.Fatalf("want client close before any request, got %v", closeErr)
			}
			if ctx.Err() != nil {
				t.Fatalf("parent expired instead of restart grace: %v", ctx.Err())
			}
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "daemon may be restarting; could not reconnect; retry the tool call") {
				t.Fatalf("grace expiry needs the restart diagnostic: %v", err)
			}
		})
	}
}

func TestHelloParentCancellation(t *testing.T) {
	for _, mode := range []string{"cancel", "deadline", "no-grace"} {
		t.Run(mode, func(t *testing.T) {
			root, path := restartRoot(t)
			helloRead, closed := stalledHello(t, path)
			wait := time.Second
			want := context.Canceled
			var ctx context.Context
			var cancel context.CancelFunc
			if mode == "deadline" {
				ctx, cancel = context.WithTimeout(context.Background(), 500*time.Millisecond)
				want = context.DeadlineExceeded
			} else {
				ctx, cancel = context.WithCancel(context.Background())
			}
			if mode == "no-grace" {
				wait = 0
			}
			defer cancel()
			result := make(chan error, 1)
			go func() {
				c, err := DialTokenWait(ctx, root, "test-token", wait)
				if c != nil {
					c.Close()
				}
				result <- err
			}()
			if err := <-helloRead; err != nil {
				t.Fatal(err)
			}
			if mode != "deadline" {
				cancel()
			}
			if err := <-result; !errors.Is(err, want) || strings.Contains(err.Error(), "restarting") {
				t.Fatalf("parent cancellation must remain cancellation: %v", err)
			}
			if err := <-closed; err != io.EOF {
				t.Fatalf("want client close without request: %v", err)
			}
		})
	}
}

// The causal control removes only the stalled reply: an answered hello
// completes, while a peer close remains EOF rather than a local grace expiry.
func TestHelloReplyOrPeerClose(t *testing.T) {
	for _, reply := range []bool{true, false} {
		t.Run(map[bool]string{true: "reply", false: "peer-close"}[reply], func(t *testing.T) {
			root, path := restartRoot(t)
			ln, err := net.Listen("unix", path)
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			server := make(chan error, 1)
			go func() {
				conn, err := ln.Accept()
				if err != nil {
					server <- err
					return
				}
				defer conn.Close()
				conn.SetDeadline(time.Now().Add(5 * time.Second))
				var h hello
				err = json.NewDecoder(conn).Decode(&h)
				if err == nil && reply {
					err = json.NewEncoder(conn).Encode(hello{Version: Version})
				}
				server <- err
			}()
			c, err := DialTokenWait(context.Background(), root, "test-token", 500*time.Millisecond)
			if c != nil {
				c.Close()
			}
			if reply && err != nil {
				t.Fatal(err)
			}
			if !reply && (!errors.Is(err, io.EOF) || strings.Contains(err.Error(), "restarting")) {
				t.Fatalf("peer close is not grace expiry: %v", err)
			}
			if err := <-server; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHelloExpiryDoesNotMaskOtherErrors(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	c := &Client{dialWait: time.Second}
	for _, original := range []error{io.EOF, io.ErrUnexpectedEOF, &json.SyntaxError{Offset: 1}} {
		err := c.helloError(context.Background(), ctx, original)
		if !errors.Is(err, original) || strings.Contains(err.Error(), "restarting") {
			t.Fatalf("expiry masked %v: %v", original, err)
		}
	}
}
