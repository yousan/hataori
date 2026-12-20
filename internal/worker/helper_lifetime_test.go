package worker

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/proctest"
)

// This branch runs in a sacrificial test process. Its normal cleanup is
// deliberately bypassed by SIGKILL after both existing helper roles are live.
func TestWorkerHelpersEndWithTestRun(t *testing.T) {
	const stateEnv = "HATAORI_WORKER_LIFETIME_STATE"
	if dir := os.Getenv(stateEnv); dir != "" {
		// Refuse existing state before registering any process cleanup.
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			proctest.KillHost(filepath.Join(dir, host.HostPIDFile))
			proctest.Kill(filepath.Join(dir, host.PIDFile))
		})
		_, err := host.Start(host.Command{Path: os.Args[0], Args: []string{"worker-host"}}, dir,
			host.Spec{Argv: []string{os.Args[0], "worker-fake"}, Dir: dir, Env: []string{}})
		if err != nil {
			t.Fatal(err)
		}
		eventually(t, "the worker-fake ready report", func() bool {
			info, err := os.Stat(filepath.Join(dir, host.EventsFile))
			if err != nil || info.Size() == 0 {
				return false
			}
			// The stdout reader can record ready before the host writes
			// command.pid. Publish readiness only after both identities exist.
			for _, name := range []string{host.HostPIDFile, host.PIDFile} {
				pid, ok := proctest.PID(filepath.Join(dir, name))
				if !ok || proctest.Ended(pid) {
					return false
				}
			}
			return true
		})
		if err := os.WriteFile(filepath.Join(dir, "ready"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Minute)
		t.Fatal("the parent did not kill its sacrificial test run")
	}

	// The sentinel is a direct child, kept unreaped until cleanup, so its
	// Process handle cannot refer to a reused PID.
	sentinel := exec.Command("sleep", "120")
	if err := sentinel.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = sentinel.Process.Kill()
		_ = sentinel.Wait()
	})

	// Keep the socket inside this owned directory even when TMPDIR is long
	// (as on macOS), so killing the host leaves no fallback socket elsewhere.
	root, err := os.MkdirTemp("/tmp", "hataori-worker-lifetime-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	dir := filepath.Join(root, "host")
	log, err := os.Create(filepath.Join(root, "test.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })
	run := exec.Command(os.Args[0], "-test.run=^TestWorkerHelpersEndWithTestRun$", "-test.timeout=90s")
	run.Env = append(os.Environ(), stateEnv+"="+dir)
	run.Stdout, run.Stderr = log, log
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	t.Cleanup(func() {
		if !waited {
			_ = run.Process.Kill()
			_ = run.Wait()
		}
		// Only PID files written by this disposable host authorize cleanup.
		// These helpers refuse stale identities; no command-name search is used.
		proctest.KillHost(filepath.Join(dir, host.HostPIDFile))
		proctest.Kill(filepath.Join(dir, host.PIDFile))
		if t.Failed() {
			b, _ := os.ReadFile(log.Name())
			t.Logf("sacrificial test run: %s", b)
		}
	})
	eventually(t, "both worker helper roles to become ready", func() bool {
		_, err := os.Stat(filepath.Join(dir, "ready"))
		return err == nil
	})
	var helpers []int
	for _, name := range []string{host.HostPIDFile, host.PIDFile} {
		pid, ok := proctest.PID(filepath.Join(dir, name))
		if !ok || proctest.Ended(pid) {
			t.Fatalf("%s does not identify a running helper", name)
		}
		helpers = append(helpers, pid)
		t.Logf("observed %s helper PID %d", name, pid)
	}
	// Give the guards time to poll while the run is still alive, proving
	// these are long-lived helpers rather than processes already exiting.
	time.Sleep(time.Second)
	for _, pid := range helpers {
		if proctest.Ended(pid) {
			t.Fatalf("helper %d ended before its test run", pid)
		}
	}
	if err := run.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = run.Wait()
	waited = true
	deadline := time.Now().Add(60 * time.Second)
	for _, pid := range helpers {
		for !proctest.Ended(pid) {
			if time.Now().After(deadline) {
				t.Fatalf("helper %d is still running 60 seconds after its test run was killed", pid)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if proctest.Ended(sentinel.Process.Pid) {
		t.Fatal("the unrelated sentinel ended")
	}
}
