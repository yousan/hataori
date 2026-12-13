package runner

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/proctest"
)

// testBinaryEnv names a lock file that the test binary holds while it
// runs. The helpers it starts, the hosts, fakes and daemons that are this
// binary too, watch the lock and end when the test binary is gone, however
// it ended: passed, failed, timed out or killed (#2251). The kernel drops
// the lock with the binary, so a pid that went to another process cannot
// keep a helper alive, and a helper signals nothing but itself and what its
// own pid files name.
const testBinaryEnv = "HATAORI_RUNNER_TEST_BINARY"

// holdTestBinary takes the lock that the helpers watch and names it in the
// environment they inherit. It returns a function that removes the lock
// file, for when the tests have run.
func holdTestBinary() func() {
	f, err := os.CreateTemp("", "runner-test-*.lock")
	if err != nil {
		return func() {}
	}
	// The descriptor is close-on-exec: no helper holds the lock.
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		os.Remove(f.Name())
		return func() {}
	}
	os.Setenv(testBinaryEnv, f.Name())
	return func() { os.Remove(f.Name()) } // the lock goes with the process
}

// watchTestBinary calls gone once the test binary that the environment
// names no longer runs, and checks again every 100 ms until then. A helper
// started with no such name is not watched.
func watchTestBinary(gone func()) {
	path := os.Getenv(testBinaryEnv)
	if path == "" {
		return
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		gone() // the binary removed it as it ended
		return
	}
	if err != nil {
		return
	}
	go func() {
		for {
			// Only the binary holds the lock: a helper gets it once the
			// binary is gone.
			if syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) == nil {
				os.Remove(path) // the binary was killed before it could
				gone()
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
}

// endHelper ends this helper process with exit status 3.
func endHelper() { os.Exit(3) }

// endHost kills the command of the host of stateDir, as proctest allows,
// and ends the host.
func endHost(stateDir string) func() {
	return func() {
		proctest.Kill(filepath.Join(stateDir, host.PIDFile))
		endHelper()
	}
}

// helperEnv is the environment entry that makes a helper watch the test
// binary, for helpers that are not given the test's environment.
func helperEnv() []string {
	if path := os.Getenv(testBinaryEnv); path != "" {
		return []string{testBinaryEnv + "=" + path}
	}
	return nil
}

// hostCommand runs this test binary as `hataori host`.
func hostCommand() host.Command {
	return host.Command{Path: os.Args[0], Args: []string{"role", "host"}, Env: helperEnv()}
}

// leftEnv makes TestHelpersLeftRunning run: it names the directory the
// helpers live in, and how the test binary ends.
const leftEnv = "HATAORI_RUNNER_HELPERS_LEFT"

// TestHelpersLeftRunning is run only by TestHelpersEndWithTheTestBinary, in
// a test binary of its own. It starts a daemon that starts a host and an
// agent in a turn that runs on, writes their pid files, and then passes,
// blocks until the binary times out, or blocks until it is killed. No
// cleanup of the test kills the host or the agent.
func TestHelpersLeftRunning(t *testing.T) {
	v := os.Getenv(leftEnv)
	if v == "" {
		t.Skip("run by TestHelpersEndWithTheTestBinary")
	}
	end, root, _ := strings.Cut(v, ":")
	d := runDaemon(t, root, true, "start", "tool wait 120s\nreply one")
	st := openStore(t, root)
	until(t, "the tool", st, "tool_started", 1)
	if err := writePID(filepath.Join(root, "daemon.pid"), d.cmd.Process.Pid); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{filepath.Join(StateDir(root, 1), host.HostPIDFile), filepath.Join(StateDir(root, 1), host.PIDFile)} {
		if pid, ok := proctest.PID(p); !ok || proctest.Ended(pid) {
			t.Fatalf("%s does not name a process that runs", p)
		}
	}
	if err := writePID(filepath.Join(root, "ready"), os.Getpid()); err != nil {
		t.Fatal(err)
	}
	if end != "pass" {
		select {}
	}
}

func writePID(path string, pid int) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(strconv.Itoa(pid)), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// The helpers a test binary started end once it ended: when it passed with
// a daemon's host and agent left, when it timed out, and when it was
// killed, none of which runs the tests' cleanups (#2251).
func TestHelpersEndWithTheTestBinary(t *testing.T) {
	for _, end := range []string{"pass", "timeout", "kill"} {
		t.Run(end, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			pidFiles := []string{filepath.Join(root, "daemon.pid"),
				filepath.Join(StateDir(root, 1), host.HostPIDFile), filepath.Join(StateDir(root, 1), host.PIDFile)}
			t.Cleanup(func() { // only when the test fails
				for _, p := range pidFiles {
					proctest.Kill(p)
				}
				killSessions(root)
			})
			timeout := "10m"
			if end == "timeout" {
				timeout = "20s"
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestHelpersLeftRunning$", "-test.timeout="+timeout)
			cmd.Env = append(os.Environ(), leftEnv+"="+end+":"+root)
			var out bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &out
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			t.Cleanup(func() { cmd.Process.Kill() })
			ready := filepath.Join(root, "ready")
			for deadline := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
				if _, err := os.Stat(ready); err == nil {
					break
				}
				select {
				case err := <-done:
					t.Fatalf("the test binary ended (%v) before its helpers ran:\n%s", err, out.Bytes())
				default:
				}
				if time.Now().After(deadline) {
					t.Fatalf("the helpers did not start:\n%s", out.Bytes())
				}
			}
			if end == "kill" {
				cmd.Process.Kill()
			}
			select {
			case err := <-done:
				if (err == nil) != (end == "pass") {
					t.Fatalf("the test binary ended with %v:\n%s", err, out.Bytes())
				}
			case <-time.After(time.Minute):
				t.Fatalf("the test binary did not end:\n%s", out.Bytes())
			}
			ended := time.Now()
			for _, p := range pidFiles {
				pid, ok := proctest.PID(p)
				for ok && !proctest.Ended(pid) && time.Since(ended) < 10*time.Second {
					time.Sleep(20 * time.Millisecond)
				}
				if ok && !proctest.Ended(pid) {
					t.Errorf("%s runs %s after the test binary ended", filepath.Base(p), time.Since(ended).Round(time.Second))
				}
			}
			if t.Failed() {
				fmt.Fprintf(os.Stderr, "the test binary's output:\n%s", out.Bytes())
			}
		})
	}
}
