package main

import (
	"bytes"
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
	"golang.org/x/sys/unix"
)

// The session hosts and agents that tests start end with the test binary,
// when it passes, when its timeout kills it and when a signal kills it,
// which run no t.Cleanup (#2252). The tests run in a test binary of their
// own, this one run again; what it started is gone within 60 s after it
// ended. Its timeout may fire when no host runs: a kill while one runs
// always finds one. The timeout case runs a test that blocks, beside the
// others, so the timeout fires on a machine of any speed.
func TestHelpersEndWithTheTestBinary(t *testing.T) {
	run := "^(TestSupervisorNextStartOnceAcrossARestart|TestDashboardNarrowRebuiltOutput)$"
	for _, c := range []struct {
		name, timeout string
		end           func(t *testing.T, cmd *exec.Cmd, since time.Time) // nil: the binary ends by itself
		failed        bool
	}{
		{"passed", "10m", nil, false},
		{"killed by its timeout", "5s", nil, true},
		{"killed while a host runs", "10m", killWithHost, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			since := time.Now()
			var out bytes.Buffer
			pattern := run
			if c.timeout == "5s" {
				pattern = "^(TestSupervisorNextStartOnceAcrossARestart|TestDashboardNarrowRebuiltOutput|TestHelpersEndBlocker)$"
			}
			cmd := exec.Command(os.Args[0], "-test.run="+pattern, "-test.count=1", "-test.timeout="+c.timeout)
			cmd.Env = append(os.Environ(), blockEnv+"=1")
			cmd.Stdout, cmd.Stderr = &out, &out
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			waited := false
			t.Cleanup(func() {
				cmd.Process.Kill()
				if !waited {
					cmd.Wait()
				}
			})
			if c.end != nil {
				c.end(t, cmd, since)
			}
			err := cmd.Wait()
			waited = true
			timedOut := strings.Contains(out.String(), "panic: test timed out after "+c.timeout)
			if (err != nil) != c.failed || timedOut != (c.timeout == "5s") {
				t.Fatalf("the test binary: %v, timed out %v:\n%s", err, timedOut, out.String())
			}
			var left []string
			for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(100 * time.Millisecond) {
				if left = startedBy(t, since); len(left) == 0 {
					return
				}
				if time.Now().After(deadline) {
					break
				}
			}
			for _, p := range left {
				pid, _ := strconv.Atoi(strings.Fields(p)[0])
				syscall.Kill(pid, syscall.SIGKILL)
			}
			t.Fatalf("60 s after the test binary ended, what it started runs:\n%s", strings.Join(left, "\n"))
		})
	}
}

// blockEnv makes TestHelpersEndBlocker block.
const blockEnv = "HATAORI_HELPERS_END_BLOCK"

// TestHelpersEndBlocker blocks until the test binary's timeout kills it,
// when TestHelpersEndWithTheTestBinary runs the binary again with blockEnv
// set: the timeout case must see the timeout however fast the other tests
// run. It runs beside them, so their hosts run while it blocks. Otherwise
// it skips.
func TestHelpersEndBlocker(t *testing.T) {
	if os.Getenv(blockEnv) == "" {
		t.Skip("runs only inside TestHelpersEndWithTheTestBinary")
	}
	t.Parallel()
	time.Sleep(time.Hour)
}

// killWithHost sends SIGKILL to the test binary cmd while session hosts it
// started run, and no other process it started: once each host wrote its
// pid file, after its TestMain tied it to the binary, and each other
// process is a host's child, which the host kills. A helper the binary
// started just before it ended is not tied: it no longer finds the binary
// among its ancestors. Stop the binary before looking, and leave it stopped
// until SIGKILL: even several quiet scans while it runs leave a window for
// another test to start a host after the last scan (#3031).
func killWithHost(t *testing.T, cmd *exec.Cmd, since time.Time) {
	t.Helper()
	defer cmd.Process.Kill()
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if err := cmd.Process.Signal(syscall.SIGSTOP); err != nil {
			t.Error(err)
			return
		}
		// Wait for the group stop, not just delivery of SIGSTOP. No thread
		// of the test binary can start another helper after this event.
		for {
			// Consume only a stop event: reaping an exit here would leave
			// exec.Cmd unaware that its PID could already have been reused.
			var info unix.Siginfo
			err := unix.Waitid(unix.P_PID, cmd.Process.Pid, &info, unix.WSTOPPED|unix.WNOHANG, nil)
			if err == syscall.EINTR {
				continue
			}
			if err != nil {
				t.Error(err)
				return
			}
			if info.Signo != 0 {
				break
			}
			if proctest.Ended(cmd.Process.Pid) {
				t.Error("the test binary ended before it stopped")
				return
			}
			if time.Now().After(deadline) {
				t.Error("the test binary did not stop")
				return
			}
			time.Sleep(time.Millisecond)
		}
		hosts, others := map[int]bool{}, map[int]int{}
		for _, p := range startedBy(t, since) {
			f := strings.Fields(p)
			pid, _ := strconv.Atoi(f[0])
			if pid == cmd.Process.Pid {
				continue
			}
			if len(f) == 4 && f[2] == "host" {
				if b, err := os.ReadFile(filepath.Join(f[3], host.HostPIDFile)); err == nil && string(b) == f[0] {
					hosts[pid] = true
					continue
				}
			}
			others[pid] = parentOf(pid)
		}
		ok := len(hosts) > 0
		for _, ppid := range others {
			ok = ok && hosts[ppid]
		}
		if ok {
			return
		}
		if err := cmd.Process.Signal(syscall.SIGCONT); err != nil {
			t.Error(err)
			return
		}
	}
	t.Error("no session host ran alone")
}

// parentOf returns the parent of process pid, or 0.
func parentOf(pid int) int {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
	if len(f) < 2 {
		return 0
	}
	ppid, _ := strconv.Atoi(f[1])
	return ppid
}

// startedBy returns the processes that run this test binary, or name it in
// their command line, and started at since or later, each as its pid and
// its command line. This test runs alone: no other test of this binary
// runs beside it, and other packages' tests run other binaries.
func startedBy(t *testing.T, since time.Time) []string {
	t.Helper()
	self, err := os.Stat("/proc/self/exe")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		dir := filepath.Join("/proc", e.Name())
		cmdline, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if err != nil {
			continue
		}
		exe, _ := os.Stat(filepath.Join(dir, "exe"))
		if !(exe != nil && os.SameFile(self, exe)) && !bytes.Contains(cmdline, []byte(os.Args[0])) {
			continue
		}
		if start, ok := proctest.Start(pid); !ok || start.Before(since.Add(-time.Second/10)) || proctest.Ended(pid) {
			continue
		}
		out = append(out, e.Name()+" "+string(bytes.ReplaceAll(bytes.TrimRight(cmdline, "\x00"), []byte{0}, []byte(" "))))
	}
	return out
}

// The copies of the test binary that a take-in rig and a terminal outside
// tmux run under names of their own, the hooks the agent copy starts, the
// rig's tmux server and the holder's command end with the test binary,
// when its timeout kills it and when a signal kills it, which run no
// t.Cleanup (#2937). The test binary runs one test that uses the fixture,
// which holds once it runs; what it started is found by the run it is
// marked with, or by an executable in the binary's own temporary
// directory, and is gone within 60 s after the binary ended. A tmux server
// and a process started beside the binary run on. The rig whose agent runs
// in a shell is there for the server: the shell keeps it up once the agent
// has ended.
func TestFixtureCopiesEndWithTheTestBinary(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("no tmux")
		}
		t.Skip("no tmux")
	}
	for _, f := range []struct {
		name, kind, run string
		want            []string // executables that run once the fixture holds
	}{
		{"take-in", "take-in", "^TestTakeInAWindowAndReleaseIt$", []string{"person-agent", "tmux"}},
		{"take-in from a shell", "take-in", "^TestTakeInSendsNothingToTheShell$", []string{"person-agent", "tmux"}},
		{"terminal outside tmux", "terminal-outside-tmux", "^TestDashboardHostTerminalsRoute$", []string{"terminal-holder", "sleep"}},
	} {
		for _, killed := range []bool{false, true} {
			name := f.name + ", killed by its timeout"
			if killed {
				name = f.name + ", killed by a signal"
			}
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				sentinel := startSentinel(t)
				ready := filepath.Join(dir, "ready")
				timeout := 10 * time.Minute
				if !killed {
					timeout = 90 * time.Second // long enough for the fixture to come up on a slow runner
				}
				var out bytes.Buffer
				cmd := exec.Command(os.Args[0], "-test.run="+f.run, "-test.count=1", "-test.v", "-test.timeout="+timeout.String())
				// What the binary leaves, its copies too, is removed after it.
				// The directory is short: sockets go in it.
				tmp, err := os.MkdirTemp("", "hx")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.RemoveAll(tmp) })
				if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
					t.Fatal(err)
				}
				cmd.Env = append(os.Environ(), holdEnv+"="+f.kind+" "+ready, "TMPDIR="+tmp)
				cmd.Stdout, cmd.Stderr = &out, &out
				// The binary holds for an hour: it ends with this test run too.
				cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				run, ok := proctest.Start(cmd.Process.Pid)
				if !ok {
					t.Fatal("the test binary's start")
				}
				var ended error
				exited := make(chan struct{})
				go func() { ended = cmd.Wait(); close(exited) }()
				t.Cleanup(func() { cmd.Process.Kill(); <-exited })
				var running []string
				for deadline := time.Now().Add(90 * time.Second); ; time.Sleep(50 * time.Millisecond) {
					if _, err := os.Stat(ready); err == nil {
						running = markedBy(t, cmd.Process.Pid, run, tmp)
						if hasExecutables(running, f.want) {
							break
						}
					}
					select {
					case <-exited:
						t.Fatalf("the test binary ended before its fixture held: %v\n%s", ended, out.String())
					default:
					}
					if time.Now().After(deadline) {
						t.Fatalf("the fixture did not hold, with %q running; found %q:\n%s", f.want, running, out.String())
					}
				}
				t.Logf("running when the test binary ends:\n%s", strings.Join(running, "\n"))
				if killed {
					cmd.Process.Kill()
				}
				<-exited
				timedOut := strings.Contains(out.String(), "panic: test timed out after "+timeout.String())
				if ended == nil || timedOut == killed {
					t.Fatalf("the test binary: %v, timed out %v:\n%s", ended, timedOut, out.String())
				}
				var left []string
				for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(100 * time.Millisecond) {
					if left = markedBy(t, cmd.Process.Pid, run, tmp); len(left) == 0 {
						break
					}
					if time.Now().After(deadline) {
						for _, p := range left {
							pid, _ := strconv.Atoi(strings.Fields(p)[0])
							syscall.Kill(pid, syscall.SIGKILL)
						}
						t.Fatalf("60 s after the test binary ended, what its fixture started runs:\n%s", strings.Join(left, "\n"))
					}
				}
				sentinel.check(t)
			})
		}
	}
}

// markedBy returns the processes that carry runMarkerEnv for the test run
// pid, which started at start, or run an executable in the directory tmp,
// and have not ended, each as its pid, its executable and its command line.
func markedBy(t *testing.T, pid int, start time.Time, tmp string) []string {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		p, err := strconv.Atoi(e.Name())
		if err != nil || p == os.Getpid() {
			continue
		}
		env, err := os.ReadFile(filepath.Join("/proc", e.Name(), "environ"))
		if err != nil {
			continue
		}
		exe, _ := os.Readlink(filepath.Join("/proc", e.Name(), "exe"))
		marked := strings.HasPrefix(exe, tmp+string(filepath.Separator))
		for _, kv := range bytes.Split(env, []byte{0}) {
			if v, ok := bytes.CutPrefix(kv, []byte(runMarkerEnv+"=")); ok {
				run, at, ok := markedRun(string(v))
				marked = marked || ok && run == pid && at.Sub(start).Abs() <= sameRun
			}
		}
		if !marked || proctest.Ended(p) {
			continue
		}
		cmdline, _ := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		out = append(out, fmt.Sprintf("%d %s %s", p, exe, bytes.ReplaceAll(bytes.TrimRight(cmdline, "\x00"), []byte{0}, []byte(" "))))
	}
	return out
}

// hasExecutables reports whether processes, as markedBy gives them, run
// each of the executables named.
func hasExecutables(processes, names []string) bool {
	for _, name := range names {
		found := false
		for _, p := range processes {
			if f := strings.Fields(p); len(f) > 1 && filepath.Base(f[1]) == name {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// sentinel is what runs beside a test binary: a tmux server of its own,
// with a pane, and a process in a group of its own.
type sentinel struct {
	socket       string
	server, pane int
	sleep        *exec.Cmd
}

func startSentinel(t *testing.T) sentinel {
	t.Helper()
	// The socket's own directory is short, whatever TMPDIR is.
	short, err := os.MkdirTemp("", "hs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(short) })
	s := sentinel{socket: filepath.Join(short, "s")}
	tmux := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("tmux", append([]string{"-S", s.socket, "-f", "/dev/null"}, args...)...)
		cmd.Env = tmuxEnv()
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("tmux %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	t.Cleanup(func() {
		kill := exec.Command("tmux", "-S", s.socket, "kill-server")
		kill.Env = tmuxEnv()
		kill.Run()
	})
	tmux("new-session", "-d", "-s", "sentinel", "exec sleep 600")
	f := strings.Fields(tmux("display-message", "-p", "-t", "sentinel", "#{pid} #{pane_pid}"))
	if len(f) != 2 {
		t.Fatalf("the sentinel server: %q", f)
	}
	s.server, _ = strconv.Atoi(f[0])
	s.pane, _ = strconv.Atoi(f[1])
	s.sleep = exec.Command("sleep", "600")
	s.sleep.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := s.sleep.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.sleep.Process.Kill(); s.sleep.Wait() })
	return s
}

// check fails the test when a process of the sentinel ended.
func (s sentinel) check(t *testing.T) {
	t.Helper()
	for what, pid := range map[string]int{"tmux server": s.server, "pane": s.pane, "process": s.sleep.Process.Pid} {
		if pid <= 1 || proctest.Ended(pid) {
			t.Errorf("the %s started beside the test binary ended", what)
		}
	}
}
