package tmux

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/holder"
	"github.com/yousan/hataori/internal/proctest"
)

const fixtureMonitorEnv = "HATAORI_TMUX_FIXTURE_MONITOR"

// The write end stays exclusively in the actual test run. Unlike a pane or
// pipe helper, this monitor is launched directly by that run. It deliberately
// runs as a test: EndWithTest must not exit it before its tree cleanup runs.
// EOF also works if the run dies before any same-executable ancestor lookup.
func (s *server) ownLifetime() {
	s.t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		s.t.Fatal(err)
	}
	defer r.Close()
	self, err := os.Executable()
	if err != nil {
		w.Close()
		s.t.Fatal(err)
	}
	cmd := exec.Command(self, "-test.run=^TestPrivateServerMonitor$")
	cmd.Env = append(env(), fixtureMonitorEnv+"="+s.dir)
	cmd.ExtraFiles = []*os.File{r}
	cmd.Stderr = os.Stderr
	ready, err := cmd.StdoutPipe()
	if err != nil {
		w.Close()
		s.t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		w.Close()
		s.t.Fatal(err)
	}
	s.monitor = cmd.Process.Pid
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	s.t.Cleanup(func() {
		w.Close()
		select {
		case err := <-done:
			if err != nil {
				s.t.Errorf("private tmux monitor: %v", err)
			}
		case <-time.After(45 * time.Second):
			s.t.Error("private tmux monitor did not finish")
		}
	})
	line := make(chan string, 1)
	go func() {
		b, _ := bufio.NewReader(ready).ReadString('\n')
		line <- b
	}()
	select {
	case b := <-line:
		if b != "ready\n" {
			s.t.Fatalf("private tmux monitor readiness: %q", b)
		}
	case <-time.After(10 * time.Second):
		s.t.Fatal("private tmux monitor never became ready")
	}
}

type fixtureProcess struct {
	PID   int
	Start time.Time
}

func fixtureIdentity(pid int) (fixtureProcess, bool) {
	start, ok := proctest.Start(pid)
	return fixtureProcess{pid, start}, ok && pid > 1 && !start.IsZero()
}

func (p fixtureProcess) matches() bool {
	current, ok := fixtureIdentity(p.PID)
	// Start on Linux is wall-clock-relative, with a small read skew.
	return ok && !p.Start.IsZero() && current.Start.Sub(p.Start).Abs() < 20*time.Millisecond
}

func (p fixtureProcess) signal(sig syscall.Signal) bool {
	return p.matches() && syscall.Kill(p.PID, sig) == nil
}

// Discover only the server answering on the exclusively created private
// socket. A second read binds the reply to the same process incarnation.
func fixtureServer(prog, sock string) (fixtureProcess, bool) {
	read := func() int {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, prog, "-S", sock, "list-sessions", "-F", "#{pid}")
		cmd.Env = env()
		b, err := cmd.Output()
		if err != nil {
			return 0
		}
		fields := strings.Fields(string(b))
		if len(fields) == 0 {
			return 0
		}
		for _, f := range fields {
			if f != fields[0] {
				return 0
			}
		}
		pid, _ := strconv.Atoi(fields[0])
		return pid
	}
	p, ok := fixtureIdentity(read())
	return p, ok && read() == p.PID && p.matches()
}

// Freeze a verified parent before enumerating children: it cannot reap a
// child and let that PID be reused while we inspect and stop the child.
// There is no process-name or process-group-wide signal here.
func freezeFixtureTree(p fixtureProcess, frozen *[]fixtureProcess) error {
	if proctest.Ended(p.PID) || !p.matches() {
		return nil
	}
	if !p.signal(syscall.SIGSTOP) {
		return fmt.Errorf("cannot stop private fixture process %d", p.PID)
	}
	*frozen = append(*frozen, p)
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if proctest.Ended(p.PID) {
			return nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		b, err := exec.CommandContext(ctx, "ps", "-p", strconv.Itoa(p.PID), "-o", "stat=").Output()
		cancel()
		if err == nil && strings.HasPrefix(strings.TrimSpace(string(b)), "T") && p.matches() {
			break
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("private fixture process %d did not stop", p.PID)
		}
	}
	ms, err := processes(context.Background())
	if err != nil {
		return err
	}
	for _, m := range ms {
		if m.parent != p.PID || m.zombie {
			continue
		}
		child, ok := fixtureIdentity(m.pid)
		if !ok {
			if proctest.Ended(m.pid) {
				continue
			}
			return fmt.Errorf("unknown private fixture child identity %d", m.pid)
		}
		if err := freezeFixtureTree(child, frozen); err != nil {
			return err
		}
	}
	return nil
}

func endFixtureTree(p fixtureProcess) error {
	var frozen []fixtureProcess
	if err := freezeFixtureTree(p, &frozen); err != nil {
		for _, q := range frozen {
			q.signal(syscall.SIGCONT)
		}
		return err
	}
	for i := len(frozen) - 1; i >= 0; i-- {
		frozen[i].signal(syscall.SIGKILL)
	}
	deadline := time.Now().Add(10 * time.Second)
	for _, q := range frozen {
		for q.matches() && !proctest.Ended(q.PID) {
			if time.Now().After(deadline) {
				return fmt.Errorf("private fixture process %d survived cleanup", q.PID)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	return nil
}

func TestPrivateServerMonitor(t *testing.T) {
	dir := os.Getenv(fixtureMonitorEnv)
	if dir == "" {
		t.Skip("private fixture monitor subprocess only")
	}
	prog, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal(err)
	}
	lifetime := os.NewFile(3, "test-run-lifetime")
	defer lifetime.Close()
	ended := make(chan struct{})
	go func() {
		io.Copy(io.Discard, lifetime)
		close(ended)
	}()
	fmt.Println("ready")
	// Retain earlier incarnations too: tests deliberately restart a server
	// on the socket or move its socket while checking server-loss behavior.
	var servers []fixtureProcess
	observe := func() {
		if p, ok := fixtureServer(prog, filepath.Join(dir, "s")); ok {
			for _, old := range servers {
				if old.PID == p.PID && old.matches() {
					return
				}
			}
			servers = append(servers, p)
		}
	}
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			observe()
		case <-ended:
			observe()
			for _, p := range servers {
				if err := endFixtureTree(p); err != nil {
					t.Error(err)
				}
			}
			if !t.Failed() {
				os.RemoveAll(dir)
			}
			return
		}
	}
}

const fixtureReportEnv = "HATAORI_TMUX_FIXTURE_REPORT"

// This records the real pipe role before host.Pipe starts. EndWithTest cannot
// bind it through tmux, which is intentionally a different executable.
func noteFixturePipe() error {
	if dir := os.Getenv(fixtureReportEnv); dir != "" {
		p, ok := fixtureIdentity(os.Getpid())
		if !ok {
			return errors.New("unknown pipe identity")
		}
		b, err := json.Marshal(p)
		if err != nil {
			return err
		}
		return writePrivate(filepath.Join(dir, "pipe.json"), b)
	}
	return nil
}

type fixtureReport struct {
	Socket  string
	Roles   map[string]fixtureProcess
	Parents map[string]int
}

func TestPrivateServerSacrifice(t *testing.T) {
	out := os.Getenv(fixtureReportEnv)
	if out == "" {
		t.Skip("sacrificial test run only")
	}
	s := newServer(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.dir, "7")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	h := s.starter()
	// A descendant that leads a separate session tests tree cleanup beyond
	// tmux's immediate children and the pane's process group.
	w, err := h.Start(t.Context(), dir, holder.Spec{Terminal: true, Argv: []string{
		"/bin/sh", "-c", quote(self) + " leader " + quote(filepath.Join(out, "pane-child")) + " & wait",
	}})
	if err != nil {
		t.Fatal(err)
	}
	child, err := strconv.Atoi(strings.TrimSpace(string(waitFile(t, filepath.Join(out, "pane-child")))))
	if err != nil {
		t.Fatal(err)
	}
	var pipe fixtureProcess
	if err := json.Unmarshal(waitFile(t, filepath.Join(out, "pipe.json")), &pipe); err != nil {
		t.Fatal(err)
	}
	direct := exec.Command(self, "leader", filepath.Join(out, "direct"))
	if err := direct.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { direct.Process.Kill(); direct.Wait() })
	waitFile(t, filepath.Join(out, "direct"))
	server, ok := fixtureServer(s.tmux, s.sock)
	if !ok {
		t.Fatal("private server identity unknown")
	}
	report := fixtureReport{Socket: s.sock, Roles: map[string]fixtureProcess{"server": server, "pipe": pipe}, Parents: map[string]int{}}
	for role, pid := range map[string]int{"pane": w.Process, "pane-child": child, "direct": direct.Process.Pid, "monitor": s.monitor} {
		p, ok := fixtureIdentity(pid)
		if !ok {
			t.Fatalf("unknown %s identity", role)
		}
		report.Roles[role] = p
	}
	ms, err := processes(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for role, p := range report.Roles {
		for _, m := range ms {
			if m.pid == p.PID {
				report.Parents[role] = m.parent
			}
		}
	}
	b, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(filepath.Join(out, "ready.json"), b); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Minute) // the outer test kills this run without cleanup
}

func TestPrivateServerEndsWithKilledTestRun(t *testing.T) {
	// The unrelated fixture belongs to this run, not the sacrificial one.
	theirs := newServer(t)
	_, sentinelPID := theirs.pane("exec sleep 600")
	sentinel, ok := fixtureIdentity(sentinelPID)
	if !ok {
		t.Fatal("unknown sentinel identity")
	}
	otherServer, ok := fixtureServer(theirs.tmux, theirs.sock)
	if !ok {
		t.Fatal("unknown unrelated server identity")
	}
	out := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log, err := os.Create(filepath.Join(out, "sacrifice.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	run := exec.Command(self, "-test.run=^TestPrivateServerSacrifice$", "-test.timeout=90s")
	run.Env = append(env(), fixtureReportEnv+"="+out)
	run.Stdout, run.Stderr = log, log
	if err := run.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { run.Process.Kill(); run.Wait() })
	var report fixtureReport
	if err := json.Unmarshal(waitFile(t, filepath.Join(out, "ready.json")), &report); err != nil {
		t.Fatal(err)
	}
	// Also bound cleanup of a deliberately broken control: never leave the
	// very leaks the regression detects on a CI runner.
	t.Cleanup(func() {
		endFixtureTree(report.Roles["server"])
		for _, p := range report.Roles {
			p.signal(syscall.SIGKILL)
		}
	})
	server := report.Roles["server"].PID
	for role, wantParent := range map[string]int{
		"pane": server, "pipe": server,
		"pane-child": report.Roles["pane"].PID,
		"direct":     run.Process.Pid, "monitor": run.Process.Pid,
	} {
		if report.Parents[role] != wantParent {
			t.Fatalf("%s parent = %d, want %d", role, report.Parents[role], wantParent)
		}
	}
	t.Logf("exact fixture identities and ancestry: %+v", report)
	if err := run.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	run.Wait()
	deadline := time.Now().Add(60 * time.Second)
	for {
		var alive []string
		for role, p := range report.Roles {
			if p.matches() && !proctest.Ended(p.PID) {
				alive = append(alive, role)
			}
		}
		if len(alive) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("fixture processes survived test-run death: %v", alive)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !sentinel.matches() || proctest.Ended(sentinel.PID) || !otherServer.matches() || proctest.Ended(otherServer.PID) {
		t.Fatal("unrelated private server or sentinel was signalled")
	}
	if got := theirs.run("display-message", "-p", "#{pid}"); got != strconv.Itoa(otherServer.PID) {
		t.Fatalf("unrelated private server changed: %s", got)
	}
}

func TestFixtureSignalRefusesUnknownAndReusedIdentities(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	p, ok := fixtureIdentity(cmd.Process.Pid)
	if !ok {
		t.Fatal("unknown sentinel identity")
	}
	for _, refused := range []fixtureProcess{
		{PID: p.PID}, {PID: p.PID, Start: p.Start.Add(-time.Minute)}, {},
	} {
		if refused.signal(syscall.SIGKILL) {
			t.Fatalf("signalled a reused/unknown identity: %+v", refused)
		}
		if err := endFixtureTree(refused); err != nil {
			t.Fatal(err)
		}
	}
	if !p.matches() || proctest.Ended(p.PID) {
		t.Fatal("sentinel was signalled through a refused identity")
	}
}
