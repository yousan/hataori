package worker

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/workerproto"
)

// host.Run closes and removes its socket, writes the final status, and only
// then releases its lock. An end request between those steps (#1547) finds
// no socket and no status yet. The fixture's real fake-agent host exits on
// its own; its actual status is then held back and its lock held, which is
// that window, until the end request is waiting in it.
func TestEndWaitsForExitingHostStatus(t *testing.T) {
	for _, outcome := range []string{"recorded", "lost"} {
		t.Run(outcome, func(t *testing.T) { endInExitWindow(t, outcome) })
	}
}

func endInExitWindow(t *testing.T, outcome string) {
	f := newFixture(t, false)
	f.prepare()
	if rec := f.receipt(f.startRequest()); rec.State != "complete" {
		t.Fatal(rec)
	}
	f.waitReady()
	previous := f.target
	run := f.r.state.Runs[targetKey(previous)]
	dir, err := f.r.ownedWorkspace(previous, f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "untracked-work")
	if err := os.WriteFile(marker, []byte("the only copy of this work\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if b, err := os.ReadFile(marker); err != nil || string(b) != "the only copy of this work\n" {
			t.Errorf("end lost untracked work: %q, %v", b, err)
		}
	})
	f.receipt(f.input("exit", "exit-input"))
	eventually(t, "owned final status", func() bool { return f.r.ended(run) })
	if run.State != "running" {
		t.Fatal("journal already ended the run", run.State)
	}

	hostDir := f.r.hostDir(previous)
	status := filepath.Join(hostDir, host.StatusFile)
	held := status + ".held"
	if err := os.Rename(status, held); err != nil {
		t.Fatal(err)
	}
	restore := func() {
		if err := os.Rename(held, status); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Error(err)
		}
	}
	t.Cleanup(restore)
	lock, err := os.OpenFile(filepath.Join(hostDir, host.LockFile), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	released := false
	release := func() {
		if !released {
			released = true
			unix.Flock(int(lock.Fd()), unix.LOCK_UN)
			lock.Close()
		}
	}
	t.Cleanup(release)
	// The status precedes the real host's unlock; take the lock once it is
	// released, as the host held it a moment before.
	eventually(t, "the exited host's lock", func() bool {
		return unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil
	})
	if f.r.ended(run) || !host.Running(hostDir) {
		t.Fatal("did not establish the exit window")
	}

	waited := false
	f.r.options.checkpoint = func(point string) error {
		if point != "end_host_exit_wait" || waited {
			return nil
		}
		waited = true
		if outcome == "recorded" {
			restore() // the host writes its status, then releases its lock
		}
		release()
		return nil
	}
	m := f.request("end_host", "end-in-exit-window", &previous, workerproto.Empty{})
	if outcome == "lost" {
		// A host gone without a status proves nothing: still refused.
		refused(t, f.call(m), "unavailable")
		if !waited || run.State != "running" {
			t.Fatal("lost host was not refused after its wait", waited, run.State)
		}
		if _, ok := f.r.state.Receipts[receiptKey(previous, "end_host", m.Key)]; ok {
			t.Fatal("refused end recorded an intent")
		}
		return
	}
	if rec := f.receipt(m); rec.State != "complete" || run.State != "ended" || !waited {
		t.Fatalf("end in the exit window: receipt=%s run=%s waited=%v", rec.State, run.State, waited)
	}
	f.r.options.checkpoint = nil
	next := workerproto.Target{Thread: previous.Thread, Session: "replacement-session", Run: "replacement-run"}
	if rec := f.receipt(f.request("prepare", "prepare-replacement", &next, workerproto.Prepare{Policy: []string{}})); rec.State != "complete" {
		t.Fatal(rec)
	}
	if rec := f.receipt(f.request("bind_workspace", "bind-replacement", &next, workerproto.BindWorkspace{Previous: previous, Workspace: f.workspace})); rec.State != "complete" {
		t.Fatal(rec)
	}
	if nextDir, err := f.r.ownedWorkspace(next, f.workspace); err != nil || nextDir != dir {
		t.Fatalf("replacement did not inherit the workspace: %q %v", nextDir, err)
	}
}
