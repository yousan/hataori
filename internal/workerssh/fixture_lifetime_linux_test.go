package workerssh

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/proctest"
)

func TestDisposableSSHFixtureRun(t *testing.T) {
	dir := os.Getenv(fixtureLifetimeEnv)
	if dir == "" {
		t.Skip("only used by the disposable fixture lifetime check")
	}
	t.Cleanup(func() { writePrivate(t, filepath.Join(dir, "cleanup-ran"), []byte("yes")) })
	f := newSSHFixture(t)
	w := f.ready(f.pool(Options{}), f.config())
	stream, err := w.Open(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	roundTrip(t, stream, request(f.binding, "health", "lifetime-health", nil))
	w.mu.Lock()
	client := w.current.command.Process.Pid
	clientDir := w.current.dir
	w.mu.Unlock()
	writePrivate(t, filepath.Join(dir, "client-dir"), []byte(clientDir))
	writePrivate(t, filepath.Join(dir, "client.pid"), []byte(strconv.Itoa(client)))
	daemon, ok := proctest.PID(filepath.Join(f.dir, "server.pid"))
	if !ok {
		t.Fatal("cannot identify fixture daemon")
	}
	writePrivate(t, filepath.Join(dir, "daemon.pid"), []byte(strconv.Itoa(daemon)))
	pids := []int{f.server.Process.Pid, daemon}
	// Record the real daemon's live connection descendants, not only its
	// listener. The client stays connected when the owning run is killed.
	for i := 1; i < len(pids); i++ {
		pids = append(pids, fixtureChildren(t, pids[i])...)
	}
	if len(pids) < 3 {
		t.Fatal("fixture has no live sshd connection descendant")
	}
	for _, pid := range fixtureChildren(t, f.server.Process.Pid) {
		if pid != daemon {
			pids = append(pids, pid) // EndWithTest lifetime helper, too.
		}
	}
	for i, pid := range pids {
		writePrivate(t, filepath.Join(dir, fmt.Sprintf("owned-%d.pid", i)), []byte(strconv.Itoa(pid)))
		if proctest.Ended(pid) {
			t.Fatalf("fixture process %d already ended", pid)
		}
	}
	writePrivate(t, filepath.Join(dir, "ready"), []byte("yes"))
	for {
		if _, err := os.Stat(filepath.Join(dir, "finish")); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func fixtureChildren(t *testing.T, parent int) []int {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	var children []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if err != nil {
			continue
		}
		end := strings.LastIndexByte(string(b), ')')
		if end < 0 {
			continue
		}
		fields := strings.Fields(string(b[end+1:]))
		if len(fields) < 2 {
			continue
		}
		ppid, _ := strconv.Atoi(fields[1])
		if ppid == parent && !proctest.Ended(pid) {
			children = append(children, pid)
		}
	}
	return children
}

func TestSSHFixtureEndsWithItsTestRun(t *testing.T) {
	sentinel := exec.Command("sleep", "120")
	if err := sentinel.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sentinel.Process.Kill(); sentinel.Wait() })
	for _, mode := range []string{"cleanup", "killed"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			log, err := os.Create(filepath.Join(dir, "run.log"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { log.Close() })
			run := exec.Command(os.Args[0], "-test.run=^TestDisposableSSHFixtureRun$", "-test.timeout=90s")
			run.Env = append(os.Environ(), fixtureLifetimeEnv+"="+dir, "TMPDIR="+dir)
			run.Stdout, run.Stderr = log, log
			if err := run.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			var runErr error
			go func() { runErr = run.Wait(); close(done) }()
			t.Cleanup(func() {
				run.Process.Kill()
				<-done
				// The guardian needs daemon.pid until its cleanup has finished.
				// Let it run first; only then apply identity-checked fallbacks.
				guardian, haveGuardian := proctest.PID(filepath.Join(dir, "guardian.pid"))
				if haveGuardian {
					deadline := time.Now().Add(15 * time.Second)
					for !proctest.Ended(guardian) && time.Now().Before(deadline) {
						time.Sleep(10 * time.Millisecond)
					}
					if !proctest.Ended(guardian) {
						proctest.KillHost(filepath.Join(dir, "daemon.pid"))
						proctest.Kill(filepath.Join(dir, "guardian.pid"))
					}
				}
				paths, _ := filepath.Glob(filepath.Join(dir, "*.pid"))
				for _, path := range paths {
					proctest.Kill(path)
				}
				for _, path := range paths {
					if pid, ok := proctest.PID(path); ok {
						eventually(t, "recorded fixture process cleanup", func() bool { return proctest.Ended(pid) })
					}
				}
				for _, name := range []string{"fixture-dir", "client-dir"} {
					if b, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
						// Only directories this disposable run created.
						if err := os.RemoveAll(string(b)); err != nil {
							t.Error(err)
						}
					}
				}
				if t.Failed() {
					b, _ := os.ReadFile(log.Name())
					t.Logf("disposable run: %s", b)
				}
			})
			eventually(t, "disposable fixture ready", func() bool {
				select {
				case <-done:
					t.Fatalf("disposable run exited before ready: %v", runErr)
				default:
				}
				_, err := os.Stat(filepath.Join(dir, "ready"))
				return err == nil
			})
			paths, _ := filepath.Glob(filepath.Join(dir, "owned-*.pid"))
			if len(paths) < 3 {
				t.Fatal("missing guardian, daemon or connection identities")
			}
			pids := make([]int, 0, len(paths))
			for _, path := range paths {
				pid, ok := proctest.PID(path)
				if !ok || proctest.Ended(pid) {
					t.Fatalf("recorded fixture process is not alive: %s", filepath.Base(path))
				}
				pids = append(pids, pid)
			}
			// Keep the normal-cleanup pipe open after the owner dies. Thus
			// EOF cannot mask missing EndWithTest wiring in the guardian.
			// A reverted direct sshd launch has no guardian pipe to hold;
			// it must still reach the parent-death assertions below.
			daemon, ok := proctest.PID(filepath.Join(dir, "daemon.pid"))
			if !ok {
				t.Fatal("cannot identify recorded sshd")
			}
			if mode == "killed" && pids[0] != daemon {
				control := holdFixtureControl(t, run.Process.Pid, pids[0])
				t.Cleanup(func() { control.Close() })
			}
			started := time.Now()
			if mode == "killed" {
				if err := run.Process.Kill(); err != nil { // Only this sacrificial parent.
					t.Fatal(err)
				}
			} else {
				writePrivate(t, filepath.Join(dir, "finish"), []byte("yes"))
			}
			for _, pid := range pids {
				for !proctest.Ended(pid) {
					if time.Since(started) > 10*time.Second {
						t.Fatalf("fixture process %d survived %s for ten seconds", pid, mode)
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("disposable run did not exit")
			}
			_, cleanupErr := os.Stat(filepath.Join(dir, "cleanup-ran"))
			if mode == "killed" && !os.IsNotExist(cleanupErr) {
				t.Fatal("cleanup unexpectedly ran after SIGKILL")
			}
			if mode == "cleanup" && (runErr != nil || cleanupErr != nil) {
				t.Fatalf("normal cleanup failed: run=%v marker=%v", runErr, cleanupErr)
			}
			if proctest.Ended(sentinel.Process.Pid) {
				t.Fatal("unrelated sentinel ended")
			}
			t.Logf("%s: all %d recorded fixture processes ended in %s; sentinel survived", mode, len(pids), time.Since(started))
		})
	}
}

// Duplicate only this disposable run's writer to its guardian's stdin pipe.
func holdFixtureControl(t *testing.T, owner, guardian int) *os.File {
	t.Helper()
	pipe, err := os.Readlink(fmt.Sprintf("/proc/%d/fd/0", guardian))
	if err != nil || !strings.HasPrefix(pipe, "pipe:[") {
		t.Fatalf("guardian control pipe: %q, %v", pipe, err)
	}
	fds := fmt.Sprintf("/proc/%d/fd", owner)
	entries, err := os.ReadDir(fds)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		path := filepath.Join(fds, entry.Name())
		if target, _ := os.Readlink(path); target == pipe {
			file, err := os.OpenFile(path, os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			return file
		}
	}
	t.Fatal("owner has no writer for its guardian control pipe")
	return nil
}
