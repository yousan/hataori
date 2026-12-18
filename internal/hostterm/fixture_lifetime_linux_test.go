package hostterm

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/proctest"
)

// sacrificeEnv names the directory TestFixtureSacrifice reports to.
const sacrificeEnv = "HATAORI_HOSTTERM_SACRIFICE"

// sacrificeReport is what TestFixtureSacrifice started: each process by
// its role, and the parent each had.
type sacrificeReport struct {
	Roles   map[string]fixtureProcess
	Parents map[string]int
}

// tmuxPIDs returns the pids of the server on sock and of the process of
// pane target.
func tmuxPIDs(t *testing.T, sock []string, target string) (server, pane int) {
	t.Helper()
	out, err := exec.Command("tmux", slices.Concat(sock, []string{"list-panes", "-t", target, "-F", "#{pid} #{pane_pid}"})...).CombinedOutput()
	if err != nil {
		t.Fatalf("list-panes: %v: %s", err, out)
	}
	f := strings.Fields(string(out))
	if len(f) != 2 {
		t.Fatalf("list-panes: %q", out)
	}
	server, err1 := strconv.Atoi(f[0])
	pane, err2 := strconv.Atoi(f[1])
	if err1 != nil || err2 != nil {
		t.Fatalf("list-panes: %q", out)
	}
	return server, pane
}

// processTable returns the processes ps lists, by pid.
func processTable(t *testing.T) map[int]proc {
	t.Helper()
	out, err := (&Lister{}).exec(context.Background(), psCmd)
	if err != nil {
		t.Fatal(err)
	}
	ps := map[int]proc{}
	for _, p := range parsePS(out) {
		ps[p.pid] = p
	}
	return ps
}

// ignoresHangup reports whether process pid ignores SIGHUP.
func ignoresHangup(t *testing.T, pid int) bool {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(line, "SigIgn:"); ok {
			mask, err := strconv.ParseUint(strings.TrimSpace(v), 16, 64)
			if err != nil {
				t.Fatal(err)
			}
			return mask&(1<<(syscall.SIGHUP-1)) != 0
		}
	}
	t.Fatalf("process %d: no SigIgn", pid)
	return false
}

// TestFixtureSacrifice is the test run that TestFixturesEndWithTheTestRun
// ends: it starts each fixture, reports what they started, and waits.
func TestFixtureSacrifice(t *testing.T) {
	out := os.Getenv(sacrificeEnv)
	if out == "" {
		t.Skip("only as the test run TestFixturesEndWithTheTestRun ends")
	}
	lifetime := os.NewFile(3, "outer-test-run-lifetime")
	if st, err := lifetime.Stat(); err != nil || st.Mode()&os.ModeNamedPipe == 0 {
		t.Fatal("no lifetime pipe of the outer test run")
	}
	syscall.CloseOnExec(3) // nothing this run starts holds it
	pids := map[string]int{}
	// startTmux, with a pane that leaves a process of its own: the shell
	// becomes cat, and the sleep it started in the background stays.
	sock := startTmux(t, "exec sh -c 'sleep 600 & exec cat'")
	pids["startTmux server"], pids["startTmux pane"] = tmuxPIDs(t, sock, "hataori-test:0")
	waitFor(t, "the pane's sleep", func() bool {
		ps := processTable(t)
		if ps[pids["startTmux pane"]].comm != "cat" {
			return false
		}
		for _, p := range ps {
			if p.ppid == pids["startTmux pane"] && p.comm == "sleep" {
				pids["startTmux pane's sleep"] = p.pid
				return true
			}
		}
		return false
	})
	// ownTmux, with the stand-in: a copy of this binary under a name of
	// hataori's.
	own, tmux := ownTmux(t)
	bin := t.TempDir()
	standIn := filepath.Join(bin, "hataori-0123456789ab")
	copySelf(t, standIn)
	startStandIn(t, tmux, "own", bin, filepath.Join(bin, "said"), standIn)
	pids["ownTmux server"], pids["stand-in"] = tmuxPIDs(t, own, "own:0")
	if c := processTable(t)[pids["stand-in"]].comm; !strings.HasPrefix(c, "hataori-") {
		t.Fatalf("the stand-in's pane runs %q", c)
	}
	pids["pty sleep"] = ptySleep(t).Process.Pid
	if !ignoresHangup(t, pids["pty sleep"]) {
		t.Fatal("the pty sleep does not ignore SIGHUP: its hangup would end it without the monitor")
	}
	pids["monitor"] = fixtureMonitor.pid
	report := sacrificeReport{Roles: map[string]fixtureProcess{}, Parents: map[string]int{}}
	ps := processTable(t)
	for role, pid := range pids {
		p, ok := fixtureIdentity(pid)
		if !ok || proctest.Ended(pid) {
			t.Fatalf("%s: no process %d", role, pid)
		}
		report.Roles[role], report.Parents[role] = p, ps[pid].ppid
	}
	b, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "ready.tmp"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(out, "ready.tmp"), filepath.Join(out, "ready.json")); err != nil {
		t.Fatal(err)
	}
	// Until the test that runs this ends it first; should that test end
	// instead, this run ends as well.
	io.Copy(io.Discard, lifetime)
}

// A test run that ends by -test.timeout or SIGKILL runs no t.Cleanup. The
// private tmux servers of its fixtures, the stand-in in a pane, what the
// panes started and the sleep on a terminal of its own end with it all the
// same, within 60 seconds; a private server of another test run and a
// process it started do not.
func TestFixturesEndWithTheTestRun(t *testing.T) {
	theirs := startTmux(t, "exec sleep 600")
	theirServer, theirPane := tmuxPIDs(t, theirs, "hataori-test:0")
	sentinel := exec.Command("sleep", "600")
	if err := sentinel.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sentinel.Process.Kill(); sentinel.Wait() })
	unrelated := map[string]fixtureProcess{}
	for role, pid := range map[string]int{"server": theirServer, "pane": theirPane, "sentinel": sentinel.Process.Pid} {
		p, ok := fixtureIdentity(pid)
		if !ok {
			t.Fatalf("unrelated %s: no process %d", role, pid)
		}
		unrelated[role] = p
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Run("ends", func(t *testing.T) {
		for _, end := range []string{"timeout", "kill"} {
			t.Run(end, func(t *testing.T) {
				t.Parallel()
				endsWithTheTestRun(t, self, end)
			})
		}
	})
	for role, p := range unrelated {
		if ended, err := p.ended(); err != nil || ended {
			t.Errorf("the unrelated %s %d ended: %v", role, p.PID, err)
		}
	}
	if s, _ := tmuxPIDs(t, theirs, "hataori-test:0"); s != theirServer {
		t.Errorf("the unrelated server is %d, was %d", s, theirServer)
	}
}

// endsWithTheTestRun runs TestFixtureSacrifice, ends it by end, and checks
// that what it started ended.
func endsWithTheTestRun(t *testing.T, self, end string) {
	out := t.TempDir()
	timeout := "5m"
	if end == "timeout" {
		timeout = "20s"
	}
	log, err := os.Create(filepath.Join(out, "run.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	// The run ignores SIGHUP, as under nohup, so that the pty sleep
	// outlives the hangup and only the monitor ends it.
	run := exec.Command("sh", "-c", `trap '' HUP; exec "$0" "$@"`,
		self, "-test.run=^TestFixtureSacrifice$", "-test.v", "-test.timeout="+timeout)
	run.Env = append(os.Environ(), sacrificeEnv+"="+out)
	run.Stdout, run.Stderr = log, log
	// The run waits for the end of this pipe, so it ends, at the latest,
	// with this test run.
	lifetimeR, lifetimeW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	run.ExtraFiles = []*os.File{lifetimeR}
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	lifetimeR.Close()
	t.Cleanup(func() { lifetimeW.Close() })
	exited := make(chan struct{})
	go func() { run.Wait(); close(exited) }()
	t.Cleanup(func() { run.Process.Kill(); <-exited })
	runLog := func() string { b, _ := os.ReadFile(filepath.Join(out, "run.log")); return string(b) }
	var report sacrificeReport
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(50 * time.Millisecond) {
		if b, err := os.ReadFile(filepath.Join(out, "ready.json")); err == nil {
			if err := json.Unmarshal(b, &report); err != nil {
				t.Fatal(err)
			}
			break
		}
		select {
		case <-exited:
			t.Fatalf("the test run ended before it was ready:\n%s", runLog())
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("the test run is not ready:\n%s", runLog())
		}
	}
	// Whatever happens below, leave nothing of it running. The monitor
	// ends itself once the run is gone, and removes its directory then.
	t.Cleanup(func() {
		for role, p := range report.Roles {
			if role != "monitor" {
				p.signal(syscall.SIGKILL)
			}
		}
	})
	r := report.Roles
	for role, parent := range map[string]int{
		"startTmux pane": r["startTmux server"].PID, "startTmux pane's sleep": r["startTmux pane"].PID,
		"stand-in": r["ownTmux server"].PID, "pty sleep": run.Process.Pid, "monitor": run.Process.Pid,
	} {
		if report.Parents[role] != parent {
			t.Fatalf("the parent of the %s is %d, not %d", role, report.Parents[role], parent)
		}
	}
	t.Logf("started: %+v", report)
	if end == "kill" {
		if err := run.Process.Signal(syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-exited:
	case <-time.After(time.Minute):
		t.Fatal("the test run did not end")
	}
	if end == "timeout" && !strings.Contains(runLog(), "panic: test timed out after 20s") {
		t.Fatalf("the test run did not end by its timeout:\n%s", runLog())
	}
	for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(100 * time.Millisecond) {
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
		if len(alive) == 0 {
			break
		}
		if time.Now().After(deadline) {
			slices.Sort(alive)
			t.Fatalf("alive 60s after the test run ended: %q\n%s", alive, runLog())
		}
	}
}
