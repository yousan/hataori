package workerssh

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/worker"
	"github.com/yousan/hataori/internal/workerproto"
)

func TestReadinessHostProcess(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "readiness-host" {
		return
	}
	if err := host.Run(os.Args[len(os.Args)-1]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

// This calls the production main probe, including its health-before-inventory
// gate, against a real resident and owned host. Only SSH establishment is
// omitted: the generation's forward points at the fixture's resident socket.
// It keeps the default probe timeout: a resident that took longer to report
// an unreachable host would be blamed on the forward, not reconciliation
// (#1894).
func TestMainProbeRecoversResidentReadiness(t *testing.T) {
	root := filepath.Join(t.TempDir(), "worker")
	binding, err := worker.Initialize(root, "main-recovery")
	if err != nil {
		t.Fatal(err)
	}
	command := host.Command{Path: os.Args[0], Args: []string{"-test.run=^TestReadinessHostProcess$", "--", "readiness-host"}, Env: []string{}}
	opts := worker.Options{Config: &worker.Config{}, HostCommand: command, BootID: func() (string, error) { return "boot-recovery", nil }}
	resident, err := worker.Open(root, binding, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resident.Close() })
	target := workerproto.Target{Thread: 1, Session: "session-recovery", Run: "run-recovery"}
	protocol, err := workerproto.Negotiate(binding, resident.Hello(), resident.Hello())
	if err != nil {
		t.Fatal(err)
	}
	request, err := workerproto.Encode(workerproto.Message{Kind: "request", ID: "prepare-recovery", Key: "prepare-recovery", Op: "prepare", Binding: binding, Target: &target, Body: json.RawMessage(`{"policy":[]}`)})
	if err != nil {
		t.Fatal(err)
	}
	if reply := resident.Dispatch(context.Background(), protocol, request); reply.Kind != "reply" {
		t.Fatalf("prepare: %s", reply.Body)
	}
	if err := resident.Close(); err != nil {
		t.Fatal(err)
	}
	// Seed only this fixture's prepared run as a running relay host. The
	// registration, target and owner identity came from real worker dispatch;
	// host.Start supplies real socket/lock/status behavior without an agent.
	journal := filepath.Join(root, "state/worker/journal.json")
	data, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]json.RawMessage
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	var runs map[string]map[string]json.RawMessage
	if err := json.Unmarshal(state["runs"], &runs); err != nil || len(runs) != 1 {
		t.Fatalf("prepared runs: %v %v", runs, err)
	}
	var dir, identity string
	for key, run := range runs {
		dir = filepath.Join(root, "state/sessions", key)
		if err := json.Unmarshal(run["identity"], &identity); err != nil {
			t.Fatal(err)
		}
		run["state"] = json.RawMessage(`"running"`)
	}
	state["runs"], err = json.Marshal(runs)
	if err != nil {
		t.Fatal(err)
	}
	data, err = json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	writePrivate(t, journal, data)
	if _, err := host.Start(command, dir, host.Spec{Identity: identity, Relay: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := host.DialIdentity(context.Background(), dir, identity)
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		c.Deadline(time.Now().Add(5 * time.Second))
		if _, err := c.End(50*time.Millisecond, 50*time.Millisecond); err != nil {
			t.Error(err)
		}
		eventually(t, "owned relay host exit", func() bool { return !host.Running(dir) })
	})
	resident, err = worker.Open(root, binding, opts)
	if err != nil {
		t.Fatal(err)
	}
	socket, err := resident.Listen()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- resident.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		resident.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	g := &generation{forward: socket, ended: make(chan struct{}), streams: map[*Stream]bool{}}
	reconciled := 0
	w := &Worker{ctx: ctx, current: g, wake: make(chan struct{}, 1), options: Options{ProbeTimeout: DefaultProbeTimeout}, config: Config{
		Binding:  binding,
		Expected: func(context.Context) ([]workerproto.Target, error) { return []workerproto.Target{target}, nil },
		Reconcile: func(_ context.Context, observation Observation) error {
			if !observation.Health.Ready || !observation.Inventory.Complete || len(observation.Inventory.Hosts) != 1 || observation.Inventory.Hosts[0].State != "running" {
				t.Errorf("uncertain session reached main reconciliation: %+v", observation)
			}
			reconciled++
			return nil
		},
	}}
	if err := w.probeContext(ctx, g); err != nil || reconciled != 1 {
		t.Fatalf("initial real main probe: %v, reconciled=%d", err, reconciled)
	}
	hostSocket := host.SocketPath(dir)
	if err := os.Rename(hostSocket, hostSocket+".held"); err != nil {
		t.Fatal(err)
	}
	restored := false
	restore := func() {
		if !restored {
			if err := os.Rename(hostSocket+".held", hostSocket); err != nil {
				t.Fatal(err)
			}
			restored = true
		}
	}
	t.Cleanup(restore)
	if err := w.probeContext(ctx, g); errorCause(err) != Reconciliation || reconciled != 1 {
		t.Fatalf("failed inventory reached reconciliation: %v, reconciled=%d", err, reconciled)
	}
	if err := w.probeContext(ctx, g); errorCause(err) != Reconciliation || reconciled != 1 {
		t.Fatalf("still-unreachable host reached reconciliation: %v, reconciled=%d", err, reconciled)
	}
	restore()
	if err := w.probeContext(ctx, g); err != nil || reconciled != 2 {
		t.Fatalf("first main probe after reachability restoration: %v, reconciled=%d", err, reconciled)
	}
}
