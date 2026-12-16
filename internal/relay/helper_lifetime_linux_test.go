package relay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/proctest"
)

const lifetimeEnv = "HATAORI_RELAY_LIFETIME_DIR"

type lifetimeProcess struct {
	PID   int
	Start string
}

// Read kernel start ticks, avoiding wall-clock conversion and PID reuse.
func lifetimeIdentity(pid int) (lifetimeProcess, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return lifetimeProcess{}, err
	}
	end := bytes.LastIndexByte(b, ')')
	if end >= 0 {
		fields := strings.Fields(string(b[end+1:]))
		if len(fields) >= 20 {
			return lifetimeProcess{pid, fields[19]}, nil
		}
	}
	return lifetimeProcess{}, fmt.Errorf("cannot read start tick for %d", pid)
}

func lifetimeAlive(p lifetimeProcess) bool {
	now, err := lifetimeIdentity(p.PID)
	return !os.IsNotExist(err) && (err != nil || now.Start == p.Start) && !proctest.Ended(p.PID)
}

// The observer kills a separate test run, bypassing all of its t.Cleanup.
// Only private PID files and the observer's direct children authorize cleanup.
func TestHelpersEndWithTestRun(t *testing.T) {
	if dir := os.Getenv(lifetimeEnv); dir != "" {
		launchLifetimeHelpers(t, dir)
		if err := os.WriteFile(filepath.Join(dir, "ready"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.WriteFile(filepath.Join(dir, "cleanup"), nil, 0600) })
		time.Sleep(2 * time.Minute)
		t.Fatal("sacrificial run was not killed")
	}
	sentinel := exec.Command("sleep", "180")
	if err := sentinel.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sentinel.Process.Kill(); sentinel.Wait() })
	sentinelID, err := lifetimeIdentity(sentinel.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	log, err := os.Create(filepath.Join(dir, "run.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	run := exec.Command(os.Args[0], "-test.run=^TestHelpersEndWithTestRun$", "-test.timeout=150s")
	run.Env = append(os.Environ(), lifetimeEnv+"="+dir)
	run.Stdout, run.Stderr = log, log
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	t.Cleanup(func() {
		if !waited {
			run.Process.Kill()
			run.Wait()
		}
		cleanupLifetimeHelpers(dir)
		if t.Failed() {
			b, _ := os.ReadFile(log.Name())
			t.Logf("sacrificial run:\n%s", b)
		}
	})
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
			break
		}
		if proctest.Ended(run.Process.Pid) || time.Now().After(deadline) {
			t.Fatal("sacrificial run did not become ready")
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "helpers.json"))
	if err != nil {
		t.Fatal(err)
	}
	var helpers []lifetimeProcess
	if err := json.Unmarshal(b, &helpers); err != nil {
		t.Fatal(err)
	}
	if len(helpers) != 4 {
		t.Fatalf("got %d helpers, want 4", len(helpers))
	}
	for _, p := range helpers {
		if !lifetimeAlive(p) {
			t.Fatalf("helper %+v ended before SIGKILL", p)
		}
		t.Logf("helper pid=%d start=%s", p.PID, p.Start)
	}
	if err := run.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	run.Wait()
	waited = true
	if _, err := os.Stat(filepath.Join(dir, "cleanup")); !os.IsNotExist(err) {
		t.Fatalf("cleanup ran or could not be checked: %v", err)
	}
	deadline := time.Now().Add(60 * time.Second)
	for _, p := range helpers {
		for lifetimeAlive(p) {
			if time.Now().After(deadline) {
				t.Fatalf("helper %+v still runs 60 s after SIGKILL", p)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if !lifetimeAlive(sentinelID) {
		t.Fatal("unrelated sentinel did not survive")
	}
}

func recordLifetimeHelpers(t *testing.T, dir string, pids []int) {
	t.Helper()
	var helpers []lifetimeProcess
	for _, pid := range pids {
		p, err := lifetimeIdentity(pid)
		if err != nil {
			t.Fatal(err)
		}
		if !lifetimeAlive(p) {
			t.Fatalf("helper %d is not alive", pid)
		}
		helpers = append(helpers, p)
	}
	b, err := json.Marshal(helpers)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "helpers.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
}

func cleanupLifetimeHelpers(dir string) {
	proctest.KillHost(filepath.Join(dir, "daemon.pid"))
	proctest.KillHost(filepath.Join(dir, "guard.pid"))
}

func launchLifetimeHelpers(t *testing.T, dir string) {
	root := filepath.Join(dir, "daemon")
	for _, sub := range []string{"state", "agent-config"} {
		if err := os.MkdirAll(filepath.Join(root, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	out, err := os.Create(filepath.Join(dir, "daemon.out"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { out.Close() })
	daemon := exec.Command(os.Args[0], "role", "daemon", root)
	daemon.Stdout, daemon.Stderr = out, os.Stderr
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupLifetimeHelpers(dir); daemon.Process.Kill(); daemon.Wait() })
	if err := os.WriteFile(filepath.Join(dir, "daemon.pid"), []byte(strconv.Itoa(daemon.Process.Pid)), 0600); err != nil {
		t.Fatal(err)
	}

	// Linux's daemon uses Pdeathsig directly. Start the real guard separately,
	// with a daemon pipe and a second lingering fake login, to cover that role.
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { read.Close(); write.Close() })
	guard := exec.Command(os.Args[0], "role", "guard", os.Args[0], "role", "fake", "login", "--config", root, "--linger")

	guardOut, err := os.Create(filepath.Join(dir, "guard.out"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { guardOut.Close() })
	guard.Stdout, guard.Stderr = guardOut, os.Stderr
	guard.ExtraFiles = []*os.File{read}
	guard.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := guard.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cleanupLifetimeHelpers(dir); guard.Process.Kill(); guard.Wait() })
	if err := os.WriteFile(filepath.Join(dir, "guard.pid"), []byte(strconv.Itoa(guard.Process.Pid)), 0600); err != nil {
		t.Fatal(err)
	}
	read.Close()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		b, err := os.ReadFile(out.Name())
		if err != nil {
			t.Fatal(err)
		}
		fakePID, err := strconv.Atoi(strings.TrimSpace(string(b)))

		// Match PPID in stat, as proctest does. task/*/children is optional
		// kernel functionality and is not available on every Linux runner.
		entries, errEntries := os.ReadDir("/proc")
		if errEntries != nil {
			t.Fatal(errEntries)
		}
		var children []int
		for _, entry := range entries {
			pid, err := strconv.Atoi(entry.Name())
			if err != nil {
				continue
			}
			stat, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
			if err != nil {
				continue
			}
			end := bytes.LastIndexByte(stat, ')')
			if end < 0 {
				continue
			}
			fields := strings.Fields(string(stat[end+1:]))
			if len(fields) >= 2 && fields[1] == strconv.Itoa(guard.Process.Pid) {
				children = append(children, pid)
			}
		}
		guardOutput, _ := os.Stat(guardOut.Name())
		if err == nil && fakePID > 1 && len(children) == 1 && guardOutput != nil && guardOutput.Size() > 0 {
			guardedPID := children[0]
			// Confirm both fake roles reached their real login implementation.
			for _, pid := range []int{fakePID, guardedPID} {
				args, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
				if err != nil || !bytes.Contains(args, []byte("role\x00fake\x00login\x00")) || !bytes.Contains(args, []byte("--linger")) {
					t.Fatalf("not a lingering fake login: %q (%v)", args, err)
				}
			}
			recordLifetimeHelpers(t, dir, []int{daemon.Process.Pid, fakePID, guard.Process.Pid, guardedPID})
			return
		}
		if proctest.Ended(daemon.Process.Pid) || proctest.Ended(guard.Process.Pid) || time.Now().After(deadline) {
			t.Fatalf("helpers did not start: %s", b)
		}
	}
}
