package core

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yousan/hataori/internal/proctest"
)

// coreTmuxMonitorEnv carries the new-session arguments to a monitor. Its
// presence, with exactly the monitor's -test.run, makes the test binary a
// monitor.
const coreTmuxMonitorEnv = "HATAORI_CORE_TMUX_MONITOR"

const coreTmuxMonitorRun = "-test.run=^TestCoreTmuxMonitor$"

// coreTmux is a private tmux server of one test, tied to the test run.
//
// A t.Cleanup does not run when the test binary is killed or times out, so
// the server is not started by the test run itself: a monitor, the test
// binary run again in a session of its own, starts it on a socket in a
// directory the monitor creates, and holds the read end of a pipe whose
// write end only the test run has. When the test run ends, by passing,
// failing, a timeout or SIGKILL, the pipe ends, and the monitor ends that
// server alone, by its own socket. On Linux the monitor is also a child
// subreaper: the daemonized server and whatever a pane leaves behind are
// its children, and it kills and reaps them. Nothing else is signalled.
type coreTmux struct {
	// sock are the tmux arguments that name the server.
	sock []string
	// monitor is the monitor's pid.
	monitor int
}

// tmuxEnv is the environment without the variables that name the tmux
// server a test itself may run in.
func tmuxEnv() []string {
	var out []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "TMUX=") && !strings.HasPrefix(e, "TMUX_PANE=") {
			out = append(out, e)
		}
	}
	return out
}

// startCoreTmux starts a private tmux server whose first session is made
// by new-session with these arguments, and ties it to the test run.
func startCoreTmux(t *testing.T, newSession ...string) *coreTmux {
	t.Helper()
	spec, err := json.Marshal(newSession)
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	life, lifeEnd, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	out, outEnd, err := os.Pipe()
	if err != nil {
		life.Close()
		lifeEnd.Close()
		t.Fatal(err)
	}
	cmd := exec.Command(self, coreTmuxMonitorRun)
	cmd.Env = append(tmuxEnv(), coreTmuxMonitorEnv+"="+string(spec))
	cmd.ExtraFiles = []*os.File{life}
	cmd.Stdout, cmd.Stderr = outEnd, outEnd
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	life.Close()
	outEnd.Close()
	if err != nil {
		lifeEnd.Close()
		out.Close()
		t.Fatal(err)
	}
	ready := make(chan coreTmuxReady, 1)
	var log bytes.Buffer
	read := make(chan struct{})
	go func() {
		defer close(read)
		br := bufio.NewReader(out)
		var r coreTmuxReady
		if line, err := br.ReadBytes('\n'); err == nil {
			json.Unmarshal(line, &r)
		}
		ready <- r
		io.Copy(&log, br)
		out.Close()
	}()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var once sync.Once
	end := func() {
		once.Do(func() {
			lifeEnd.Close()
			select {
			case err := <-done:
				select {
				case <-read:
				case <-time.After(5 * time.Second):
				}
				if err != nil {
					t.Errorf("tmux monitor: %v\n%s", err, log.String())
				}
			case <-time.After(75 * time.Second): // past the monitor's own bounds
				t.Error("the tmux monitor did not end")
			}
		})
	}
	t.Cleanup(end)
	select {
	case r := <-ready:
		if r.Err != "" || r.Sock == "" {
			end()
			t.Fatalf("tmux monitor: %q", r.Err)
		}
		return &coreTmux{sock: []string{"-S", r.Sock, "-f", "/dev/null"}, monitor: cmd.Process.Pid}
	case <-time.After(30 * time.Second):
		end()
		t.Fatal("the tmux monitor is not ready after 30 seconds")
	}
	return nil
}

// coreTmuxReady is the monitor's first line: the server's socket, or why
// it has none.
type coreTmuxReady struct {
	Sock, Err string
}

// run runs a tmux command against the server.
func (c *coreTmux) run(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tmux", slices.Concat(c.sock, args)...)
	cmd.Env = tmuxEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("tmux %v: %v: %s", args, err, out)
	}
	return string(out), nil
}

// TestCoreTmuxMonitor is the monitor of a coreTmux, not a test: it runs
// only as the test binary run again by startCoreTmux.
func TestCoreTmuxMonitor(t *testing.T) {
	spec := os.Getenv(coreTmuxMonitorEnv)
	if spec == "" || len(os.Args) != 2 || os.Args[1] != coreTmuxMonitorRun {
		t.Skip("the tmux monitor of a test run only")
	}
	// The pipe's read end: the write end stays in the test run alone.
	life := os.NewFile(3, "test-run-lifetime")
	st, err := life.Stat()
	flags, flagErr := unix.FcntlInt(3, unix.F_GETFL, 0)
	if err != nil || st.Mode()&os.ModeNamedPipe == 0 || flagErr != nil || flags&unix.O_ACCMODE != unix.O_RDONLY {
		t.Fatal("no inherited test-run lifetime pipe")
	}
	unix.CloseOnExec(3)
	// A test run that dies before reading the ready line leaves its
	// stdout without a reader: a write there must not end the monitor
	// before it ended the server.
	signal.Ignore(syscall.SIGPIPE)
	say := func(r coreTmuxReady) {
		b, _ := json.Marshal(r)
		os.Stdout.Write(append(b, '\n'))
	}
	var newSession []string
	if err := json.Unmarshal([]byte(spec), &newSession); err != nil {
		say(coreTmuxReady{Err: err.Error()})
		t.Fatal(err)
	}
	if err := subreap(); err != nil {
		say(coreTmuxReady{Err: err.Error()})
		t.Fatal(err)
	}
	// The monitor creates the only directory it removes. It is short, for
	// a socket path's limit on macOS.
	dir, err := os.MkdirTemp("/tmp", "hc")
	if err != nil {
		say(coreTmuxReady{Err: err.Error()})
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	c := &coreTmux{sock: []string{"-S", filepath.Join(dir, "s"), "-f", "/dev/null"}}
	var server int
	defer func() {
		// Only this server, by its own socket; then, on Linux, the
		// monitor's own children, which the server and what its panes
		// left are once their parents end.
		c.run("kill-server")
		for deadline := time.Now().Add(10 * time.Second); server > 1 && !proctest.Ended(server); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Errorf("the tmux server %d did not end after kill-server", server)
				break
			}
		}
		if err := endChildren(30 * time.Second); err != nil {
			t.Error(err)
		}
	}()
	if _, err := c.run(append([]string{"new-session"}, newSession...)...); err != nil {
		say(coreTmuxReady{Err: err.Error()})
		t.Fatal(err)
	}
	pid, err := c.run("display-message", "-p", "#{pid}")
	if err == nil {
		server, err = strconv.Atoi(strings.TrimSpace(pid))
	}
	if err != nil {
		say(coreTmuxReady{Err: err.Error()})
		t.Fatal(err)
	}
	say(coreTmuxReady{Sock: c.sock[1]})
	io.Copy(io.Discard, life)
}
