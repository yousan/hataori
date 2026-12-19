package claudecode

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestStatusLineDescendantsTerminated(t *testing.T) {
	// Subreaping is process-wide. Isolate it from other package tests, and
	// never wait for or signal anything except this fixture's exact children.
	const helperEnv = "HATAORI_TEST_STATUSLINE_CHILDREN"
	if os.Getenv(helperEnv) != "1" {
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(executable, "-test.run=^TestStatusLineDescendantsTerminated$", "-test.timeout=20s")
		cmd.Env = append(os.Environ(), helperEnv+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("isolated child test: %v\n%s", err, out)
		}
		return
	}
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	defer func(d time.Duration) { userLineTimeout = d }(userLineTimeout)
	userLineTimeout = 1500 * time.Millisecond

	// A concurrently running, independently owned command must survive cleanup.
	unrelated := exec.Command("sleep", "30")
	if err := unrelated.Start(); err != nil {
		t.Fatal(err)
	}
	unrelatedOwned := true
	defer func() {
		if unrelatedOwned {
			unrelated.Process.Kill()
		}
		unrelated.Wait()
	}()

	for _, tc := range []struct {
		name, redirect, tail string
	}{
		{name: "early_exit_stdout"},
		{name: "early_exit_stderr", redirect: " >&2"},
		{name: "early_exit_closed_output", redirect: " >/dev/null 2>&1"},
		{name: "foreground_timeout", tail: "wait"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "child.pid")
			command := "sleep 30" + tc.redirect + " & printf '%s %s\\n' \"$$\" \"$!\" > " + shellQuote(pidFile) + "; printf 'partial\\n'; " + tc.tail
			start := time.Now()
			out := userLine(command, []byte("input"))
			returned := time.Since(start)
			data, err := os.ReadFile(pidFile)
			if err != nil {
				t.Fatal(err)
			}
			pids := strings.Fields(string(data))
			if len(pids) != 2 {
				t.Fatalf("invalid shell/child PIDs: %q", data)
			}
			shellPID, err := strconv.Atoi(pids[0])
			if err != nil || shellPID <= 0 {
				t.Fatalf("invalid shell PID %q: %v", data, err)
			}
			pid, err := strconv.Atoi(pids[1])
			if err != nil || pid <= 0 {
				t.Fatalf("invalid child PID %q: %v", data, err)
			}
			var status syscall.WaitStatus
			reaped := false
			defer func() {
				// The outer shell may die before reaping the inner shell. It
				// is then ours too; otherwise ECHILD means it was already reaped.
				if got, err := syscall.Wait4(shellPID, &status, syscall.WNOHANG, nil); got == 0 && err == nil {
					syscall.Kill(shellPID, syscall.SIGKILL)
					syscall.Wait4(shellPID, &status, 0, nil)
				}
				if reaped {
					return
				}
				// WNOHANG confirms this PID is still our unreaped child before
				// signalling it; an unexpected ECHILD never permits a kill.
				if got, err := syscall.Wait4(pid, &status, syscall.WNOHANG, nil); got == 0 && err == nil {
					syscall.Kill(pid, syscall.SIGKILL)
					syscall.Wait4(pid, &status, 0, nil)
				}
			}()
			// Cleanup must happen when userLine returns, including early exits;
			// allow only a short grace for a killed child to become waitable.
			deadline := time.Now().Add(500 * time.Millisecond)
			for {
				got, err := syscall.Wait4(pid, &status, syscall.WNOHANG, nil)
				// The killed inner shell may not have exited yet, so adoption
				// can lag behind the outer shell's Wait. ECHILD permits waiting
				// for adoption, never signalling a possibly unrelated PID.
				if err != nil && err != syscall.ECHILD {
					t.Fatalf("wait for owned child: %v", err)
				}
				if got == pid {
					reaped = true
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("child still running beyond cleanup boundary; userLine returned after %v", returned)
				}
				time.Sleep(10 * time.Millisecond)
			}
			if !status.Signaled() || status.Signal() != syscall.SIGKILL {
				t.Fatalf("child termination: %v", status)
			}
			if string(out) != "partial\n" {
				t.Fatalf("partial output lost: %q", out)
			}
			if returned > userLineTimeout+500*time.Millisecond {
				t.Fatalf("userLine returned after %v", returned)
			}
			if tc.tail == "" && returned >= userLineTimeout/2 {
				t.Fatalf("completed command waited for timeout: returned after %v", returned)
			}
			if got, err := syscall.Wait4(unrelated.Process.Pid, &status, syscall.WNOHANG, nil); got != 0 || err != nil {
				if got == unrelated.Process.Pid || err == syscall.ECHILD {
					unrelatedOwned = false
				}
				t.Fatalf("unrelated command did not survive: pid=%d err=%v", got, err)
			}
		})
	}
}
