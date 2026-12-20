package claudecode

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/proctest"
	"golang.org/x/sys/unix"
)

const lifetimeStateEnv = "HATAORI_CLAUDECODE_TEST_LIFETIME_STATE"

// Exercise this package's real role dispatch without a provider installation.
// Linux pidfds keep failure cleanup bound to the recorded disposable processes,
// even if a helper exits and its PID is reused before cleanup runs.
func TestRoleHelpersEndWithTestRun(t *testing.T) {
	if dir := os.Getenv(lifetimeStateEnv); dir != "" {
		t.Cleanup(func() {
			killGroups(dir)
			if err := os.WriteFile(filepath.Join(dir, "cleanup"), nil, 0o600); err != nil {
				t.Error(err)
			}
		})
		if _, err := host.Start(host.Command{Path: os.Args[0], Args: []string{"role", "host"}}, dir,
			host.Spec{Argv: []string{os.Args[0], "role", "idle"}, Env: []string{}}); err != nil {
			t.Fatal(err)
		}
		// The outer test kills this sacrificial run. Its cleanup must not run.
		select {}
	}

	dir := t.TempDir()
	// Also covers a startup failure before all identities have been recorded,
	// using the existing PID-file ownership checks, never command-name matching.
	t.Cleanup(func() { killGroups(dir) })

	// An unrelated helper belongs to the outer test run and must survive the
	// sacrificial run. Keep stdin open so the existing idle role stays alive.
	sentinel := exec.Command(os.Args[0], "role", "idle")
	stdin, err := sentinel.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stdin.Close() })
	if err := sentinel.Start(); err != nil {
		t.Fatal(err)
	}
	// Leave this child unreaped until cleanup, so its PID cannot be reused.
	t.Cleanup(func() { sentinel.Process.Kill(); sentinel.Wait() })

	run := exec.Command(os.Args[0], "-test.run=^TestRoleHelpersEndWithTestRun$", "-test.timeout=2m")
	run.Env = append(os.Environ(), lifetimeStateEnv+"="+dir)
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { run.Process.Kill(); run.Wait() })

	var helpers []unix.PollFd
	for _, name := range []string{host.HostPIDFile, host.PIDFile} {
		path := filepath.Join(dir, name)
		var pid int
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if p, ok := proctest.PID(path); ok && !proctest.Ended(p) {
				pid = p
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("the sacrificial run did not start %s", name)
			}
		}
		fd, err := unix.PidfdOpen(pid, 0)
		if err != nil {
			t.Fatalf("record %s identity: %v", name, err)
		}
		if p, ok := proctest.PID(path); !ok || p != pid {
			unix.Close(fd)
			t.Fatalf("%s changed while recording its identity", name)
		}
		t.Cleanup(func() {
			unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0)
			unix.Close(fd)
		})
		helpers = append(helpers, unix.PollFd{Fd: int32(fd), Events: unix.POLLIN})
	}

	// Observe both helpers running while their owning test is still alive.
	// This also gives the idle role time to enter its blocking read.
	if n, err := unix.Poll(helpers, 500); err != nil || n != 0 {
		t.Fatalf("helpers did not stay alive before killing their test: events=%d, err=%v", n, err)
	}
	if proctest.Ended(sentinel.Process.Pid) {
		t.Fatal("the unrelated sentinel did not stay alive")
	}
	if err := run.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := run.Wait(); err == nil {
		t.Fatal("the sacrificial test run was not killed")
	}
	if _, err := os.Stat(filepath.Join(dir, "cleanup")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("sacrificial cleanup ran, or its absence could not be verified: %v", err)
	}

	deadline := time.Now().Add(60 * time.Second)
	for {
		if _, err := unix.Poll(helpers, 10); err != nil && !errors.Is(err, unix.EINTR) {
			t.Fatal(err)
		}
		allEnded := true
		for _, helper := range helpers {
			allEnded = allEnded && helper.Revents&unix.POLLIN != 0
		}
		if allEnded {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("helpers still alive 60 seconds after SIGKILL of their test run: %+v", helpers)
		}
		// A pidfd for an ended helper stays readable; avoid busy polling it.
		time.Sleep(10 * time.Millisecond)
	}
	if proctest.Ended(sentinel.Process.Pid) {
		t.Fatal("ending the sacrificial test run killed the unrelated sentinel")
	}
}
