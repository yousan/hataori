package chat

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

	"github.com/yousan/hataori/internal/agent"
	fakeagent "github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/proctest"
)

// lifetimeEnv makes a run of TestHelpersEndWithTestRun the sacrificial
// test run: it starts the helpers under the directory the variable names,
// reports them ready and waits to be killed.
const lifetimeEnv = "HATAORI_CHAT_LIFETIME_DIR"

type lifetimeProcess struct {
	PID   int
	Start string
}

// lifetimeIdentity reads a process's kernel start tick, which tells a
// process from a later one that got its pid.
func lifetimeIdentity(pid int) (lifetimeProcess, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return lifetimeProcess{}, err
	}
	if end := bytes.LastIndexByte(b, ')'); end >= 0 {
		if fields := strings.Fields(string(b[end+1:])); len(fields) >= 20 {
			return lifetimeProcess{pid, fields[19]}, nil
		}
	}
	return lifetimeProcess{}, fmt.Errorf("cannot read the start tick of %d", pid)
}

func lifetimeAlive(p lifetimeProcess) bool {
	now, err := lifetimeIdentity(p.PID)
	return !os.IsNotExist(err) && (err != nil || now.Start == p.Start) && !proctest.Ended(p.PID)
}

// The session host (role host) and the fake agent (role fake) that a chat
// test starts end once the test run that started them ends, also when the
// run is killed and its t.Cleanup does not run (#2603). A process the run
// did not start is not signalled.
func TestHelpersEndWithTestRun(t *testing.T) {
	if dir := os.Getenv(lifetimeEnv); dir != "" {
		launchLifetimeHelpers(t, dir)
		if err := os.WriteFile(filepath.Join(dir, "ready"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.WriteFile(filepath.Join(dir, "cleanup"), nil, 0o600) })
		time.Sleep(2 * time.Minute)
		t.Fatal("the sacrificial run was not killed")
	}

	// The sentinel is a direct child, kept unreaped until cleanup, so its
	// pid cannot name another process meanwhile.
	sentinel := exec.Command("sleep", "180")
	if err := sentinel.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sentinel.Process.Kill(); sentinel.Wait() })
	sentinelID, err := lifetimeIdentity(sentinel.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}

	// A short directory keeps the host's socket inside it.
	dir, err := os.MkdirTemp("/tmp", "hataori-chat-lifetime-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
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
		// Only the pid files of the run's own helpers name what may be
		// signalled, and proctest refuses a pid that names another process
		// by now.
		cleanupLifetimeHelpers(dir)
		if t.Failed() {
			b, _ := os.ReadFile(log.Name())
			t.Logf("the sacrificial run's output:\n%s", b)
		}
	})
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
			break
		}
		if proctest.Ended(run.Process.Pid) || time.Now().After(deadline) {
			t.Fatal("the sacrificial run did not become ready")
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
	if len(helpers) != 2 {
		t.Fatalf("got %d helpers, want 2", len(helpers))
	}
	for _, p := range helpers {
		if !lifetimeAlive(p) {
			t.Fatalf("helper %+v ended before its test run was killed", p)
		}
		t.Logf("helper pid=%d start=%s", p.PID, p.Start)
	}

	if err := run.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	run.Wait()
	waited = true
	if _, err := os.Stat(filepath.Join(dir, "cleanup")); !os.IsNotExist(err) {
		t.Fatalf("the sacrificial run's cleanup ran or could not be checked: %v", err)
	}
	deadline := time.Now().Add(60 * time.Second)
	for _, p := range helpers {
		for lifetimeAlive(p) {
			if time.Now().After(deadline) {
				t.Fatalf("helper %+v still runs 60 s after its test run was killed", p)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if !lifetimeAlive(sentinelID) {
		t.Fatal("a process the test run did not start ended")
	}
}

func cleanupLifetimeHelpers(dir string) {
	state := filepath.Join(dir, "session")
	proctest.KillHost(filepath.Join(state, host.HostPIDFile))
	proctest.Kill(filepath.Join(state, host.PIDFile))
}

// launchLifetimeHelpers starts the real role host running the real role
// fake, as the chat tests do, and records both in helpers.json.
func launchLifetimeHelpers(t *testing.T, dir string) {
	t.Cleanup(func() { cleanupLifetimeHelpers(dir) })
	state := filepath.Join(dir, "session")
	cfg, _ := json.Marshal(fakeagent.Config{Command: []string{os.Args[0], "role", "fake"}, Hataori: os.Args[0],
		Env: []string{"PATH=" + os.Getenv("PATH")}})
	ad, err := fakeagent.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	launch, err := ad.Launch(agent.Spec{Dir: dir, StateDir: state})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := host.Start(host.Command{Path: os.Args[0], Args: []string{"role", "host"}}, state,
		host.Spec{Argv: launch.Argv, Env: launch.Env, Dir: dir, Terminal: launch.Terminal}); err != nil {
		t.Fatal(err)
	}
	// A pid file can precede the fake's TestMain. Its first output proves
	// that EndWithTest ran before the observer kills the test run.
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(time.Millisecond) {
		info, err := os.Stat(filepath.Join(state, host.EventsFile))
		if err == nil && info.Size() > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the fake agent did not start")
		}
	}
	var helpers []lifetimeProcess
	for _, file := range []string{host.HostPIDFile, host.PIDFile} {
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(time.Millisecond) {
			pid, ok := proctest.PID(filepath.Join(state, file))
			if ok && !proctest.Ended(pid) {
				p, err := lifetimeIdentity(pid)
				if err != nil {
					t.Fatal(err)
				}
				helpers = append(helpers, p)
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s names no running helper", file)
			}
		}
	}
	b, err := json.Marshal(helpers)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "helpers.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}
