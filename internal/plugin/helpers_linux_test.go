package plugin

import (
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

// helpersLeftEnv makes TestHelpersLeftRunning run: it names the directory
// it writes its helpers' pids to.
const helpersLeftEnv = "HATAORI_PLUGIN_HELPERS_LEFT"

// TestHelpersLeftRunning is run only by TestHelpersEndWithTheTestBinary,
// in a test binary of its own. It starts a fixture group and a runner with
// a plugin that ignores SIGTERM, writes their leaders' and children's pids,
// and blocks until it is killed or its parent is gone. No cleanup of the
// test runs.
func TestHelpersLeftRunning(t *testing.T) {
	dir := os.Getenv(helpersLeftEnv)
	if dir == "" {
		t.Skip("run by TestHelpersEndWithTheTestBinary")
	}
	leader, child, _, _ := groupWithStop(t, "", "")
	_, stubborn := stubbornPlugin(t)
	var pids []string
	for _, pid := range append([]int{leader, child}, stubborn...) {
		pids = append(pids, strconv.Itoa(pid))
	}
	tmp := filepath.Join(dir, "pids.tmp")
	if err := os.WriteFile(tmp, []byte(strings.Join(pids, " ")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(dir, "pids")); err != nil {
		t.Fatal(err)
	}
	// Until the test run that started it is gone: it is killed first.
	parent := os.Getppid()
	for os.Getppid() == parent {
		time.Sleep(100 * time.Millisecond)
	}
}

// The processes the plugin tests start end once the test binary that
// started them is killed, when no cleanup of the tests runs (#2902): a
// fixture group's leader and its child, and a plugin's leader and a child
// that ignores SIGTERM.
func TestHelpersEndWithTheTestBinary(t *testing.T) {
	dir := t.TempDir()
	tmp := filepath.Join(dir, "tmp") // the killed binary's temporary files
	if err := os.Mkdir(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelpersLeftRunning$", "-test.timeout=5m")
	cmd.Env = append(os.Environ(), helpersLeftEnv+"="+dir, "TMPDIR="+tmp)
	var out syncBuffer // read on failure while the binary may still write
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() { cmd.Process.Kill() })

	var pids []int
	starts := map[int]time.Time{}
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
		if b, err := os.ReadFile(filepath.Join(dir, "pids")); err == nil {
			for _, f := range strings.Fields(string(b)) {
				pid, err := strconv.Atoi(f)
				if err != nil {
					t.Fatalf("pids: %q", b)
				}
				pids = append(pids, pid)
			}
			break
		}
		select {
		case err := <-done:
			t.Fatalf("the test binary ended (%v) before its helpers ran:\n%s", err, out.String())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("the helpers did not start:\n%s", out.String())
		}
	}
	if len(pids) != 4 {
		t.Fatalf("pids: %v", pids)
	}
	for _, pid := range pids {
		start, ok := proctest.Start(pid)
		if !ok || proctest.Ended(pid) {
			t.Fatalf("helper %d does not run", pid)
		}
		starts[pid] = start
	}
	// When the test fails, what is left is killed: only a process that
	// still started when the recorded one did.
	t.Cleanup(func() {
		for pid, start := range starts {
			if same(pid, start) {
				syscall.Kill(pid, syscall.SIGKILL)
			}
		}
	})

	cmd.Process.Kill()
	select {
	case <-done:
	case <-time.After(time.Minute):
		t.Fatalf("the test binary did not end:\n%s", out.String())
	}
	killed := time.Now()
	for _, pid := range pids {
		for same(pid, starts[pid]) && time.Since(killed) < time.Minute {
			time.Sleep(50 * time.Millisecond)
		}
		if same(pid, starts[pid]) {
			t.Errorf("helper %d runs %s after the test binary was killed", pid, time.Since(killed).Round(time.Second))
		}
	}
	if t.Failed() {
		t.Logf("the test binary's output:\n%s", out.String())
	}
}

// same reports whether process pid runs and is the one that started at
// start, not another that got its pid.
func same(pid int, start time.Time) bool {
	s, ok := proctest.Start(pid)
	return ok && !proctest.Ended(pid) && s.Sub(start).Abs() < time.Second
}
