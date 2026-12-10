package worker

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/workerproto"
)

// Reuse real host output, holding its status and lock at the same exit
// boundary as TestEndWaitsForExitingHostStatus. No invented status can prove
// that the resident owns an ended host.
func TestInventoryWaitsForExitingHostStatus(t *testing.T) {
	for _, outcome := range []string{"recorded", "lost", "still_locked"} {
		t.Run(outcome, func(t *testing.T) {
			f := newFixture(t, false)
			f.prepare()
			f.receipt(f.startRequest())
			f.waitReady()
			run := f.r.state.Runs[targetKey(f.target)]
			f.receipt(f.input("exit", "exit-input"))
			eventually(t, "owned final status", func() bool { return f.r.ended(run) })
			dir := f.r.hostDir(f.target)
			status := filepath.Join(dir, host.StatusFile)
			held := status + ".held"
			if err := os.Rename(status, held); err != nil {
				t.Fatal(err)
			}
			restored := false
			restore := func() {
				if !restored {
					if err := os.Rename(held, status); err != nil {
						t.Fatal(err)
					}
					restored = true
				}
			}
			t.Cleanup(restore)
			lock, err := os.OpenFile(filepath.Join(dir, host.LockFile), os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			released := false
			release := func() {
				if !released {
					unix.Flock(int(lock.Fd()), unix.LOCK_UN)
					lock.Close()
					released = true
				}
			}
			t.Cleanup(release)
			eventually(t, "the exited host's lock", func() bool {
				return unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) == nil
			})
			if f.r.ended(run) || !host.Running(dir) || run.State != "running" {
				t.Fatal("did not establish the socket-exit/status-write window")
			}
			waited := false
			f.r.options.checkpoint = func(point string) error {
				if point == "end_host_exit_wait" {
					waited = true
					if outcome == "recorded" {
						restore()
					}
					if outcome != "still_locked" {
						release()
					}
				}
				return nil
			}
			start := time.Now()
			inv := f.inventory()
			if elapsed := time.Since(start); elapsed > hostExitWait+time.Second {
				t.Fatalf("inventory exceeded the bounded exit wait: %v", elapsed)
			}
			if len(inv.Hosts) != 1 {
				t.Fatalf("inventory: %+v", inv)
			}
			if outcome != "recorded" {
				if inv.Complete || inv.Hosts[0].State != "unknown" || run.State != "running" {
					t.Fatalf("unproven exit became authoritative: %+v, run=%s", inv, run.State)
				}
				refused(t, f.call(f.request("end_host", "end-unproven", &f.target, workerproto.Empty{})), "not_ready")
				if !waited {
					t.Fatal("inventory did not reconcile the bounded exit window")
				}
				return
			}
			if !inv.Complete || inv.Hosts[0].State != "ended" || run.State != "ended" || !waited {
				t.Fatalf("inventory in exit window: %+v run=%s waited=%v", inv, run.State, waited)
			}
			if !f.healthReady() {
				t.Fatal("verified exit left the resident not ready")
			}
			if rec := f.receipt(f.request("end_host", "end-after-inventory", &f.target, workerproto.Empty{})); rec.State != "complete" {
				t.Fatalf("end after inventory without a resident restart: %+v", rec)
			}
		})
	}
}
