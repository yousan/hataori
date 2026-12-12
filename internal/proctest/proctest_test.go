package proctest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// hostEnv makes the test binary a host that has started its command and
// not recorded it yet: it starts sleep in a process group of its own, as a
// host starts its command, writes the command's pid to the file the
// variable names, for the test only, and waits.
const hostEnv = "HATAORI_PROCTEST_HOST"

// helperEnv names the file where a helper started by the test writes its
// pid and its child's, for the test only.
const helperEnv = "HATAORI_PROCTEST_HELPER"

func TestMain(m *testing.M) {
	EndWithTest()
	switch out := os.Getenv(helperEnv); {
	case out == "":
	case len(os.Args) > 1 && os.Args[1] == "helper":
		// A session host: it starts sleep in a process group of its own,
		// as a host starts its command, and waits.
		cmd := exec.Command("sleep", "60")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			os.Exit(1)
		}
		go cmd.Wait()
		tmp := out + ".tmp"
		pids := fmt.Sprintf("%d %d", os.Getpid(), cmd.Process.Pid)
		if os.WriteFile(tmp, []byte(pids), 0o600) != nil || os.Rename(tmp, out) != nil {
			os.Exit(1)
		}
		time.Sleep(60 * time.Second)
		os.Exit(0)
	default:
		// A test run, or a helper (`mid`) that starts the helper and
		// waits, as a daemon starts a host.
		cmd := exec.Command(os.Args[0], "helper")
		if err := cmd.Start(); err != nil {
			os.Exit(1)
		}
		go cmd.Wait()
		time.Sleep(60 * time.Second)
		os.Exit(0)
	}
	if out := os.Getenv(hostEnv); out != "" {
		cmd := exec.Command("sleep", "60")
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			os.Exit(1)
		}
		tmp := out + ".tmp"
		if os.WriteFile(tmp, []byte(strconv.Itoa(cmd.Process.Pid)), 0o600) != nil || os.Rename(tmp, out) != nil {
			os.Exit(1)
		}
		time.Sleep(60 * time.Second)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// sleeper starts a process that leads its own group, as a host or an agent
// does, and returns it and a channel that gets its end.
func sleeper(t *testing.T) (*exec.Cmd, <-chan error) {
	t.Helper()
	cmd := exec.Command("sleep", "60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	return cmd, done
}

// Kill signals a pid only while it is the process its pid file was
// written for: one that ended early leaves its pid file, and the pid may
// name another process by the time the test ends.
func TestKillOnlyTheProcessThePIDFileWasWrittenFor(t *testing.T) {
	dir := t.TempDir()
	// Written after its process started: it is that process's.
	agent, agentDone := sleeper(t)
	ours := filepath.Join(dir, "command.pid")
	if err := os.WriteFile(ours, []byte(strconv.Itoa(agent.Process.Pid)), 0o600); err != nil {
		t.Fatal(err)
	}
	// Stale: written 50 ms before its pid went to a process the test did
	// not start as the host or the agent.
	other, otherDone := sleeper(t)
	stale := filepath.Join(dir, "host.pid")
	if err := os.WriteFile(stale, []byte(strconv.Itoa(other.Process.Pid)), 0o600); err != nil {
		t.Fatal(err)
	}
	start, ok := Start(other.Process.Pid)
	if !ok {
		t.Fatal("the other process's start cannot be read")
	}
	if err := os.Chtimes(stale, start.Add(-50*time.Millisecond), start.Add(-50*time.Millisecond)); err != nil {
		t.Fatal(err)
	}

	Kill(ours)
	Kill(stale)
	select {
	case <-agentDone:
	case <-time.After(10 * time.Second):
		t.Fatal("the process its own pid file names was not killed")
	}
	select {
	case err := <-otherDone:
		t.Fatalf("the process a stale pid file names was signalled: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	if Ended(other.Process.Pid) {
		t.Fatal("Ended: the other process runs")
	}
}

// A host writes its command's pid file only after the command started, in
// a process group of its own. KillHost, given the host's pid file, kills a
// command that no pid file names yet, and returns once it ended (#2024).
func TestKillHostKillsTheCommandItHasNotRecorded(t *testing.T) {
	dir := t.TempDir()
	child := filepath.Join(dir, "child")
	hostCmd := exec.Command(os.Args[0], "-test.run=^$")
	hostCmd.Env = append(os.Environ(), hostEnv+"="+child)
	hostCmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // as a host runs
	if err := hostCmd.Start(); err != nil {
		t.Fatal(err)
	}
	host := hostCmd.Process.Pid
	t.Cleanup(func() { syscall.Kill(-host, syscall.SIGKILL) })
	go hostCmd.Wait()
	var command int
	for deadline := time.Now().Add(10 * time.Second); command == 0; time.Sleep(10 * time.Millisecond) {
		if b, err := os.ReadFile(child); err == nil {
			command, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		}
		if time.Now().After(deadline) {
			t.Fatal("the host did not start its command")
		}
	}
	t.Cleanup(func() { syscall.Kill(-command, syscall.SIGKILL) })
	hostPID := filepath.Join(dir, "host.pid")
	if err := os.WriteFile(hostPID, []byte(strconv.Itoa(host)), 0o600); err != nil {
		t.Fatal(err)
	}

	KillHost(hostPID)
	if !Ended(host) {
		t.Error("KillHost returned while the host runs")
	}
	if !Ended(command) {
		t.Error("KillHost returned while the command the host started, and named in no pid file, runs")
	}
}

// startHelpers runs the test binary with args, in a process group of its
// own, as a parent of a helper, and returns it with the helper and the
// helper's child, once the helper wrote them.
func startHelpers(t *testing.T, args ...string) (*exec.Cmd, int, int) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "pids")
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), helperEnv+"="+out)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	var helper, child int
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if b, err := os.ReadFile(out); err == nil {
			if _, err := fmt.Sscan(string(b), &helper, &child); err != nil {
				t.Fatalf("pids %q: %v", b, err)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the helper did not start")
		}
	}
	t.Cleanup(func() { syscall.Kill(-child, syscall.SIGKILL) }) // the helper is in the group of cmd
	return cmd, helper, child
}

// A test run's helper, and what it started, end once the run ends, also
// when it is killed: its t.Cleanup does not run then (#2252). A process
// the helper did not start is not signalled.
func TestHelperEndsWithItsTestRun(t *testing.T) {
	other, otherDone := sleeper(t)
	run, helper, child := startHelpers(t, "-test.run=^$")
	run.Process.Kill()
	run.Wait()
	for deadline := time.Now().Add(10 * time.Second); !Ended(helper) || !Ended(child); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("10 s after its test run was killed: helper ended %v, its child ended %v", Ended(helper), Ended(child))
		}
	}
	select {
	case err := <-otherDone:
		t.Fatalf("a process the helper did not start was signalled: %v", err)
	default:
	}
	if Ended(other.Process.Pid) {
		t.Fatal("a process the helper did not start ended")
	}
}

// A helper is tied to the test run, not to the helper that started it: a
// session host outlives the daemon that started it, while the run goes on.
func TestHelperOutlivesTheHelperThatStartedIt(t *testing.T) {
	mid, helper, child := startHelpers(t, "mid")
	mid.Process.Kill()
	mid.Wait()
	time.Sleep(4 * pollTestRun)
	if Ended(helper) || Ended(child) {
		t.Fatalf("the helper ended with the helper that started it: helper ended %v, its child ended %v", Ended(helper), Ended(child))
	}
}
