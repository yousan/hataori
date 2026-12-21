package workerssh

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/proctest"
)

const fixtureLifetimeEnv = "HATAORI_SSHD_FIXTURE_LIFETIME"

// EndWithTest is the lifetime authority. Its same-executable helper has no
// daemon children: when it exits, its stdout pipe closes and the guardian
// uses KillHost to stop sshd before killing its connection process groups.
// Those groups may differ from the listening daemon's own group.
func fixtureSSHDLifetime() error {
	if _, err := fmt.Fprintln(os.Stdout, "ready"); err != nil {
		return err
	}
	_, err := io.Copy(io.Discard, os.Stdin)
	return err
}

func fixtureSSHD(dir string) error {
	lifetime := exec.Command(os.Args[0], "fixture-sshd-lifetime", dir)
	stopLifetime, err := lifetime.StdinPipe()
	if err != nil {
		return err
	}
	watch, err := lifetime.StdoutPipe()
	if err != nil {
		return err
	}
	lifetime.Stderr = os.Stderr
	if err := lifetime.Start(); err != nil {
		return err
	}
	defer lifetime.Wait()
	defer stopLifetime.Close()
	if err := recordFixturePID("lifetime.pid", lifetime.Process.Pid); err != nil {
		return err
	}
	// Acknowledge EndWithTest's synchronous ancestry/identity lookup before
	// allowing the fixture's parent to proceed (or deliberately kill itself).
	var ready [6]byte
	if _, err := io.ReadFull(watch, ready[:]); err != nil || string(ready[:]) != "ready\n" {
		return fmt.Errorf("sshd lifetime helper readiness: %q, %v", ready, err)
	}
	ended := make(chan struct{})
	go func() { io.Copy(io.Discard, watch); close(ended) }()
	defer func() { stopLifetime.Close(); <-ended }()
	log, err := os.OpenFile(filepath.Join(dir, "server.log"), os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	command := exec.Command("/usr/sbin/sshd", "-D", "-e", "-f", filepath.Join(dir, "server.conf"))
	command.Stderr = log
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		return err
	}
	// Do not reap until KillHost finishes: the daemon's PID stays owned.
	defer command.Wait()
	defer command.Process.Kill() // Also covers a failed PID-file write.
	pidFile := filepath.Join(dir, "daemon.pid")
	defer proctest.KillHost(pidFile)
	if err := os.WriteFile(pidFile, []byte(strconv.Itoa(command.Process.Pid)), 0600); err != nil {
		return err
	}
	if err := recordFixturePID("daemon.pid", command.Process.Pid); err != nil {
		return err
	}
	if err := json.NewEncoder(os.Stdout).Encode(command.Process.Pid); err != nil {
		return err
	}
	stop := make(chan struct{})
	go func() { io.Copy(io.Discard, os.Stdin); close(stop) }()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return nil
		case <-ended:
			return nil
		case <-ticker.C:
			if proctest.Ended(command.Process.Pid) {
				return fmt.Errorf("fixture sshd exited unexpectedly")
			}
		}
	}
}

func startFixtureSSHD(t *testing.T, dir string, port int) *exec.Cmd {
	t.Helper()
	command := exec.Command(os.Args[0], "fixture-sshd", dir)
	control, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	ready, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	command.Stderr = os.Stderr
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	readDone := make(chan struct{})
	var waitErr error
	// StdoutPipe must be fully read (or cancelled) before Wait closes it.
	go func() { <-readDone; waitErr = command.Wait(); close(done) }()
	t.Cleanup(func() {
		ready.Close() // Also cancels a decoder stuck during startup failure.
		control.Close()
		select {
		case <-done:
			if waitErr != nil {
				t.Errorf("sshd guardian: %v", waitErr)
			}
		case <-time.After(15 * time.Second):
			// Identity-checked fallback, only this fixture's daemon group.
			proctest.KillHost(filepath.Join(dir, "daemon.pid"))
			command.Process.Kill()
			<-done
			t.Error("sshd guardian did not stop on cleanup")
		}
	})
	started := make(chan error, 1)
	var daemon int
	go func() {
		defer close(readDone)
		var pid int
		err := json.NewDecoder(ready).Decode(&pid)
		if err == nil && pid <= 1 {
			err = fmt.Errorf("invalid daemon PID %d", pid)
		}
		daemon = pid
		started <- err
	}()
	if err := recordFixturePID("guardian.pid", command.Process.Pid); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-started:
		if err != nil {
			t.Fatalf("sshd guardian startup: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("sshd guardian startup timed out")
	}
	eventually(t, "isolated sshd listener", func() bool {
		pid, ok := proctest.PID(filepath.Join(dir, "daemon.pid"))
		if !ok || proctest.Ended(pid) {
			data, _ := os.ReadFile(filepath.Join(dir, "server.log"))
			t.Fatalf("sshd exited before readiness: %s", data)
		}
		select {
		case <-done:
			t.Fatalf("sshd guardian exited before readiness: %v", waitErr)
		default:
		}
		// sshd writes its own pidfile only after binding its listener.
		// A different process could have taken the released ephemeral port;
		// TCP reachability alone must not acknowledge that process instead.
		listening, ok := proctest.PID(filepath.Join(dir, "server.pid"))
		if !ok || listening != daemon {
			return false
		}
		c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 100*time.Millisecond)
		if err != nil {
			return false
		}
		c.Close()
		return true
	})
	return command
}

// Sacrificial runs record ownership as soon as each launch succeeds, so even
// a startup failure can wait for guardian cleanup before removing its data.
func recordFixturePID(name string, pid int) error {
	if dir := os.Getenv(fixtureLifetimeEnv); dir != "" {
		return os.WriteFile(filepath.Join(dir, name), []byte(strconv.Itoa(pid)), 0600)
	}
	return nil
}
