package fake

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/proctest"
)

const lifetimeDirEnv = "HATAORI_FAKE_LIFETIME_TEST_DIR"

// Use the kernel's start tick directly: proctest.Start converts it to wall
// time, so repeated reads can differ slightly even for the same process.
func lifetimeStart(pid int) (string, error) {
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return "", err
	}
	end := bytes.LastIndexByte(b, ')')
	if end >= 0 {
		fields := strings.Fields(string(b[end+1:]))
		if len(fields) >= 20 {
			return fields[19], nil
		}
	}
	return "", fmt.Errorf("cannot read start tick for %d", pid)
}

// The sacrificial run starts the real role host and role fake, then waits
// with both alive. Killing it bypasses its normal cleanup.
func TestFakeHelpersEndWithTestRun(t *testing.T) {
	if dir := os.Getenv(lifetimeDirEnv); dir != "" {
		t.Cleanup(func() {
			killGroups(dir)
			os.WriteFile(filepath.Join(dir, "cleanup"), nil, 0o600)
		})
		a := adapter(t, false)
		spec := agent.Spec{StateDir: dir}
		launch, err := a.Launch(spec)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := host.Start(host.Command{Path: os.Args[0], Args: []string{"role", "host"}}, dir,
			host.Spec{Argv: launch.Argv, Env: launch.Env, Terminal: launch.Terminal}); err != nil {
			t.Fatal(err)
		}
		client, err := host.Dial(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { client.Close() })
		s := &session{t: t, dir: dir, codec: a.NewCodec(spec), client: client, src: agent.Output, offs: map[string]int{}}
		// The command can emit SessionReady before the host publishes its
		// PID file. Do not let the observer read a partially ready fixture.
		s.until("ready and helper PID files", func() bool {
			hostPID, hostOK := proctest.PID(filepath.Join(dir, host.HostPIDFile))
			fakePID, fakeOK := proctest.PID(filepath.Join(dir, host.PIDFile))
			return s.count(agent.SessionReady) > 0 && hostOK && fakeOK &&
				!proctest.Ended(hostPID) && !proctest.Ended(fakePID)
		})
		if err := os.WriteFile(filepath.Join(dir, "ready"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
		select {}
	}

	// This process is outside the sacrificial run's process tree.
	sentinel := exec.Command("sleep", "120")
	if err := sentinel.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sentinel.Process.Kill()
		sentinel.Wait()
	})
	sentinelStart, err := lifetimeStart(sentinel.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	// PID-file cleanup also covers a failure before the ready marker. These
	// are private files written by this run's host, checked by proctest.
	t.Cleanup(func() {
		proctest.KillHost(filepath.Join(dir, host.HostPIDFile))
		proctest.Kill(filepath.Join(dir, host.PIDFile))
	})
	run := exec.Command(os.Args[0], "-test.run=^TestFakeHelpersEndWithTestRun$", "-test.timeout=90s")
	run.Env = append(os.Environ(), lifetimeDirEnv+"="+dir)
	var output bytes.Buffer
	run.Stdout, run.Stderr = &output, &output
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	t.Cleanup(func() {
		if !waited {
			run.Process.Kill()
			run.Wait()
		}
	})
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
			break
		}
		if proctest.Ended(run.Process.Pid) || time.Now().After(deadline) {
			run.Process.Kill()
			run.Wait()
			waited = true
			t.Fatalf("sacrificial run did not become ready: %s", output.String())
		}
	}

	type identity struct {
		pid   int
		start string
	}
	var helpers []identity
	for _, name := range []string{host.HostPIDFile, host.PIDFile} {
		pid, ok := proctest.PID(filepath.Join(dir, name))
		if !ok || proctest.Ended(pid) {
			t.Fatalf("%s does not identify a running helper", name)
		}
		start, err := lifetimeStart(pid)
		if err != nil {
			t.Fatal(err)
		}
		helpers = append(helpers, identity{pid, start})
	}
	if err := run.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	run.Wait()
	waited = true
	if _, err := os.Stat(filepath.Join(dir, "cleanup")); !os.IsNotExist(err) {
		t.Fatalf("sacrificial cleanup ran or could not be checked: %v", err)
	}

	deadline := time.Now().Add(60 * time.Second)
	for _, helper := range helpers {
		for !proctest.Ended(helper.pid) {
			if start, err := lifetimeStart(helper.pid); os.IsNotExist(err) {
				break
			} else if err != nil {
				t.Fatalf("cannot inspect helper %d", helper.pid)
			} else if start != helper.start {
				break // The recorded process ended and its PID was reused.
			}
			if time.Now().After(deadline) {
				t.Fatalf("helper %d still runs 60 seconds after its test run was killed", helper.pid)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	if start, err := lifetimeStart(sentinel.Process.Pid); err != nil || start != sentinelStart || proctest.Ended(sentinel.Process.Pid) {
		t.Fatal("unrelated sentinel did not survive")
	}
}
