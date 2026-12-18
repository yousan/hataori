package hostterm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/proctest"
)

// A test's t.Cleanup does not run when its test binary is killed or ends
// by -test.timeout, and a private tmux server, made to outlive the client
// that started it, would run on with its panes. So every private server of
// this package's tests has its socket in a directory that a monitor owns:
// a process of its own session, the test binary run again, that waits for
// the test run to end, then ends each server answering on a socket there,
// with every process under it. It never signals anything else. The monitor
// does not rely on tmux -D, which tmux 3.0a and 3.1 lack.

const fixtureMonitorEnv = "HATAORI_HOSTTERM_FIXTURE_MONITOR"

// fixtureMonitor is this test run's monitor, started with its first fixture.
var fixtureMonitor struct {
	once sync.Once
	// root is the directory the monitor created; fixtures make theirs in it.
	root string
	// pid is the monitor's.
	pid int
	// lifetime is the write end of the pipe whose end the monitor waits
	// for. Only this process holds it, for as long as it runs: a global
	// keeps the file from being closed when it is collected.
	lifetime *os.File
	err      error
}

// fixtureDir returns a new directory for a private tmux server's socket,
// in the one the monitor watches. It is short enough for a socket on macOS.
func fixtureDir(t *testing.T, prefix string) string {
	t.Helper()
	fixtureMonitor.once.Do(startFixtureMonitor)
	if fixtureMonitor.err != nil {
		t.Fatalf("tmux fixture monitor: %v", fixtureMonitor.err)
	}
	dir, err := os.MkdirTemp(fixtureMonitor.root, prefix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func startFixtureMonitor() {
	m := &fixtureMonitor
	r, w, err := os.Pipe()
	if err != nil {
		m.err = err
		return
	}
	defer r.Close()
	self, err := os.Executable()
	if err != nil {
		w.Close()
		m.err = err
		return
	}
	cmd := exec.Command(self, "-test.run=^TestFixtureMonitor$")
	cmd.Env = append(os.Environ(), fixtureMonitorEnv+"=1")
	cmd.ExtraFiles = []*os.File{r}
	// A session of its own: what ends the test run's process group or
	// session does not end the monitor before it cleaned up.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stderr = os.Stderr
	ready, err := cmd.StdoutPipe()
	if err != nil {
		w.Close()
		m.err = err
		return
	}
	if err := cmd.Start(); err != nil {
		w.Close()
		m.err = err
		return
	}
	go cmd.Wait()
	m.lifetime, m.pid = w, cmd.Process.Pid
	root := make(chan string, 1)
	go func() {
		var dir string
		json.NewDecoder(ready).Decode(&dir)
		root <- dir
		io.Copy(io.Discard, ready)
	}()
	select {
	case m.root = <-root:
		if m.root == "" {
			m.err = errors.New("no directory")
		}
	case <-time.After(10 * time.Second):
		m.err = errors.New("not ready in 10s")
	}
}

// TestFixtureMonitor is the monitor, run by startFixtureMonitor only.
func TestFixtureMonitor(t *testing.T) {
	if os.Getenv(fixtureMonitorEnv) != "1" || len(os.Args) != 2 || os.Args[1] != "-test.run=^TestFixtureMonitor$" {
		t.Skip("only as the tmux fixture monitor of a test run")
	}
	lifetime := os.NewFile(3, "test-run-lifetime")
	st, err := lifetime.Stat()
	if err != nil || st.Mode()&os.ModeNamedPipe == 0 {
		t.Fatal("no test-run lifetime pipe")
	}
	// The monitor creates the only directory it looks in and removes; no
	// request or environment names one.
	root, err := os.MkdirTemp("/tmp", "hhm")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(os.Stdout).Encode(root); err != nil {
		t.Fatal(err)
	}
	os.Stdout.Close()
	io.Copy(io.Discard, lifetime) // until the test run ends, however it ends
	// Standard output is closed, and the test run may be gone: say what
	// went wrong on standard error, which the test run's own is.
	errs := endFixtures(root)
	for _, err := range errs {
		fmt.Fprintf(os.Stderr, "tmux fixture monitor: %v\n", err)
	}
	if len(errs) > 0 {
		os.Exit(1)
	}
}

// endFixtures ends every tmux server answering on a socket under root,
// with the processes under it, and removes root.
func endFixtures(root string) []error {
	// No directory under root takes a new socket any more, so a client
	// the test run started just before it ended starts no server that the
	// look below misses.
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			os.Chmod(path, 0o500)
		}
		return nil
	})
	failed := map[string]error{}
	// Look again until a look finds nothing, and at least twice, for a
	// server that bound its socket just before, as root may still do.
	for found, looks := true, 0; (found || looks < 2) && looks < 10; looks++ {
		if looks > 0 {
			time.Sleep(500 * time.Millisecond)
		}
		found = false
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			var p fixtureProcess
			var ok bool
			switch {
			case d.Type()&fs.ModeSocket != 0:
				p, ok = socketServer(path)
			case d.Type().IsRegular() && d.Name() == fixtureProcessFile:
				p, ok = recordedProcess(path)
			}
			if !ok {
				return nil // no server answers on it, or the process ended
			}
			found = true
			if err := endFixtureTree(p); err != nil {
				failed[path] = err
			}
			return nil
		})
	}
	var errs []error
	for path, err := range failed {
		errs = append(errs, fmt.Errorf("%s: %w", path, err))
	}
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			os.Chmod(path, 0o700)
		}
		return nil
	})
	if err := os.RemoveAll(root); err != nil {
		errs = append(errs, err)
	}
	return errs
}

// fixtureProcess is one process: its pid and when it started, so that a
// pid another process got since is not taken for it. Start is as the
// kernel keeps it (processStart), not by the wall clock, which may step
// between two reads.
type fixtureProcess struct {
	PID   int
	Start int64
}

func fixtureIdentity(pid int) (fixtureProcess, bool) {
	start, ok := processStart(pid)
	return fixtureProcess{pid, start}, ok && pid > 1 && start != 0
}

func (p fixtureProcess) matches() bool {
	now, ok := fixtureIdentity(p.PID)
	return ok && p.Start != 0 && now.Start == p.Start
}

func (p fixtureProcess) signal(sig syscall.Signal) bool {
	return p.matches() && syscall.Kill(p.PID, sig) == nil
}

// ended reports whether the process is gone, a zombie, or its pid is
// another process's now. It fails when that cannot be told.
func (p fixtureProcess) ended() (bool, error) {
	if p.PID <= 1 || p.Start == 0 {
		return false, errors.New("no recorded process")
	}
	if now, ok := fixtureIdentity(p.PID); ok {
		return now.Start != p.Start || proctest.Ended(p.PID), nil
	}
	if errors.Is(syscall.Kill(p.PID, 0), syscall.ESRCH) {
		return true, nil
	}
	return false, fmt.Errorf("cannot tell whether process %d ended", p.PID)
}

// socketServer returns the process listening on the Unix socket at path,
// as the kernel tells: tmux's server.
func socketServer(path string) (fixtureProcess, bool) {
	pid, ok := peerPID(path)
	if !ok || pid == os.Getpid() || pid == os.Getppid() {
		return fixtureProcess{}, false
	}
	return fixtureIdentity(pid)
}

// fixtureProcessFile names the file in which a fixture records a process
// it started that no socket leads to (recordFixtureProcess).
const fixtureProcessFile = "process.json"

// recordFixtureProcess has the monitor end process pid, and what runs
// under it, should the test run end first. dir is from fixtureDir, made
// before the process started, so that its removal comes after the
// process's own cleanup.
func recordFixtureProcess(t *testing.T, dir string, pid int) {
	t.Helper()
	p, ok := fixtureIdentity(pid)
	if !ok {
		t.Fatalf("process %d: no start time", pid)
	}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "."+fixtureProcessFile), b, 0o600); err != nil {
		t.Fatal(err)
	}
	// Renamed into place, so the monitor never reads half a record.
	if err := os.Rename(filepath.Join(dir, "."+fixtureProcessFile), filepath.Join(dir, fixtureProcessFile)); err != nil {
		t.Fatal(err)
	}
}

// recordedProcess returns the process recorded at path while it is still
// the one recorded.
func recordedProcess(path string) (fixtureProcess, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return fixtureProcess{}, false
	}
	var p fixtureProcess
	if json.Unmarshal(b, &p) != nil || p.PID == os.Getpid() || p.PID == os.Getppid() {
		return fixtureProcess{}, false
	}
	return p, p.PID > 1 && p.matches() && !proctest.Ended(p.PID)
}

// stoppedPS reports whether ps shows process p stopped by a signal.
func stoppedPS(p fixtureProcess) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, "ps", "-p", strconv.Itoa(p.PID), "-o", "stat=").Output()
	return err == nil && strings.HasPrefix(strings.TrimSpace(string(b)), "T") && p.matches()
}

// freezeFixtureTree stops p, then the processes under it, each only once
// its parent is stopped: a stopped parent reaps no child, so a child's pid
// stays the child's while it is looked at and signalled.
func freezeFixtureTree(p fixtureProcess, frozen *[]fixtureProcess) error {
	if proctest.Ended(p.PID) || !p.matches() {
		return nil
	}
	if !p.signal(syscall.SIGSTOP) {
		if ended, _ := p.ended(); ended {
			return nil // ended since it was looked at
		}
		return fmt.Errorf("cannot stop process %d", p.PID)
	}
	*frozen = append(*frozen, p)
	for deadline := time.Now().Add(2 * time.Second); !stoppedPS(p); time.Sleep(10 * time.Millisecond) {
		if proctest.Ended(p.PID) {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("process %d did not stop", p.PID)
		}
	}
	out, err := (&Lister{}).exec(context.Background(), psCmd)
	if err != nil {
		return err
	}
	for _, c := range parsePS(out) {
		if c.ppid != p.PID {
			continue
		}
		child, ok := fixtureIdentity(c.pid)
		if !ok {
			if proctest.Ended(c.pid) {
				continue
			}
			return fmt.Errorf("cannot tell child %d of %d", c.pid, p.PID)
		}
		if err := freezeFixtureTree(child, frozen); err != nil {
			return err
		}
	}
	return nil
}

// endFixtureTree kills p and every process under it, and waits for them
// to end.
func endFixtureTree(p fixtureProcess) error {
	var frozen []fixtureProcess
	err := freezeFixtureTree(p, &frozen)
	// What was stopped is the server and processes under it, each checked
	// to be the one it was: kill those even when a process below could not
	// be stopped.
	for i := len(frozen) - 1; i >= 0; i-- {
		frozen[i].signal(syscall.SIGKILL)
	}
	if err != nil {
		return err
	}
	deadline := time.Now().Add(10 * time.Second)
	for _, q := range frozen {
		for q.matches() && !proctest.Ended(q.PID) {
			if time.Now().After(deadline) {
				return fmt.Errorf("process %d survived SIGKILL", q.PID)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	return nil
}

// peerPID returns the pid of the process listening on the Unix socket at
// path.
func peerPID(path string) (int, bool) {
	conn, err := (&net.Dialer{Timeout: time.Second}).Dial("unix", path)
	if err != nil {
		return 0, false
	}
	defer conn.Close()
	raw, err := conn.(*net.UnixConn).SyscallConn()
	if err != nil {
		return 0, false
	}
	pid, perr := 0, error(nil)
	if err := raw.Control(func(fd uintptr) { pid, perr = socketPeer(int(fd)) }); err != nil || perr != nil {
		return 0, false
	}
	return pid, pid > 1
}
