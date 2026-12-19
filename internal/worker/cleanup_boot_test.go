package worker

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/workerproto"
)

// Seed the journal left by a lost host, without starting or signalling a
// process. Only recover(), with the real marker and a different boot, may
// establish gone; the test never assigns that state or invents final status.
func cleanupBootFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, false)
	f.prepare()
	run := f.r.state.Runs[targetKey(f.target)]
	run.State = "running"
	if err := f.r.save(); err != nil {
		t.Fatal(err)
	}
	return f
}

func reopenCleanupBoot(t *testing.T, f *fixture, boot string) {
	t.Helper()
	if err := f.r.Close(); err != nil {
		t.Fatal(err)
	}
	f.options.BootID = func() (string, error) { return boot, nil }
	f.options.checkpoint = nil
	f.open()
}

func TestCleanupPreservesBootLossForWorkspaceTransfer(t *testing.T) {
	for _, lostReply := range []string{"", "end_host_intent", "end_host_complete"} {
		t.Run("lost-"+lostReply, func(t *testing.T) {
			f := cleanupBootFixture(t)
			previous := f.target
			run := f.r.state.Runs[targetKey(previous)]
			identity, boot := run.Identity, run.Boot
			dir, err := f.r.ownedWorkspace(previous, f.workspace)
			if err != nil {
				t.Fatal(err)
			}
			inode, err := os.Stat(dir)
			if err != nil {
				t.Fatal(err)
			}
			soleCopy := filepath.Join(dir, "untracked-work")
			if err := os.WriteFile(soleCopy, []byte("only copy\n"), 0600); err != nil {
				t.Fatal(err)
			}
			checkWork := func() {
				t.Helper()
				now, err := os.Stat(dir)
				if err != nil || !os.SameFile(inode, now) {
					t.Fatalf("cleanup changed workspace identity: %v", err)
				}
				if b, err := os.ReadFile(soleCopy); err != nil || string(b) != "only copy\n" {
					t.Fatalf("cleanup lost untracked work: %q %v", b, err)
				}
			}
			t.Cleanup(checkWork)
			reopenCleanupBoot(t, f, "next-boot")
			run = f.r.state.Runs[targetKey(previous)]
			if !f.r.ready || run.State != "gone" || run.Boot != boot || run.Identity != identity || f.r.ended(run) {
				t.Fatal("boot recovery did not establish distinct boot-loss evidence", run)
			}
			// Exercise exactly the durable operation used by remote-sleeper
			// cleanup. No ticker race, arbitrary sleep or direct end() call.
			cleanup := f.request("end_host", "cleanup-lost-host", &previous, workerproto.Empty{})
			if lostReply == "" {
				if rec := f.receipt(cleanup); rec.State != "complete" {
					t.Fatal(rec)
				}
			} else {
				f.r.options.checkpoint = func(point string) error {
					if point == lostReply {
						return errors.New("isolated lost cleanup reply")
					}
					return nil
				}
				refused(t, f.call(cleanup), "unavailable")
			}
			if run.State != "gone" || run.Boot != boot || run.Identity != identity {
				t.Fatalf("cleanup replaced confirmed boot loss: state=%s boot=%s identity=%s", run.State, run.Boot, run.Identity)
			}
			if _, err := os.Stat(filepath.Join(f.r.hostDir(previous), host.StatusFile)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("cleanup invented final host status", err)
			}
			checkWork()
			if old, err := f.r.ownedWorkspace(previous, f.workspace); err != nil || old != dir {
				t.Fatal("cleanup changed workspace authority", old, err)
			}
			if lostReply != "" {
				reopenCleanupBoot(t, f, "next-boot")
			}
			if rec := f.receipt(cleanup); rec.State != "complete" {
				t.Fatal("cleanup receipt did not survive replay/recovery", rec)
			}
			next := workerproto.Target{Thread: previous.Thread, Session: "next-session", Run: "next-run"}
			if rec := f.receipt(f.request("prepare", "prepare-after-cleanup", &next, workerproto.Prepare{})); rec.State != "complete" {
				t.Fatal(rec)
			}
			bind := f.request("bind_workspace", "bind-after-cleanup", &next, workerproto.BindWorkspace{Previous: previous, Workspace: f.workspace})
			if rec := f.receipt(bind); rec.State != "complete" {
				t.Fatal(rec)
			}
			reopenCleanupBoot(t, f, "next-boot")
			if rec := f.receipt(cleanup); rec.State != "complete" {
				t.Fatal("old cleanup receipt retargeted the new run", rec)
			}
			if rec := f.receipt(f.request("end_host", "cleanup-old-again", &previous, workerproto.Empty{})); rec.State != "complete" {
				t.Fatal("repeated cleanup lost confirmed boot loss", rec)
			}
			stale := previous
			stale.Run = "unregistered-run"
			refused(t, f.call(f.request("end_host", "cleanup-stale", &stale, workerproto.Empty{})), "wrong_target")
			if rec := f.receipt(bind); rec.State != "complete" {
				t.Fatal("transfer receipt did not survive restart", rec)
			}
			if _, err := f.r.ownedWorkspace(previous, f.workspace); err == nil {
				t.Fatal("old run retained workspace authority after transfer")
			}
			if transferred, err := f.r.ownedWorkspace(next, f.workspace); err != nil || transferred != dir {
				t.Fatal("new run did not retain the original workspace", transferred, err)
			}
			if f.r.state.Runs[targetKey(next)].State != "prepared" {
				t.Fatal("old cleanup replay changed the new run")
			}
			checkWork()
		})
	}
}

func TestCleanupDoesNotInventBootLoss(t *testing.T) {
	for _, evidence := range []string{"same-boot", "missing-marker", "wrong-marker"} {
		t.Run(evidence, func(t *testing.T) {
			f := cleanupBootFixture(t)
			boot := "next-boot"
			marker := filepath.Join(f.root, f.r.runDir(f.target), "owner.json")
			switch evidence {
			case "same-boot":
				boot = f.r.boot
			case "missing-marker":
				if err := os.Remove(marker); err != nil {
					t.Fatal(err)
				}
			case "wrong-marker":
				if err := writeState(f.r.root, filepath.Join(f.r.runDir(f.target), "owner.json"), ownerMarker{Version: 1, Binding: f.binding, Target: f.target, Identity: "different-host"}, true); err != nil {
					t.Fatal(err)
				}
			}
			reopenCleanupBoot(t, f, boot)
			run := f.r.state.Runs[targetKey(f.target)]
			if f.r.ready || run.State != "unknown" {
				t.Fatal("unconfirmed recovery gained boot-loss authority", run.State)
			}
			cleanup := f.request("end_host", "unconfirmed-cleanup", &f.target, workerproto.Empty{})
			receipts := len(f.r.state.Receipts)
			refused(t, f.call(cleanup), "not_ready")
			if run.State != "unknown" || len(f.r.state.Receipts) != receipts {
				t.Fatal("refused cleanup changed state or recorded success")
			}
			if _, err := f.r.ownedWorkspace(f.target, f.workspace); err != nil {
				t.Fatal("unconfirmed cleanup lost workspace", err)
			}
		})
	}
}

func TestCleanupEndedWithoutStatusStillRefusesTransfer(t *testing.T) {
	f := cleanupBootFixture(t)
	previous := f.target
	run := f.r.state.Runs[targetKey(previous)]
	// An ended journal assertion alone must not become boot-loss proof.
	run.State = "ended"
	if err := f.r.save(); err != nil {
		t.Fatal(err)
	}
	if rec := f.receipt(f.request("end_host", "cleanup-ended", &previous, workerproto.Empty{})); rec.State != "complete" || run.State != "ended" || f.r.ended(run) {
		t.Fatal("cleanup changed the existing final-status proof requirements", rec, run.State)
	}
	next := workerproto.Target{Thread: previous.Thread, Session: "next-session", Run: "next-run"}
	f.receipt(f.request("prepare", "prepare-ended", &next, workerproto.Prepare{}))
	refused(t, f.call(f.request("bind_workspace", "bind-ended", &next, workerproto.BindWorkspace{Previous: previous, Workspace: f.workspace})), "not_ready")
	if _, err := f.r.ownedWorkspace(previous, f.workspace); err != nil {
		t.Fatal("refused transfer lost original workspace authority", err)
	}
}
