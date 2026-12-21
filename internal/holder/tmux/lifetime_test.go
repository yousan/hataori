package tmux

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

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
	cmd.Env = append(env(), fixtureMonitorEnv+"=1")
	cmd.ExtraFiles = []*os.File{r}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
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
		var dir string
		json.NewDecoder(ready).Decode(&dir)
		line <- dir
	}()
	select {
	case b := <-line:
		if b == "" {
			s.t.Fatalf("private tmux monitor readiness: %q", b)
		}
		s.dir, s.sock = b, filepath.Join(b, "s")
		s.tmux = filepath.Join(b, "tmux")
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

// fixtureClient asks the owner to establish a foreground server before a
// creating command. Every client uses -N, so even one delayed past test-run
// death cannot daemonize a replacement. Other commands preserve server-loss
// behavior and do not ask the monitor to restart anything.
func fixtureClient(dir, prog, mode string, args []string) error {
	creating := false
	command := ""
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-S", "-L", "-f":
			i++
		default:
			if !strings.HasPrefix(args[i], "-") {
				command = args[i]
				creating = command == "new-session" || command == "new" || command == "start-server" || command == "start"
				i = len(args)
			}
		}
	}
	if mode == "" && (command == "attach-session" || command == "attach") {
		return errors.New("legacy tmux fixture does not support starting attach clients")
	}
	if creating {
		conn, err := net.DialTimeout("unix", filepath.Join(dir, "owner"), 10*time.Second)
		if err != nil {
			return err
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(15 * time.Second))
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		if err := json.NewEncoder(conn).Encode(fixtureRequest{Args: args, Env: env(), Dir: cwd}); err != nil {
			return err
		}
		var reply fixtureReply
		if err := json.NewDecoder(conn).Decode(&reply); err != nil {
			return err
		}
		os.Stdout.Write(reply.Stdout)
		os.Stderr.Write(reply.Stderr)
		os.Exit(reply.Code)
	}
	if mode == "-N" {
		args = append([]string{"-N"}, args...)
	}
	return syscall.Exec(prog, append([]string{prog}, args...), env())
}

type fixtureRequest struct {
	Register  *fixtureProcess
	Stop      bool
	Args, Env []string
	Dir       string
}

type fixtureReply struct {
	Stdout, Stderr []byte
	Code           int
}

func fixtureServerPID(prog, sock string) (int, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, prog, "-S", sock, "display-message", "-p", "#{pid}")
	cmd.Env = env()
	out, err := cmd.Output()
	pid, e := strconv.Atoi(strings.TrimSpace(string(out)))
	return pid, err == nil && e == nil && pid > 1
}

func TestPrivateServerMonitor(t *testing.T) {
	if os.Getenv(fixtureMonitorEnv) != "1" || len(os.Args) != 2 || os.Args[1] != "-test.run=^TestPrivateServerMonitor$" {
		t.Skip("private fixture monitor subprocess only")
	}
	lifetime := os.NewFile(3, "test-run-lifetime")
	defer lifetime.Close()
	st, err := lifetime.Stat()
	flags, flagErr := unix.FcntlInt(lifetime.Fd(), unix.F_GETFL, 0)
	if err != nil || st.Mode()&os.ModeNamedPipe == 0 || flagErr != nil || flags&unix.O_ACCMODE != unix.O_RDONLY {
		t.Fatal("missing inherited test-run lifetime pipe")
	}
	// The monitor itself creates its only deletion target. No environment
	// value or request supplies a directory to remove.
	dir, err := os.MkdirTemp("", "hx")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	prog, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	version, err := exec.Command(prog, "-V").Output()
	if err != nil {
		t.Fatal(err)
	}
	foreground := checkVersion(strings.TrimSpace(strings.TrimPrefix(string(version), "tmux "))) == nil
	if !foreground {
		if err := ownFixtureDaemons(); err != nil {
			t.Fatal(err)
		}
	}
	mode := ""
	if foreground {
		mode = "-N"
	}
	script := "#!/bin/sh\nexec " + quote(self) + " fixture-client " + quote(dir) + " " + quote(prog) + " " + quote(mode) + " \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	// -D starts an owned foreground child, with exit-empty off. Restore the
	// usual behavior at the first real session, then remove our one-shot hook.
	config := filepath.Join(dir, "config")
	if err := os.WriteFile(config, []byte("set-option -s exit-empty off\nset-hook -g after-new-session 'set-option -s exit-empty on; set-hook -gu after-new-session'\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", filepath.Join(dir, "owner"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	requests := make(chan net.Conn)
	stopped := make(chan struct{})
	defer close(stopped)
	go func() {
		for {
			c, err := listener.Accept()
			if err != nil {
				return
			}
			select {
			case requests <- c:
			case <-stopped:
				c.Close()
				return
			}
		}
	}()
	ended := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, lifetime); ended <- err }()
	var servers []*os.Process
	// Never reap a foreground server while the fixture is live: its PID
	// cannot be reused, including in the check-to-signal interval.
	defer func() {
		for _, cmd := range servers {
			if !proctest.Ended(cmd.Pid) {
				t.Errorf("owned fixture child %d survived cleanup", cmd.Pid)
				// This is our retained, unreaped direct child, not a PID
				// rediscovered after detachment; its handle cannot name a replacement.
				cmd.Kill()
			}
			cmd.Wait()
		}
	}()
	bootstrapPID := func(sock string) (int, bool) {
		if !foreground {
			return legacyFixtureServerPID(sock)
		}
		return fixtureServerPID(prog, sock)
	}
	ensure := func(request fixtureRequest) error {
		sock := filepath.Join(dir, "s")
		if len(servers) > 0 {
			cmd := servers[len(servers)-1]
			for deadline := time.Now().Add(5 * time.Second); !proctest.Ended(cmd.Pid); {
				if p, ok := fixtureServer(prog, sock); ok && p.PID == cmd.Pid {
					return nil
				}
				if time.Now().After(deadline) {
					return errors.New("owned foreground server did not answer")
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
		phase, out := os.Getenv(fixtureStartupEnv), os.Getenv(fixtureReportEnv)
		delayed := out != "" && (phase == "initial" && len(servers) == 0 || phase == "restart" && len(servers) > 0)
		if delayed {
			if err := writePrivate(filepath.Join(out, "launch-requested"), []byte("ready")); err != nil {
				return err
			}
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				if _, err := os.Stat(filepath.Join(out, "launch-release")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					return errors.New("startup regression did not release its launch gate")
				}
			}
		}
		var owned *os.Process
		if foreground {
			cmd := exec.Command(prog, "-D", "-S", sock, "-f", config)
			cmd.Env, cmd.Dir, cmd.Stderr = request.Env, request.Dir, os.Stderr
			if err := cmd.Start(); err != nil {
				return err
			}
			owned = cmd.Process
			servers = append(servers, owned)
		} else {
			// Pre-3.2 tmux has no -D/-N. On the Linux compatibility runner
			// the monitor is a child subreaper and owns daemonized servers.
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			cmd := exec.CommandContext(ctx, prog, "-S", sock, "-f", config, "start-server")
			cmd.Env, cmd.Dir, cmd.Stderr = request.Env, request.Dir, os.Stderr
			err := cmd.Run()
			cancel()
			if err != nil {
				return err
			}
			p, ok := bootstrapPID(sock)
			if !ok {
				return errors.New("daemon fixture server did not answer")
			}
			// The intermediate daemon parent may still be exiting when
			// its final child accepts clients. Retain only an adopted child.
			for deadline := time.Now().Add(5 * time.Second); owned == nil; time.Sleep(10 * time.Millisecond) {
				if peer, ok := bootstrapPID(sock); !ok || peer != p {
					return errors.New("daemon fixture socket peer changed before adoption")
				}
				ms, err := processes(context.Background())
				if err != nil {
					return err
				}
				for _, m := range ms {
					if m.pid == p && m.parent == os.Getpid() {
						owned, err = os.FindProcess(p)
						if err != nil {
							return err
						}
						servers = append(servers, owned)
						break
					}
				}
				if owned == nil && time.Now().After(deadline) {
					return errors.New("daemon fixture server was not adopted")
				}
			}
		}
		if delayed {
			identity, ok := fixtureIdentity(owned.Pid)
			if !ok {
				return errors.New("unknown delayed server identity")
			}
			b, _ := json.Marshal(identity)
			if err := writePrivate(filepath.Join(out, "launched.json"), b); err != nil {
				return err
			}
		}
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if pid, ok := bootstrapPID(sock); ok && pid == owned.Pid {
				return nil
			}
			if proctest.Ended(owned.Pid) {
				return errors.New("owned foreground server ended during startup")
			}
		}
		return errors.New("owned foreground server did not create its socket")
	}
	var registrations []fixtureRegistration
	cleanup := func(rescuing bool) {
		closeFixtureRegistrations(registrations)
		if !foreground {
			adopted, err := adoptedFixtureServers()
			if err != nil {
				t.Error(err)
			}
			for _, p := range adopted {
				known := false
				for _, old := range servers {
					if old.Pid == p.Pid {
						known = true
						break
					}
				}
				if !known {
					servers = append(servers, p)
				} else {
					p.Release()
				}
			}
		}
		for _, cmd := range servers {
			p, ok := fixtureIdentity(cmd.Pid)
			if ok {
				if err := endFixtureTree(p); err != nil {
					t.Error(err)
				}
			} else if !proctest.Ended(cmd.Pid) {
				t.Errorf("unknown owned server identity %d", cmd.Pid)
			}
		}
	}
	allEnded := func() bool {
		for _, r := range registrations {
			ended, err := fixtureEnded(r.Process)
			if err != nil || !ended {
				return false
			}
		}
		for _, p := range servers {
			if !proctest.Ended(p.Pid) {
				return false
			}
		}
		return true
	}
	closing := false
	var closingDeadline time.Time
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	json.NewEncoder(os.Stdout).Encode(dir)
	for {
		select {
		case conn := <-requests:
			conn.SetDeadline(time.Now().Add(10 * time.Second))
			var request fixtureRequest
			reply := fixtureReply{}
			if err := json.NewDecoder(conn).Decode(&request); err != nil {
				reply.Code, reply.Stderr = 1, []byte(err.Error())
			} else if request.Register != nil {
				if closing || !fixtureDescendant(*request.Register, servers) {
					reply.Code, reply.Stderr = 1, []byte("unproven fixture registration")
				} else {
					registrations = append(registrations, fixtureRegistration{*request.Register, conn})
					json.NewEncoder(conn).Encode(reply)
					continue
				}
			} else if request.Stop {
				closing = true
				closingDeadline = time.Now().Add(75 * time.Second)
				cleanup(true)
			} else if closing {
				reply.Code, reply.Stderr = 1, []byte("fixture test run ended")
			} else if err := ensure(request); err != nil {
				reply.Code, reply.Stderr = 1, []byte(err.Error())
			} else {
				args := request.Args
				if foreground {
					args = append([]string{"-N"}, args...)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				cmd := exec.CommandContext(ctx, prog, args...)
				cmd.Env, cmd.Dir = request.Env, request.Dir
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				reply.Stdout, err = cmd.Output()
				reply.Stderr = stderr.Bytes()
				if err != nil {
					reply.Code = 1
				}
				cancel()
			}
			json.NewEncoder(conn).Encode(reply)
			conn.Close()
		case <-tick.C:
			// Registered helpers may exit just after their lifetime socket closes.
		case err := <-ended:
			ended = nil
			closing = true
			closingDeadline = time.Now().Add(75 * time.Second)
			if err != nil {
				t.Errorf("test-run lifetime pipe: %v", err)
			}
			cleanup(false)
		}
		if closing && allEnded() {
			return
		}
		if closing && time.Now().After(closingDeadline) {
			t.Error("private fixture cleanup did not finish within its deadline")
			return
		}
	}
}

// The outer regression can request recovery from the owner when a deliberate
// guard-removal control leaves its tree alive. It never signals a detached
// numeric PID: the monitor retains the server as an unreaped direct child.
func rescueFixture(t *testing.T, sock string) {
	t.Helper()
	conn, err := net.DialTimeout("unix", filepath.Join(filepath.Dir(sock), "owner"), time.Second)
	if err != nil {
		return
	} // normal cleanup already removed its endpoint
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	if err := json.NewEncoder(conn).Encode(fixtureRequest{Stop: true}); err != nil {
		t.Error(err)
		return
	}
	var reply fixtureReply
	if err := json.NewDecoder(conn).Decode(&reply); err != nil {
		t.Error(err)
	}
}

const fixtureReportEnv = "HATAORI_TMUX_FIXTURE_REPORT"
const fixtureStartupEnv = "HATAORI_TMUX_FIXTURE_STARTUP"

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
	orphanDir := filepath.Join(s.dir, "8")
	if err := os.Mkdir(orphanDir, 0o700); err != nil {
		t.Fatal(err)
	}
	orphanFile := filepath.Join(s.dir, "orphan-pid")
	orphanWindow, err := h.Start(t.Context(), orphanDir, holder.Spec{Terminal: true, Argv: []string{"/bin/sh", "-c", s.orphanScript(orphanFile)}})
	if err != nil {
		t.Fatal(err)
	}
	orphanPID, err := strconv.Atoi(strings.TrimSpace(string(waitFile(t, orphanFile))))
	if err != nil {
		t.Fatal(err)
	}
	s.wait("orphan pane did not exit", func() bool { return proctest.Ended(orphanWindow.Process) })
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
	for role, pid := range map[string]int{"pane": w.Process, "pane-child": child, "direct": direct.Process.Pid, "monitor": s.monitor, "orphan": orphanPID} {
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
	if report.Parents["orphan"] == orphanWindow.Process || proctest.Ended(orphanPID) {
		t.Fatal("registered child did not outlive its pane parent")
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
		rescueFixture(t, report.Socket)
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
			ended, err := fixtureEnded(p)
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

func TestFixtureMonitorRefusesAnUninheritedLifetime(t *testing.T) {
	dir := t.TempDir()
	sentinel := filepath.Join(dir, "keep")
	if err := os.WriteFile(sentinel, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{dir, "1"} {
		cmd := exec.Command(self, "-test.run=^TestPrivateServerMonitor$")
		cmd.Env = append(env(), fixtureMonitorEnv+"="+value)
		out, err := cmd.CombinedOutput()
		if value == "1" && (err == nil || !strings.Contains(string(out), "missing inherited test-run lifetime pipe")) {
			t.Fatalf("uninherited lifetime accepted: %v %s", err, out)
		}
		if b, err := os.ReadFile(sentinel); err != nil || string(b) != "kept" {
			t.Fatalf("foreign directory changed: %q %v", b, err)
		}
	}
}

// Exercise the startup interval separately: no pane/server readiness handshake
// has completed when the sacrificial run is killed. Both initial and replacement
// servers must remain owned even if they start after that kill.
type fixtureStartupReport struct {
	Monitor fixtureProcess
	Socket  string
}

func TestPrivateServerStartupSacrifice(t *testing.T) {
	out, phase := os.Getenv(fixtureReportEnv), os.Getenv(fixtureStartupEnv)
	if out == "" || phase == "" {
		t.Skip("startup sacrifice subprocess only")
	}
	s := newServer(t)
	p, ok := fixtureIdentity(s.monitor)
	if !ok {
		t.Fatal("unknown monitor identity")
	}
	b, _ := json.Marshal(fixtureStartupReport{Monitor: p, Socket: s.sock})
	if err := writePrivate(filepath.Join(out, "watcher.json"), b); err != nil {
		t.Fatal(err)
	}
	if phase == "restart" {
		s.pane("exec sleep 600")
		s.run("kill-server")
	}
	s.run("new-session", "-d", "-s", "t", "exec sleep 600")
	time.Sleep(2 * time.Minute)
}

func TestPrivateServerStartupEndsWithKilledTestRun(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux is not installed")
	}
	for _, phase := range []string{"initial", "restart"} {
		t.Run(phase, func(t *testing.T) {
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
			run := exec.Command(self, "-test.run=^TestPrivateServerStartupSacrifice$", "-test.timeout=90s")
			run.Env = append(env(), fixtureReportEnv+"="+out, fixtureStartupEnv+"="+phase)
			run.Stdout, run.Stderr = log, log
			if err := run.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { run.Process.Kill(); run.Wait() })
			var watcher fixtureStartupReport
			var server fixtureProcess
			if err := json.Unmarshal(waitFile(t, filepath.Join(out, "watcher.json")), &watcher); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { rescueFixture(t, watcher.Socket) })
			waitFile(t, filepath.Join(out, "launch-requested"))
			if err := run.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			run.Wait()
			if err := os.WriteFile(filepath.Join(out, "launch-release"), []byte("released"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(waitFile(t, filepath.Join(out, "launched.json")), &server); err != nil {
				t.Fatal(err)
			}
			for deadline := time.Now().Add(60 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				allEnded := true
				for _, p := range []fixtureProcess{server, watcher.Monitor} {
					ended, err := fixtureEnded(p)
					if err != nil {
						t.Fatal(err)
					}
					allEnded = allEnded && ended
				}
				if allEnded {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("startup fixture survived test-run death")
				}
			}
		})
	}
}

func fixtureEnded(p fixtureProcess) (bool, error) {
	if p.PID <= 1 || p.Start.IsZero() {
		return false, errors.New("unknown recorded fixture identity")
	}
	current, ok := fixtureIdentity(p.PID)
	if ok {
		if current.Start.Sub(p.Start).Abs() >= 20*time.Millisecond {
			return true, nil
		}
		return proctest.Ended(p.PID), nil
	}
	if errors.Is(syscall.Kill(p.PID, 0), syscall.ESRCH) {
		return true, nil
	}
	return false, fmt.Errorf("cannot verify recorded fixture process %d", p.PID)
}
