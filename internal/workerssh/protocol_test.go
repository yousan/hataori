package workerssh

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/worker"
	"github.com/yousan/hataori/internal/workerproto"
)

// This peer emits the public worker protocol, not invented agent output. SSH
// still crosses the fixture server and its real private streamlocal forward.
// With refuse, it answers the main's hello as a resident does when Negotiate
// refuses it, instead of sending its own hello.
func (f *sshFixture) replacePeer(change func(*workerproto.Hello, *Observation), wrongID, refuse bool) *atomic.Int32 {
	f.t.Helper()
	queries := new(atomic.Int32)
	if err := f.resident.Close(); err != nil {
		f.t.Fatal(err)
	}
	listener, err := net.Listen("unix", worker.SocketPath(f.remoteRoot))
	if err != nil {
		f.t.Fatal(err)
	}
	if err := os.Chmod(worker.SocketPath(f.remoteRoot), 0600); err != nil {
		f.t.Fatal(err)
	}
	var mu sync.Mutex
	connections := map[net.Conn]bool{}
	var wg sync.WaitGroup
	stopped := false
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			if stopped {
				mu.Unlock()
				c.Close()
				return
			}
			connections[c] = true
			wg.Add(1)
			mu.Unlock()
			go func() {
				defer wg.Done()
				defer func() { c.Close(); mu.Lock(); delete(connections, c); mu.Unlock() }()
				c.SetDeadline(time.Now().Add(3 * time.Second))
				reader := bufio.NewReader(c)
				mainHello, err := reader.ReadBytes('\n')
				if err != nil {
					return
				}
				hello := f.resident.Hello()
				observation := Observation{Health: workerproto.Health{Boot: "boot-fixture", Ready: true, Agents: []workerproto.AgentHealth{}, Telemetry: workerproto.Telemetry{}}, Inventory: workerproto.Inventory{Boot: "boot-fixture", Complete: true, Hosts: []workerproto.HostRecord{}}}
				change(&hello, &observation)
				data, _ := json.Marshal(hello)
				if refuse {
					peer, err := workerproto.DecodeHello(mainHello)
					if err != nil {
						return
					}
					_, err = workerproto.Negotiate(f.binding, hello, peer)
					var refusal *workerproto.VersionRefusal
					if !errors.As(err, &refusal) {
						return
					}
					data, _ = json.Marshal(refusal)
				}
				if _, err := c.Write(append(data, '\n')); err != nil {
					return
				}
				for {
					data, err := reader.ReadBytes('\n')
					if err != nil {
						return
					}
					var request workerproto.Message
					if json.Unmarshal(data, &request) != nil {
						return
					}
					queries.Add(1)
					var body any
					switch request.Op {
					case "health":
						body = observation.Health
					case "inventory":
						body = observation.Inventory
					default:
						return
					}
					raw, _ := json.Marshal(body)
					reply := workerproto.Message{Kind: "reply", ID: request.ID, Binding: f.binding, Op: request.Op, Body: raw}
					if wrongID {
						reply.ID = "wrong-correlation"
					}
					if writeFrame(c, reply) != nil {
						return
					}
				}
			}()
		}
	}()
	f.t.Cleanup(func() {
		mu.Lock()
		stopped = true
		for c := range connections {
			c.Close()
		}
		mu.Unlock()
		listener.Close()
		wg.Wait()
	})
	return queries
}

func TestReadinessRejectsUnverifiedPeer(t *testing.T) {
	cases := []struct {
		name    string
		cause   Cause
		change  func(*workerproto.Hello, *Observation)
		wrongID bool
		refuse  bool   // the worker refuses the main's hello, as a resident does
		peer    string // the worker's version, shown with the main's
	}{
		{"incompatible_major", Protocol, func(h *workerproto.Hello, _ *Observation) { h.Version = "2.0" }, false, false, "2.0"},
		{"worker_refuses_major", Protocol, func(h *workerproto.Hello, _ *Observation) { h.Version = "2.1" }, false, true, "2.1"},
		{"wrong_binding", Binding, func(h *workerproto.Hello, _ *Observation) { h.Binding.Worker = "other-installation" }, false, false, ""},
		{"health_not_ready", Reconciliation, func(_ *workerproto.Hello, o *Observation) { o.Health.Ready = false }, false, false, ""},
		{"incomplete_inventory", Reconciliation, func(_ *workerproto.Hello, o *Observation) { o.Inventory.Complete = false }, false, false, ""},
		{"changed_boot", Reconciliation, func(_ *workerproto.Hello, o *Observation) { o.Inventory.Boot = "other-boot" }, false, false, ""},
		{"unregistered_host", Reconciliation, func(_ *workerproto.Hello, o *Observation) {
			o.Inventory.Hosts = []workerproto.HostRecord{{Target: workerproto.Target{Thread: 9, Session: "other-session", Run: "other-run"}, State: "running"}}
		}, false, false, ""},
		{"wrong_reply_id", Reconciliation, func(*workerproto.Hello, *Observation) {}, true, false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newSSHFixture(t)
			queries := f.replacePeer(tc.change, tc.wrongID, tc.refuse)
			var reconciled atomic.Int32
			cfg := f.config()
			cfg.Reconcile = func(context.Context, Observation) error { reconciled.Add(1); return nil }
			pool := f.pool(Options{BackoffMin: time.Second, BackoffMax: time.Second})
			w, err := pool.Worker(cfg)
			if err != nil {
				t.Fatal(err)
			}
			eventually(t, "specific peer refusal", func() bool { return w.Status().Cause == tc.cause })
			// The master is terminated after the refusal. Preserve its specific cause
			// throughout backoff rather than overwriting it with generic Transport.
			time.Sleep(300 * time.Millisecond)
			if status := w.Status(); status.Ready || status.Cause != tc.cause {
				t.Fatalf("refusal overwritten during teardown: %+v", status)
			}
			if reconciled.Load() != 0 {
				t.Fatal("unverified peer reached main reconciliation")
			}
			if status := w.Status(); status.Peer != tc.peer {
				t.Fatalf("worker version %q, want %q", status.Peer, tc.peer)
			}
			if (tc.cause == Binding || tc.cause == Protocol) && queries.Load() != 0 {
				t.Fatal("binding/version refusal did not precede worker requests")
			}
			_, err = w.Open(context.Background())
			if err == nil {
				t.Fatal("unverified peer admitted session")
			}
			// The runner reports a failed open back to the worker. That must keep
			// the specific cause and, for a major mismatch, both versions.
			// It then reports the session's last read error, usually none, and
			// an operation that failed before the refusal may report late. A
			// binding or protocol refusal survives those; a reconciliation
			// failure, which a retry may clear, takes the later cause.
			for i, f := range []struct {
				err   error
				cause Cause
			}{{fmt.Errorf("remote run: %w", err), tc.cause}, {nil, Transport}, {errors.New("remote read"), Transport}, {fmt.Errorf("remote run: %w", unavailable(Forward)), Forward}} {
				failure := f.err
				w.Fail(failure)
				status := w.Status()
				want := tc.cause
				if i > 0 && tc.cause == Reconciliation {
					want = f.cause
				}
				if status.Ready || status.Cause != want || status.Peer != tc.peer {
					t.Fatalf("runner failure %v replaced the refusal: %+v", failure, status)
				}
			}
			t.Log("ran: real SSH forward; bounded", tc.name, "refusal before main reconciliation or agent launch")
		})
	}
}
