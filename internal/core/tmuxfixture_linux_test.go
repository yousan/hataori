package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/yousan/hataori/internal/proctest"
)

// subreap makes the monitor a child subreaper: the daemonized tmux server,
// and what a pane leaves when its parent ends, become its children.
func subreap() error {
	return unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0)
}

// ownChildren returns this process's children, read without starting a
// process that would be one more.
func ownChildren() ([]int, error) {
	tasks, err := os.ReadDir("/proc/self/task")
	if err != nil {
		return nil, err
	}
	var out []int
	for _, task := range tasks {
		b, err := os.ReadFile(filepath.Join("/proc/self/task", task.Name(), "children"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, f := range strings.Fields(string(b)) {
			pid, err := strconv.Atoi(f)
			if err != nil {
				return nil, err
			}
			if pid > 1 && !slices.Contains(out, pid) {
				out = append(out, pid)
			}
		}
	}
	return out, nil
}

// endChildren kills and reaps the monitor's children until it has none.
// A child's pid stays its own until it is reaped here, and nothing else
// in the monitor reaps, so no pid signalled names another process. A child
// that ends lets its own children become the monitor's, which the next
// round kills.
func endChildren(within time.Duration) error {
	deadline := time.Now().Add(within)
	for {
		kids, err := ownChildren()
		if err != nil {
			return err
		}
		for _, pid := range kids {
			if !proctest.Ended(pid) {
				syscall.Kill(pid, syscall.SIGKILL)
			}
		}
		for {
			var ws unix.WaitStatus
			if pid, err := unix.Wait4(-1, &ws, unix.WNOHANG, nil); pid <= 0 || err != nil {
				break
			}
		}
		if len(kids) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the tmux monitor's children %v did not end", kids)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// procID is one process: its pid and when it started, so that a pid
// given to another process later is not taken for it.
type procID struct {
	PID   int
	Start time.Time
}

func procIdentity(pid int) (procID, bool) {
	start, ok := proctest.Start(pid)
	return procID{pid, start}, ok && pid > 1
}

// ended reports whether the process has ended: it is gone, a zombie, or
// its pid now names a process that started at another time.
func (p procID) ended() (bool, error) {
	if p.PID <= 1 || p.Start.IsZero() {
		return false, errors.New("unknown process identity")
	}
	if now, ok := procIdentity(p.PID); ok {
		if now.Start.Sub(p.Start).Abs() >= 20*time.Millisecond {
			return true, nil
		}
		return proctest.Ended(p.PID), nil
	}
	if errors.Is(syscall.Kill(p.PID, 0), syscall.ESRCH) {
		return true, nil
	}
	return false, fmt.Errorf("cannot tell whether process %d ended", p.PID)
}

const coreTmuxSacrificeEnv = "HATAORI_CORE_TMUX_SACRIFICE"

// coreTmuxReport is what a sacrificed test run started: the sockets of its
// tmux servers, and each process by role.
type coreTmuxReport struct {
	Sockets []string
	Roles   map[string]procID
}

// TestCoreTmuxSacrifice starts the fixtures of TestHostScreenReadsATmuxPane
// and TestOperateHostStoresNothingTyped, reports their processes and waits
// to be killed. It runs only as the test binary run again by
// TestCoreTmuxEndsWithTestRun.
func TestCoreTmuxSacrifice(t *testing.T) {
	out := os.Getenv(coreTmuxSacrificeEnv)
	if out == "" {
		t.Skip("a sacrificed test run only")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	screen := startScreenTmux(t, dir)
	ready, got := filepath.Join(dir, "ready"), filepath.Join(dir, "got")
	input := startInputTmux(t, ready, got)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the input pane is not ready after 10 seconds")
		}
	}
	// What the input pane reads, so that it goes on to its sleep.
	if _, err := input.run("send-keys", "-t", "typing:0", "-l", typedMarker); err != nil {
		t.Fatal(err)
	}
	if _, err := input.run("send-keys", "-t", "typing:0", "Enter"); err != nil {
		t.Fatal(err)
	}
	report := coreTmuxReport{Roles: map[string]procID{}}
	for _, f := range []struct {
		name, session string
		c             *coreTmux
	}{{"screen", "hataori-test", screen}, {"input", "typing", input}} {
		report.Sockets = append(report.Sockets, f.c.sock[1])
		pids := map[string]int{f.name + " monitor": f.c.monitor}
		for role, format := range map[string]string{"server": "#{pid}", "pane": "#{pane_pid}"} {
			s, err := f.c.run("display-message", "-p", "-t", f.session+":0", format)
			if err != nil {
				t.Fatal(err)
			}
			if pids[f.name+" "+role], err = strconv.Atoi(strings.TrimSpace(s)); err != nil {
				t.Fatal(err)
			}
		}
		// The pane's shell runs sleep in its own place.
		pane := pids[f.name+" pane"]
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if b, _ := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pane), "comm")); strings.TrimSpace(string(b)) == "sleep" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("the %s pane does not run sleep after 10 seconds", f.name)
			}
		}
		for role, pid := range pids {
			if pid == 0 {
				continue // no monitor
			}
			p, ok := procIdentity(pid)
			if !ok {
				t.Fatalf("no identity of the %s", role)
			}
			report.Roles[role] = p
		}
	}
	b, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "report.tmp"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(out, "report.tmp"), filepath.Join(out, "report.json")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Minute) // the outer test ends this run first
}

// The internal/core test binary, with both tmux fixtures, is ended once by
// its -test.timeout and once by SIGKILL, so no t.Cleanup runs. Within 60
// seconds both private tmux servers, their panes and the panes' sleep are
// gone, and an unrelated sleep still runs.
func TestCoreTmuxEndsWithTestRun(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("tmux is not installed; CI must run this test")
		}
		t.Skip("no tmux")
	}
	sentinel := exec.Command("sleep", "600")
	if err := sentinel.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sentinel.Process.Kill(); sentinel.Wait() })
	unrelated, ok := procIdentity(sentinel.Process.Pid)
	if !ok {
		t.Fatal("no identity of the sentinel")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, timeout string }{{"timeout", "20s"}, {"kill", "90s"}} {
		t.Run(c.name, func(t *testing.T) {
			out := t.TempDir()
			logPath := filepath.Join(out, "run.log")
			log, err := os.Create(logPath)
			if err != nil {
				t.Fatal(err)
			}
			defer log.Close()
			run := exec.Command(self, "-test.run=^TestCoreTmuxSacrifice$", "-test.timeout="+c.timeout)
			run.Env = append(tmuxEnv(), coreTmuxSacrificeEnv+"="+out)
			run.Stdout, run.Stderr = log, log
			if err := run.Start(); err != nil {
				t.Fatal(err)
			}
			exited := make(chan struct{})
			go func() { run.Wait(); close(exited) }()
			t.Cleanup(func() { run.Process.Kill(); <-exited })
			var report coreTmuxReport
			for {
				if b, err := os.ReadFile(filepath.Join(out, "report.json")); err == nil {
					if err := json.Unmarshal(b, &report); err != nil {
						t.Fatal(err)
					}
					break
				}
				select {
				case <-exited:
					b, _ := os.ReadFile(logPath)
					t.Fatalf("the test run ended before it reported its fixtures:\n%s", b)
				case <-time.After(20 * time.Millisecond):
				}
			}
			t.Logf("fixture processes: %+v", report.Roles)
			// Should the fixtures outlive the run, end them by their own
			// sockets, so that the leak this test finds stays no longer.
			t.Cleanup(func() {
				for _, s := range report.Sockets {
					cmd := exec.Command("tmux", "-S", s, "kill-server")
					cmd.Env = tmuxEnv()
					cmd.Run()
				}
			})
			if len(report.Sockets) != 2 {
				t.Fatalf("report %+v", report)
			}
			for _, role := range []string{"screen server", "screen pane", "input server", "input pane"} {
				if _, ok := report.Roles[role]; !ok {
					t.Fatalf("the report has no %s: %+v", role, report)
				}
			}
			if c.name == "kill" {
				if err := run.Process.Kill(); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case <-exited:
			case <-time.After(60 * time.Second):
				t.Fatal("the test run did not end")
			}
			if b, _ := os.ReadFile(logPath); c.name == "timeout" && !strings.Contains(string(b), "test timed out") {
				t.Fatalf("the test run did not end by its timeout:\n%s", b)
			}
			deadline := time.Now().Add(60 * time.Second)
			for {
				var alive []string
				for role, p := range report.Roles {
					ended, err := p.ended()
					if err != nil {
						t.Fatalf("%s: %v", role, err)
					}
					if !ended {
						alive = append(alive, role)
					}
				}
				for _, s := range report.Sockets {
					cmd := exec.Command("tmux", "-S", s, "list-sessions")
					cmd.Env = tmuxEnv()
					if cmd.Run() == nil {
						alive = append(alive, "the server on "+s)
					}
				}
				if len(alive) == 0 {
					break
				}
				if time.Now().After(deadline) {
					slices.Sort(alive)
					t.Fatalf("still running 60 seconds after the test run ended: %v", alive)
				}
				time.Sleep(50 * time.Millisecond)
			}
		})
	}
	if ended, err := unrelated.ended(); err != nil || ended {
		t.Fatalf("the unrelated sleep was signalled: ended %v, %v", ended, err)
	}
}
