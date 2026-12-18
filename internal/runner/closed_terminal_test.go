package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yousan/hataori/internal/holder"
	"github.com/yousan/hataori/internal/holder/tmux"
	"github.com/yousan/hataori/internal/proctest"
)

// closedTerminal is a closed-terminal test's private tmux server: a "held"
// pane whose shell waits for gate, then ignores SIGHUP and runs sleep, and
// a "sentinel" pane that runs sleep. The server and both panes' processes
// end with the test, also when the test binary times out or is killed
// (#2955).
type closedTerminal struct {
	prog, socket, dir, gate string
	pid                     int // the held pane's
	role                    int // the tmux-server role's
	on                      func(args ...string) []byte
}

func newClosedTerminal(t *testing.T) *closedTerminal {
	t.Helper()
	prog, err := exec.LookPath("tmux")
	if err != nil {
		t.Skip("no tmux")
	}
	root, err := os.MkdirTemp("", "hr-close")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	socket := filepath.Join(root, "s")
	on := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command(prog, append([]string{"-S", socket, "-f", "/dev/null"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("private tmux: %v: %s", err, out)
		}
		return out
	}
	t.Cleanup(func() { exec.Command(prog, "-S", socket, "kill-server").Run() })
	role := endTmuxServerWithTest(t, prog, socket)
	dir := filepath.Join(root, "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	gate := filepath.Join(root, "close")
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
	command := "exec sh -c " + quote("until [ -e "+quote(gate)+" ]; do sleep 0.02; done; trap '' HUP; exec </dev/null >/dev/null 2>&1; exec sleep 600") + " # exec " + quote(dir)
	pid, err := strconv.Atoi(strings.TrimSpace(string(on("new-session", "-d", "-s", "held", "-P", "-F", "#{pane_pid}", command))))
	if err != nil {
		t.Fatal(err)
	}
	on("set-option", "-w", "-t", "=held:", "remain-on-exit", "on")
	// Keep the private server alive even if the regression removes the
	// held pane, so cleanup can still verify the agent's server parent.
	on("new-session", "-d", "-s", "sentinel", "exec sleep 600")
	return &closedTerminal{prog: prog, socket: socket, dir: dir, gate: gate, pid: pid, role: role, on: on}
}

// This test uses a private server and a gate so the runner records the
// window before its program closes the terminal. Runtime execution is CI-only.
func TestClosedTerminalAgentSurvivesPollingAndCanBeStopped(t *testing.T) {
	c := newClosedTerminal(t)
	prog, socket, dir, gate, pid, on := c.prog, c.socket, c.dir, c.gate, c.pid, c.on
	pane := strings.TrimSpace(string(on("display-message", "-p", "-t", "=held:", "#{pane_id}")))
	env := strings.TrimSpace(string(on("display-message", "-p", "-t", pane, "#{socket_path},#{pid},0")))
	w, err := tmux.Window(env, pane, pid)
	if err != nil {
		t.Fatal(err)
	}
	var ref map[string]any
	if err := json.Unmarshal([]byte(w.Ref), &ref); err != nil {
		t.Fatal(err)
	}
	ref["dir"] = dir
	b, _ := json.Marshal(ref)
	w.Ref, w.Owned = string(b), true
	b, _ = json.Marshal(w)
	if err := os.WriteFile(filepath.Join(dir, HeldFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, tmux.PidFile), []byte(strconv.Itoa(pid)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		out, _ := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "ppid=").Output()
		if strings.TrimSpace(string(out)) == strconv.Itoa(int(ref["server"].(float64))) {
			if group, _ := syscall.Getpgid(pid); group == pid {
				syscall.Kill(-pid, syscall.SIGKILL)
			}
		}
	})
	h := &tmux.Holder{Tmux: prog, Server: []string{"-S", socket, "-f", "/dev/null"}}
	r := &Runner{Tmux: h, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// Give the server a fresh event before each poll, including after the
	// one-second liveness cache expires. It may consider the pane dead.
	var stopping atomic.Bool
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	bad := make(chan error, 1)
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			default:
			}
			l := r.polled(dir)
			if !stopping.Load() && l.State != holder.Running {
				r.endHeld(context.Background(), dir, w)
				bad <- fmt.Errorf("poll lost closed-terminal agent: %+v", l)
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	t.Cleanup(func() { cancel(); <-done })
	select {
	case err := <-bad:
		t.Fatal(err)
	case <-time.After(2*heldPoll + 100*time.Millisecond):
	}
	if _, ok := heldOf(dir); !ok {
		t.Fatal("poll removed the owned window reference")
	}
	stopping.Store(true)
	res, err := r.stop(dir, 0, 0)
	cancel()
	<-done
	if err != nil || res.Already || res.Signals == "" {
		t.Fatalf("Stop: %+v, %v", res, err)
	}
	if _, ok := heldOf(dir); ok {
		t.Fatal("Stop retained the ended window")
	}
	if err := syscall.Kill(pid, 0); err == nil {
		out, _ := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "stat=").Output()
		if stat := strings.TrimSpace(string(out)); stat != "" && !strings.HasPrefix(stat, "Z") {
			t.Fatalf("agent still runs: %s", stat)
		}
	}
}

// tmuxServerRole is the role of this test binary that ends a test's private
// tmux server, with the processes of its panes, once the test run that
// started it is gone (#2955). A test's t.Cleanup does not run when the test
// binary times out or is killed, and kill-server alone leaves running a
// pane that ignores SIGHUP.
const tmuxServerRole = "tmux-server"

// endTmuxServerWithTest starts this test binary again, in a session of its
// own, as the role that ends the private tmux server on socket once the
// test ends, however it ends. The role reads a pipe whose only write end
// this test run holds: the kernel closes it with the run, and so does the
// test's cleanup, which waits for the role to end the server. It returns
// the role's pid.
func endTmuxServerWithTest(t *testing.T, prog, socket string) int {
	t.Helper()
	r, w, err := os.Pipe() // close-on-exec: no tmux client or server holds w
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "role", tmuxServerRole, prog, socket)
	cmd.ExtraFiles = []*os.File{r}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	r.Close()
	if err != nil {
		w.Close()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		w.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("ending the private tmux server: %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Error("the private tmux server's role did not end")
		}
	})
	return cmd.Process.Pid
}

// endTmuxServer is the tmux-server role. Once the pipe on fd 3 closes, it
// ends the tmux server that answers on socket, as proctest.KillHost ends a
// host: the server is stopped first, then its children, the panes, are
// killed with the process groups they lead, and then the server. Nothing
// else is signalled. A tmux client that the test run started just before it
// died may still be starting the server, so the role looks for a few
// seconds before it ends with no server to end. Started without the pipe,
// it ends at once and signals nothing.
func endTmuxServer(prog, socket string) int {
	lifetime := os.NewFile(3, "test run")
	st, err := lifetime.Stat()
	if err != nil || st.Mode()&os.ModeNamedPipe == 0 {
		return 2
	}
	if flags, err := unix.FcntlInt(lifetime.Fd(), unix.F_GETFL, 0); err != nil || flags&unix.O_ACCMODE != unix.O_RDONLY {
		return 2
	}
	if _, err := io.Copy(io.Discard, lifetime); err != nil {
		return 2
	}
	dir, err := os.MkdirTemp("", "runner-tmux-")
	if err != nil {
		return 1
	}
	defer os.RemoveAll(dir)
	pidFile := filepath.Join(dir, "server.pid")
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if pid, ok := tmuxServerPID(prog, socket); ok {
			// Written after the server started: KillHost signals only
			// the process it was written for.
			if err := writePID(pidFile, pid); err != nil {
				return 1
			}
			proctest.KillHost(pidFile)
			return 0
		}
		if time.Now().After(deadline) {
			return 0
		}
	}
}

// tmuxServerPID returns the pid of the tmux server that answers on socket.
// It never starts a server.
func tmuxServerPID(prog, socket string) (int, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, prog, "-S", socket, "list-sessions", "-F", "#{pid}").Output()
	if err != nil {
		return 0, false
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return 0, false
	}
	pid, err := strconv.Atoi(fields[0])
	return pid, err == nil && pid > 1
}

// closedTerminalLeftEnv makes TestClosedTerminalFixtureLeftRunning run: it
// names the directory it reports to.
const closedTerminalLeftEnv = "HATAORI_RUNNER_CLOSED_TERMINAL_LEFT"

// closedTerminalReport names the processes of a closed-terminal fixture.
type closedTerminalReport struct {
	Socket                       string
	Server, Held, Sentinel, Role int
}

// TestClosedTerminalFixtureLeftRunning is run only by
// TestClosedTerminalFixtureEndsWithTestRun, in a test binary of its own. It
// sets up the closed-terminal fixture, lets the held pane ignore SIGHUP and
// sleep, reports the fixture's processes, and blocks until the binary times
// out or is killed: no cleanup of the test runs.
func TestClosedTerminalFixtureLeftRunning(t *testing.T) {
	out := os.Getenv(closedTerminalLeftEnv)
	if out == "" {
		t.Skip("run by TestClosedTerminalFixtureEndsWithTestRun")
	}
	c := newClosedTerminal(t)
	if err := os.WriteFile(c.gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		b, _ := exec.Command("ps", "-p", strconv.Itoa(c.pid), "-o", "comm=").Output()
		if strings.TrimSpace(string(b)) == "sleep" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the held pane does not sleep: %q", b)
		}
	}
	report := closedTerminalReport{Socket: c.socket, Held: c.pid, Role: c.role}
	var err error
	if report.Server, err = strconv.Atoi(strings.TrimSpace(string(c.on("display-message", "-p", "-t", "=held:", "#{pid}")))); err != nil {
		t.Fatal(err)
	}
	if report.Sentinel, err = strconv.Atoi(strings.TrimSpace(string(c.on("display-message", "-p", "-t", "=sentinel:", "#{pane_pid}")))); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(out, "ready.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(out, "ready")); err != nil {
		t.Fatal(err)
	}
	select {}
}

// The closed-terminal fixture's private server, the held pane's sleep that
// ignores SIGHUP, the sentinel pane's sleep and the role that ends them
// all end once the test binary
// that started them ended by its timeout or was killed, neither of which
// runs the test's cleanups; another test's private server and an unrelated
// process are left alone (#2955).
func TestClosedTerminalFixtureEndsWithTestRun(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("checked on Linux")
	}
	theirs := newClosedTerminal(t)
	theirServer, err := strconv.Atoi(strings.TrimSpace(string(theirs.on("display-message", "-p", "-t", "=sentinel:", "#{pid}"))))
	if err != nil {
		t.Fatal(err)
	}
	theirSentinel, err := strconv.Atoi(strings.TrimSpace(string(theirs.on("display-message", "-p", "-t", "=sentinel:", "#{pane_pid}"))))
	if err != nil {
		t.Fatal(err)
	}
	unrelated := exec.Command("sleep", "600")
	if err := unrelated.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { unrelated.Process.Kill(); unrelated.Wait() })
	kept := map[string]int{"their server": theirServer, "their sentinel": theirSentinel, "unrelated": unrelated.Process.Pid}
	keptStart := map[string]time.Time{}
	for name, pid := range kept {
		start, ok := proctest.Start(pid)
		if !ok {
			t.Fatalf("%s: no start", name)
		}
		keptStart[name] = start
	}
	for _, end := range []string{"timeout", "kill"} {
		t.Run(end, func(t *testing.T) {
			t.Parallel()
			out := t.TempDir()
			timeout := "10m"
			if end == "timeout" {
				timeout = "30s"
			}
			cmd := exec.Command(os.Args[0], "-test.run=^TestClosedTerminalFixtureLeftRunning$", "-test.timeout="+timeout)
			cmd.Env = append(os.Environ(), closedTerminalLeftEnv+"="+out)
			log, err := os.Create(filepath.Join(out, "log"))
			if err != nil {
				t.Fatal(err)
			}
			defer log.Close()
			cmd.Stdout, cmd.Stderr = log, log
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			t.Cleanup(func() { cmd.Process.Kill() })
			logged := func() string { b, _ := os.ReadFile(log.Name()); return string(b) }
			var report closedTerminalReport
			for deadline := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
				if b, err := os.ReadFile(filepath.Join(out, "ready")); err == nil {
					if err := json.Unmarshal(b, &report); err != nil {
						t.Fatal(err)
					}
					break
				}
				select {
				case err := <-done:
					t.Fatalf("the test binary ended (%v) before its fixture ran:\n%s", err, logged())
				default:
				}
				if time.Now().After(deadline) {
					t.Fatalf("the fixture did not start:\n%s", logged())
				}
			}
			left := map[string]int{"server": report.Server, "held sleep": report.Held, "sentinel sleep": report.Sentinel, "tmux-server role": report.Role}
			leftStart := map[string]time.Time{}
			for name, pid := range left {
				start, ok := proctest.Start(pid)
				if !ok || proctest.Ended(pid) {
					t.Fatalf("%s (%d) does not run", name, pid)
				}
				leftStart[name] = start
			}
			runs := func(pid int, start time.Time) bool {
				s, ok := proctest.Start(pid)
				return ok && !proctest.Ended(pid) && s.Sub(start).Abs() < time.Second
			}
			t.Cleanup(func() { // only when the test fails
				exec.Command(theirs.prog, "-S", report.Socket, "kill-server").Run()
				for name, pid := range left {
					if runs(pid, leftStart[name]) {
						syscall.Kill(pid, syscall.SIGKILL)
					}
				}
			})
			if end == "kill" {
				cmd.Process.Kill()
			}
			select {
			case err := <-done:
				if err == nil {
					t.Fatalf("the test binary passed:\n%s", logged())
				}
			case <-time.After(time.Minute):
				t.Fatalf("the test binary did not end:\n%s", logged())
			}
			ended := time.Now()
			for {
				var alive []string
				for name, pid := range left {
					if runs(pid, leftStart[name]) {
						alive = append(alive, name)
					}
				}
				if len(alive) == 0 {
					break
				}
				if time.Since(ended) > time.Minute {
					t.Fatalf("%v run a minute after the test binary ended:\n%s", alive, logged())
				}
				time.Sleep(50 * time.Millisecond)
			}
			for name, pid := range kept {
				if !runs(pid, keptStart[name]) {
					t.Errorf("%s (%d) was ended", name, pid)
				}
			}
		})
	}
}
