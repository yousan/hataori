package reportturn

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/proctest"
)

const lifetimeEnv = "HATAORI_REPORTTURN_LIFETIME_DIR"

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
	for _, role := range []string{"host", "short-host"} {
		proctest.KillHost(filepath.Join(dir, role, host.HostPIDFile))
		proctest.Kill(filepath.Join(dir, role, host.PIDFile))
	}
}

func launchLifetimeHelpers(t *testing.T, dir string) {
	t.Cleanup(func() { cleanupLifetimeHelpers(dir) })
	var pids []int
	for _, role := range []string{"host", "short-host"} {
		state := filepath.Join(dir, role)
		if _, err := host.Start(host.Command{Path: os.Args[0], Args: []string{"report-test-role", role}, Env: []string{lifetimeEnv + "=" + dir}}, state,
			host.Spec{Argv: []string{os.Args[0], "report-test-role", "fake"}, Dir: dir, Env: []string{"PATH=" + os.Getenv("PATH")}}); err != nil {
			t.Fatal(err)
		}

		// A PID file can precede the fake's TestMain. Its first output proves
		// EndWithTest has run before the observer kills the test run.
		for deadline := time.Now().Add(time.Second); ; time.Sleep(time.Millisecond) {
			info, err := os.Stat(filepath.Join(state, host.EventsFile))
			if err == nil && info.Size() > 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s fake did not become ready", role)
			}
		}
		for _, file := range []string{host.HostPIDFile, host.PIDFile} {
			for deadline := time.Now().Add(time.Second); ; time.Sleep(time.Millisecond) {
				pid, ok := proctest.PID(filepath.Join(state, file))
				if ok && !proctest.Ended(pid) {
					pids = append(pids, pid)
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("%s/%s does not identify a helper", role, file)
				}
			}
		}
	}
	recordLifetimeHelpers(t, dir, pids)
}
