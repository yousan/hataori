package main

import (
	"fmt"
	"io"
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

// Some fixtures start processes that proctest.EndWithTest cannot tie to the
// test run: a copy of the test binary under a name of its own, which is not
// the test run's executable, and what runs in a tmux server of the test's,
// whose ancestors are not the test run's (#2937). They are tied here
// instead: such a process carries runMarkerEnv, which names the test run,
// and ends with it; the test's tmux server is ended by a watcher that the
// test run starts itself.

// runMarkerEnv names the test run a fixture's process belongs to, as "PID
// START", START being when the run started, in Unix nanoseconds. A process
// of this binary that carries it, other than a test run, ends with that run
// (endWithMarkedRun). TestFixtureCopiesEndWithTheTestBinary finds what a
// run left by it.
const runMarkerEnv = "HATAORI_TEST_RUN_OF"

// runMarker is runMarkerEnv for this test run, as an environment entry.
var runMarker = sync.OnceValue(func() string {
	start, _ := proctest.Start(os.Getpid())
	return fmt.Sprintf("%s=%d %d", runMarkerEnv, os.Getpid(), start.UnixNano())
})

// markedRun reads the test run a value of runMarkerEnv names.
func markedRun(v string) (int, time.Time, bool) {
	var pid int
	var start int64
	if n, err := fmt.Sscanf(v, "%d %d", &pid, &start); err != nil || n != 2 || pid <= 1 || start <= 0 {
		return 0, time.Time{}, false
	}
	return pid, time.Unix(0, start), true
}

// sameRun bounds how far apart two reads of one process's start may be, as
// in proctest.
const sameRun = time.Second

// endWithMarkedRun ties this process to the test run its runMarkerEnv
// names, when it has one and is not a test run itself: once that run
// ended, by passing or failing, or killed by its timeout or a signal, it
// kills its own children, each with the process group it leads, and exits.
// It does so at once when the run ended before it looked. TestMain calls
// it, after proctest.EndWithTest.
func endWithMarkedRun() {
	v, ok := os.LookupEnv(runMarkerEnv)
	if !ok || len(os.Args) < 2 || strings.HasPrefix(os.Args[1], "-test.") {
		return
	}
	run, start, ok := markedRun(v)
	if !ok || run == os.Getpid() {
		return
	}
	go func() {
		for {
			if s, ok := proctest.Start(run); ok && !proctest.Ended(run) && s.Sub(start).Abs() < sameRun {
				time.Sleep(250 * time.Millisecond)
				continue
			}
			killOwnChildren()
			os.Exit(2)
		}
	}()
}

// killOwnChildren sends SIGKILL to this process's children, each with the
// process group it leads. A child's pid stays its own until this process
// reaps it, which a goroutine of its own may do at any time: so each child
// is checked once more just before it is signalled.
func killOwnChildren() {
	self := os.Getpid()
	ps := exec.Command("ps", "-A", "-o", "pid=,ppid=")
	out, err := ps.Output()
	if err != nil {
		return
	}
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.Fields(l)
		if len(f) != 2 || f[1] != strconv.Itoa(self) {
			continue
		}
		c, err := strconv.Atoi(f[0])
		if err != nil || c <= 1 || c == ps.Process.Pid {
			continue
		}
		b, err := exec.Command("ps", "-o", "ppid=", "-p", f[0]).Output()
		if err != nil || strings.TrimSpace(string(b)) != strconv.Itoa(self) {
			continue
		}
		if pg, err := syscall.Getpgid(c); err == nil && pg == c {
			syscall.Kill(-c, syscall.SIGKILL)
		}
		syscall.Kill(c, syscall.SIGKILL)
	}
}

// tmuxWatcherEnv gives the watcher of endTmuxWithRun the socket of the
// server it ends.
const tmuxWatcherEnv = "HATAORI_TEST_TMUX_WATCHER"

// endTmuxWithRun starts a watcher that ends the tmux server on socket, a
// socket in a directory that the test created for it alone, once the test
// run ends, also when the run is killed and runs no t.Cleanup; or once the
// test ends, whichever comes first. The panes' processes go with their
// server. The watcher reads the end of the run from a pipe whose write end
// only the test run holds, as holder/tmux's private server does (#2321).
// It is started as a test run, so neither proctest.EndWithTest nor
// endWithMarkedRun ends it before it has ended the server.
func endTmuxWithRun(t *testing.T, socket string) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestTmuxWatcher$")
	cmd.Env = append(tmuxEnv(), tmuxWatcherEnv+"="+socket, runMarker())
	cmd.ExtraFiles = []*os.File{r}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // as a host runs: no signal to the run's group reaches it
	err = cmd.Start()
	r.Close()
	if err != nil {
		w.Close()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		w.Close()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("the tmux watcher: %v", err)
			}
		case <-time.After(30 * time.Second):
			t.Error("the tmux watcher did not end")
		}
	})
}

// tmuxEnv is the test's environment without TMUX, so that no tmux command
// reaches a server the test did not start.
func tmuxEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "TMUX=") && !strings.HasPrefix(kv, "TMUX_PANE=") {
			env = append(env, kv)
		}
	}
	return env
}

// TestTmuxWatcher is the watcher of endTmuxWithRun: it waits for the end
// of its pipe, then ends the server on its socket, and only that one, and
// removes the socket and its directory, if empty. Otherwise it skips.
func TestTmuxWatcher(t *testing.T) {
	socket := os.Getenv(tmuxWatcherEnv)
	if socket == "" {
		t.Skip("runs only as the watcher of endTmuxWithRun")
	}
	// Only as endTmuxWithRun starts it, for a socket that takeSocket made.
	if len(os.Args) != 2 || filepath.Base(socket) != "s" ||
		!strings.HasPrefix(filepath.Base(filepath.Dir(socket)), "hataori-take-") {
		t.Fatalf("not a watcher of a take rig's socket: %q, %q", os.Args, socket)
	}
	end := os.NewFile(3, "test-run")
	if end == nil {
		t.Fatal("no pipe from the test run")
	}
	defer end.Close()
	if st, err := end.Stat(); err != nil || st.Mode()&os.ModeNamedPipe == 0 {
		t.Fatal("no pipe from the test run")
	}
	io.Copy(io.Discard, end) // until the test run, or the test, ended
	kill := exec.Command("tmux", "-S", socket, "kill-server")
	kill.Env = tmuxEnv()
	kill.Run() // no server: the test ended it, or its last pane closed
	os.Remove(socket)
	os.Remove(filepath.Dir(socket))
}

// holdEnv, set by TestFixtureCopiesEndWithTheTestBinary for a test binary
// it runs, makes the fixture it names, as "KIND FILE" with a KIND of no
// spaces, write FILE once it
// runs and then wait until the binary is killed: so the test binary ends
// while the fixture's processes run.
const holdEnv = "HATAORI_TEST_FIXTURE_HOLD"

// holdFixture holds the fixture of kind when holdEnv names it.
func holdFixture(kind string) {
	k, file, ok := strings.Cut(os.Getenv(holdEnv), " ")
	if !ok || k != kind {
		return
	}
	if os.WriteFile(file, []byte("ready"), 0o600) == nil {
		time.Sleep(time.Hour)
	}
}
