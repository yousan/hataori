package host

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/proctest"
)

// lifetimeEnv makes a run of TestHostHelpersEndWithTestRun the sacrificial
// test run: it starts hosts under the directory the variable names, reports
// them ready and waits to be killed.
const lifetimeEnv = "HATAORI_HOST_LIFETIME_STATE"

// lifetimeModes are the hosts the sacrificial run starts, one for each way
// a host runs its command: in a pipe and on a terminal.
var lifetimeModes = []struct {
	name     string
	terminal bool
}{{"pipe", false}, {"terminal", true}}

// A session host, and the command it runs, end once the test run that
// started them ends, also when the run is killed and its t.Cleanup does not
// run (#2301). A process the run did not start is not signalled.
func TestHostHelpersEndWithTestRun(t *testing.T) {
	if root := os.Getenv(lifetimeEnv); root != "" {
		sacrificialHostRun(t, root)
		return
	}

	// The sentinel is a direct child, kept unreaped until cleanup, so its
	// pid cannot name another process meanwhile.
	sentinel := exec.Command("sleep", "120")
	if err := sentinel.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sentinel.Process.Kill()
		sentinel.Wait()
	})

	// A short directory keeps each host's socket inside it, also where
	// TMPDIR is long (macOS): a killed host leaves no socket elsewhere.
	root, err := os.MkdirTemp("/tmp", "hataori-host-lifetime-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	log, err := os.Create(filepath.Join(root, "run.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	run := exec.Command(os.Args[0], "-test.run=^TestHostHelpersEndWithTestRun$", "-test.timeout=150s")
	run.Env = append(os.Environ(), lifetimeEnv+"="+root)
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
		// Only the pid files of the run's own hosts name what may be
		// signalled; Kill and KillHost refuse a pid that names another
		// process by now. Nothing is looked up by name.
		for _, m := range lifetimeModes {
			killGroups(filepath.Join(root, m.name))
		}
		if t.Failed() {
			b, _ := os.ReadFile(log.Name())
			t.Logf("the sacrificial test run's output:\n%s", b)
		}
	})
	waitForWithin(t, "the sacrificial run's hosts", 60*time.Second, func() bool {
		_, err := os.Stat(filepath.Join(root, "ready"))
		return err == nil
	})
	var helpers []int
	for _, m := range lifetimeModes {
		for _, f := range []string{HostPIDFile, PIDFile} {
			pid, ok := proctest.PID(filepath.Join(root, m.name, f))
			if !ok || proctest.Ended(pid) {
				t.Fatalf("%s/%s names no running helper", m.name, f)
			}
			t.Logf("%s/%s: pid %d", m.name, f, pid)
			helpers = append(helpers, pid)
		}
	}
	// The guards poll while the run still runs: the helpers stay.
	time.Sleep(time.Second)
	for _, pid := range helpers {
		if proctest.Ended(pid) {
			t.Fatalf("helper %d ended while its test run runs", pid)
		}
	}

	if err := run.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	run.Wait()
	waited = true
	deadline := time.Now().Add(60 * time.Second)
	for _, pid := range helpers {
		for !proctest.Ended(pid) {
			if time.Now().After(deadline) {
				t.Fatalf("helper %d runs 60 s after its test run was killed", pid)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if proctest.Ended(sentinel.Process.Pid) {
		t.Fatal("a process the test run did not start ended")
	}
}

// sacrificialHostRun starts a host for each mode under root, writes ready
// once each host and its command run, and waits to be killed.
func sacrificialHostRun(t *testing.T, root string) {
	for _, m := range lifetimeModes {
		dir := filepath.Join(root, m.name)
		// A directory that is there already is not this run's.
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { killGroups(dir) }) // when the run ends by itself
		if _, err := Start(hostCommand(), dir, Spec{Argv: self("echo"), Env: []string{}, Terminal: m.terminal}); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "each host and its command", func() bool {
		for _, m := range lifetimeModes {
			for _, f := range []string{HostPIDFile, PIDFile} {
				pid, ok := proctest.PID(filepath.Join(root, m.name, f))
				if !ok || proctest.Ended(pid) {
					return false
				}
			}
		}
		return true
	})
	if err := os.WriteFile(filepath.Join(root, "ready"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Minute)
	t.Fatal("the test run was not killed")
}
