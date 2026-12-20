package worker

import (
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/workerproto"
)

// Health re-runs inventory while the resident is unverified. A live owned host
// whose socket accepts but never answers must not use up health's time: the
// reply comes back well within the main's default probe timeout, and the agent
// probes in it are answered rather than left unknown (#1894).
func TestHealthBoundsInventoryRetry(t *testing.T) {
	f := newFixture(t, false)
	f.prepare()
	f.receipt(f.startRequest())
	f.waitReady()

	restore := f.hideSocket()
	if inv := f.inventory(); inv.Complete {
		t.Fatalf("inventory without the host's socket: %+v", inv)
	}
	// The real host still holds its lock; in place of its socket stands one
	// that accepts connections and never replies.
	socket := strings.TrimPrefix(host.HookEnv(f.r.hostDir(f.target)), host.HookEnvVar+"=")
	silent, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	var held []net.Conn
	accepted := make(chan struct{})
	go func() {
		defer close(accepted)
		for {
			c, err := silent.Accept()
			if err != nil {
				return
			}
			held = append(held, c)
		}
	}()

	start := time.Now()
	var h workerproto.Health
	if err := json.Unmarshal(f.call(f.request("health", "", nil, workerproto.Empty{})).Body, &h); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	silent.Close()
	<-accepted
	for _, c := range held {
		c.Close()
	}
	if len(held) == 0 {
		t.Fatal("health did not try the silent host socket")
	}
	if elapsed > time.Second {
		t.Fatalf("health took %v re-running inventory", elapsed)
	}
	if h.Ready {
		t.Fatal("ready while an owned host did not answer")
	}
	if len(h.Agents) != 1 || h.Agents[0].Login == "unknown" {
		t.Fatalf("agent probes ran out of time: %+v", h.Agents)
	}

	restore()
	if !f.healthReady() {
		t.Fatal("first health after reachability returned is still not ready")
	}
}
