package holder

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/proctest"
)

func TestHostLivenessRejectsZombieAndReusedPID(t *testing.T) {
	for _, state := range []string{"live", "zombie", "reused"} {
		for _, status := range []bool{false, true} {
			name := state + "/without-status"
			if status {
				name = state + "/with-status"
			}
			t.Run(name, func(t *testing.T) {
				dir := t.TempDir()
				pid := os.Getpid()
				if state == "zombie" {
					child := exec.Command("true")
					if err := child.Start(); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = child.Wait() })
					pid = child.Process.Pid
					deadline := time.Now().Add(10 * time.Second)
					for !proctest.Ended(pid) {
						if time.Now().After(deadline) {
							t.Fatal("the child did not exit")
						}
						time.Sleep(time.Millisecond)
					}
					if err := syscall.Kill(pid, 0); err != nil {
						t.Fatalf("the unreaped child must still have its PID: %v", err)
					}
				}
				path := filepath.Join(dir, host.HostPIDFile)
				if err := os.WriteFile(path, []byte(strconv.Itoa(pid)), 0o600); err != nil {
					t.Fatal(err)
				}
				if state == "reused" {
					// The PID file predates this still-live process. No
					// process is signalled or adopted from that file.
					old := time.Unix(1, 0)
					if err := os.Chtimes(path, old, old); err != nil {
						t.Fatal(err)
					}
				}
				// A stale socket path must not keep a dead host alive,
				// even when the host recorded its command's end.
				if err := os.WriteFile(filepath.Join(dir, host.SocketFile), nil, 0o600); err != nil {
					t.Fatal(err)
				}
				if status {
					if err := os.WriteFile(filepath.Join(dir, host.StatusFile), []byte(`{"exited":true,"code":0}`), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				want := Running
				if state != "live" {
					want = Gone
					if status {
						want = Exited
					}
				}
				h := &Host{}
				got, err := h.Alive(context.Background(), h.Window(dir))
				if err != nil || got.State != want || (got.Status != nil) != status {
					t.Fatalf("Alive: %+v, %v; want state %v, status %v", got, err, want, status)
				}
			})
		}
	}
}
