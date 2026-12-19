package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/runner"
)

// Retain the identities while the thread is live. Missing or changed records
// must not turn into successful proof after Close.
type closeProcesses struct {
	dir           string
	command, host int
}

func closePID(t *testing.T, dir, name string) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		t.Fatalf("invalid %s: %q", name, b)
	}
	return pid
}

func retainCloseProcesses(t *testing.T, root string, sid int64) closeProcesses {
	t.Helper()
	dir := runner.StateDir(root, sid)
	p := closeProcesses{dir, closePID(t, dir, host.PIDFile), closePID(t, dir, host.HostPIDFile)}
	if syscall.Kill(p.command, 0) != nil || syscall.Kill(-p.command, 0) != nil || syscall.Kill(p.host, 0) != nil || host.Gone(dir) {
		t.Fatal("the command, group and host must be live before Close")
	}
	return p
}

func (p closeProcesses) assertCommandEnded(t *testing.T) {
	t.Helper()
	if closePID(t, p.dir, host.PIDFile) != p.command || closePID(t, p.dir, host.HostPIDFile) != p.host {
		t.Fatal("Close changed the retained process identities")
	}
	// A failed inspection (including EPERM) is not evidence of exit. Check
	// the group as well as its leader; no survivor gets a convergence wait.
	if !errors.Is(syscall.Kill(p.command, 0), syscall.ESRCH) || !errors.Is(syscall.Kill(-p.command, 0), syscall.ESRCH) {
		t.Fatal("hataori close returned while the agent's process or group remains")
	}
	st, ok, err := host.ReadStatus(p.dir)
	if err != nil || !ok || !st.Exited || st.Error != "" || !host.Gone(p.dir) {
		t.Fatalf("Close did not finish the command's status and socket: %+v, recorded=%v, error=%v", st, ok, err)
	}
}

func (p closeProcesses) hostReaped() bool {
	// This test's daemon started the host and reaps it. Requiring ESRCH is
	// stronger than accepting a zombie and avoids racing kill(0) against ps.
	return errors.Is(syscall.Kill(p.host, 0), syscall.ESRCH)
}

const closeHostFixtureEnv = "HATAORI_TEST_CLOSE_HOST_EXIT"

// Run only in the explicitly started child, without a new TestMain role or
// any change to the production host. The pipe holds its final process exit
// after the real host.Run has published status and completed its cleanup.
func TestCloseHostExitFixture(t *testing.T) {
	if os.Getenv(closeHostFixtureEnv) != "1" {
		return
	}
	dir := os.Args[len(os.Args)-1]
	if err := host.Run(dir); err != nil {
		t.Fatal(err)
	}
	ready := os.NewFile(3, "close-host-ready")
	if _, err := ready.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	ready.Close()
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		t.Fatal(err)
	}
}

func TestCloseCommandProofPrecedesHostExit(t *testing.T) {
	root := t.TempDir()
	dir := runner.StateDir(root, 1)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	spec, err := json.Marshal(host.Spec{Argv: []string{"/bin/cat"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, host.SpecFile), spec, 0o600); err != nil {
		t.Fatal(err)
	}
	readyR, readyW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer readyR.Close()
	defer readyW.Close()
	releaseR, releaseW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer releaseR.Close()
	defer releaseW.Close()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel) // after the child cleanup below, including on failure
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCloseHostExitFixture$", dir)
	cmd.Env = []string{closeHostFixtureEnv + "=1"}
	cmd.Stdin = releaseR
	cmd.ExtraFiles = []*os.File{readyW}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	readyW.Close()
	releaseR.Close()
	waited := make(chan struct{})
	var waitErr error
	go func() { waitErr = cmd.Wait(); close(waited) }()
	t.Cleanup(func() {
		releaseW.Close()
		host.Stop(dir, time.Second, time.Second)
		cancel() // only the child this test started, if it has not exited
		<-waited
	})
	if err := host.WaitReady(dir); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the fixture command to start", 10*time.Second, func() bool {
		_, err := os.Stat(filepath.Join(dir, host.PIDFile))
		return err == nil
	})
	p := retainCloseProcesses(t, root, 1)
	if p.host != cmd.Process.Pid {
		t.Fatal("the fixture did not record its own host identity")
	}
	if _, err := host.Stop(dir, time.Second, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := readyR.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var ready [1]byte
	if _, err := io.ReadFull(readyR, ready[:]); err != nil || ready[0] != 1 {
		t.Fatalf("host.Run did not reach the exit barrier: %v", err)
	}
	// This is the old immediate hostEnded failure, fixed in place by a
	// pipe rather than induced by a sleep. The same command/status proof as
	// the Close E2E must succeed while this host is still definitely alive.
	if err := syscall.Kill(p.host, 0); err != nil || p.hostReaped() {
		t.Fatalf("the exit barrier did not retain the host: %v", err)
	}
	p.assertCommandEnded(t)
	releaseW.Close()
	eventually(t, "the released host to be reaped", 10*time.Second, p.hostReaped)
	<-waited
	if waitErr != nil {
		t.Fatalf("host fixture: %v", waitErr)
	}
	p.assertCommandEnded(t)
}
