package worker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/workerproto"
)

func (f *fixture) inventory() workerproto.Inventory {
	f.t.Helper()
	var inv workerproto.Inventory
	if err := json.Unmarshal(f.call(f.request("inventory", "", nil, workerproto.Empty{})).Body, &inv); err != nil {
		f.t.Fatal(err)
	}
	return inv
}

func (f *fixture) healthReady() bool {
	f.t.Helper()
	var h workerproto.Health
	if err := json.Unmarshal(f.call(f.request("health", "", nil, workerproto.Empty{})).Body, &h); err != nil {
		f.t.Fatal(err)
	}
	return h.Ready
}

// hideSocket moves the fixture's own host socket aside, so an inventory cannot
// reach the host, and returns the function that puts it back.
func (f *fixture) hideSocket() (restore func()) {
	f.t.Helper()
	socket := strings.TrimPrefix(host.HookEnv(f.r.hostDir(f.target)), host.HookEnvVar+"=")
	if err := os.Rename(socket, socket+".aside"); err != nil {
		f.t.Fatal(err)
	}
	restored := false
	restore = func() {
		if !restored {
			restored = true
			if err := os.Rename(socket+".aside", socket); err != nil {
				f.t.Fatal(err)
			}
		}
	}
	f.t.Cleanup(restore)
	return restore
}

var otherTarget = workerproto.Target{Thread: 8, Session: "session-other", Run: "run-other"}

// An inventory that cannot reach a running host makes the resident refuse
// new work; a later complete inventory that verifies the host running makes
// it ready again, without a restart (#1421).
func TestInventoryRecoversReadinessAfterTransientFailure(t *testing.T) {
	f := newFixture(t, false)
	f.prepare()
	f.receipt(f.startRequest())
	f.waitReady()

	restore := f.hideSocket()
	if inv := f.inventory(); inv.Complete || len(inv.Hosts) != 1 || inv.Hosts[0].State != "unknown" {
		t.Fatalf("inventory without the host's socket: %+v", inv)
	}
	if f.healthReady() {
		t.Fatal("ready while an owned host could not be checked")
	}
	refused(t, f.call(f.request("prepare", "prepare-during", &otherTarget, workerproto.Prepare{})), "not_ready")

	restore()
	// Main asks health first and never requests inventory while health is
	// not ready. Recovery must happen on this first probe, without reopening.
	if !f.healthReady() {
		t.Fatal("main's first health probe after reachability returned is still not ready")
	}
	if inv := f.inventory(); !inv.Complete || len(inv.Hosts) != 1 || inv.Hosts[0].State != "running" {
		t.Fatalf("inventory with the host's socket back: %+v", inv)
	}
	if !f.healthReady() {
		t.Fatal("not ready after a complete inventory verified the host running")
	}
	if rec := f.receipt(f.request("prepare", "prepare-after", &otherTarget, workerproto.Prepare{})); rec.State != "complete" {
		t.Fatalf("prepare for another thread after the recovery: %+v", rec)
	}
}

// An inventory that still cannot verify the host keeps the resident from
// new work.
func TestInventoryStillUnresolvedKeepsRefusing(t *testing.T) {
	f := newFixture(t, false)
	f.prepare()
	f.receipt(f.startRequest())
	f.waitReady()

	f.hideSocket()
	for range 2 {
		if inv := f.inventory(); inv.Complete {
			t.Fatalf("inventory without the host's socket: %+v", inv)
		}
	}
	if f.healthReady() {
		t.Fatal("ready while the host is still unresolved")
	}
	refused(t, f.call(f.request("prepare", "prepare-unresolved", &otherTarget, workerproto.Prepare{})), "not_ready")
}

// An inventory that found a host ended but could not commit that to the
// journal keeps the resident from new work, also once a later inventory is
// complete: only recovery at the resident's start reconciles the journal.
func TestInventoryFailedCommitKeepsRefusing(t *testing.T) {
	f := newFixture(t, false)
	f.prepare()
	f.receipt(f.startRequest())
	f.waitReady()
	f.receipt(f.input("exit", "exit-input"))
	eventually(t, "owned final status", func() bool { return f.r.ended(f.r.state.Runs[targetKey(f.target)]) })

	journal := filepath.Join(f.root, journalFile)
	if err := os.Chmod(journal, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(journal, 0o600) })
	if inv := f.inventory(); inv.Complete || len(inv.Hosts) != 1 || inv.Hosts[0].State != "unknown" {
		t.Fatalf("inventory whose commit failed: %+v", inv)
	}
	if err := os.Chmod(journal, 0o600); err != nil {
		t.Fatal(err)
	}
	f.inventory()
	if f.healthReady() {
		t.Fatal("ready after an inventory could not commit what it found")
	}
	refused(t, f.call(f.request("prepare", "prepare-uncommitted", &otherTarget, workerproto.Prepare{})), "not_ready")
}
