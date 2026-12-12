package proctest

import (
	"os"
	"strings"
	"time"
)

// pollTestRun is how often a helper looks whether its test run still runs.
const pollTestRun = 250 * time.Millisecond

// sameStart bounds how far apart two reads of one process's start may be.
// On Linux a start is read against the wall clock, to within a tick; a
// process that got the pid of the test run would start after the helper
// that watches it.
const sameStart = time.Second

// EndWithTest ties this process to the test run that started it, when the
// process is one of that run's helpers: the test binary run again as a
// session host, an agent, a daemon and so on. Once the test run ended, by
// passing or failing, or killed by its timeout, a panic or a signal, the
// helper kills its own children, each with the process group it leads,
// and exits. A test's t.Cleanup does not run when the test binary is
// killed, and a session host runs in a session of its own, made to outlive
// the process that started it (#2252).
//
// A test binary calls it first in its TestMain. In the test run itself it
// does nothing.
//
// The test run is the nearest ancestor that runs the same executable as a
// test, with no arguments or with -test. flags: a helper may start other
// helpers, and one that started a host may end while the run goes on. The
// ancestors looked through all run the same executable: a process that
// another program started is not tied, nor one whose ancestors cannot be
// told. Nor is a helper whose test run ended before it looked, a few
// milliseconds after it started: by then another process is its parent.
// Only this process and its own children are signalled.
func EndWithTest() {
	if testRun(os.Args) {
		return
	}
	run, ok := testRunAncestor()
	if !ok {
		return
	}
	start, ok := Start(run)
	if !ok {
		return
	}
	go func() {
		for {
			time.Sleep(pollTestRun)
			if s, ok := Start(run); ok && !Ended(run) && s.Sub(start).Abs() < sameStart {
				continue
			}
			killChildren(os.Getpid())
			os.Exit(2)
		}
	}()
}

// testRun reports whether args are those of a test binary that runs its
// tests, as go test runs it, rather than of a helper.
func testRun(args []string) bool {
	return len(args) < 2 || strings.HasPrefix(args[1], "-test.")
}

// maxDepth bounds how many ancestors testRunAncestor looks through.
const maxDepth = 32

// testRunAncestor returns the test run this process is a helper of: the
// nearest ancestor that runs the same executable as a test, through
// ancestors that all run it.
func testRunAncestor() (int, bool) {
	self, err := executable(os.Getpid())
	if err != nil {
		return 0, false
	}
	pid := os.Getppid()
	for depth := 0; pid > 1 && depth < maxDepth; depth++ {
		exe, err := executable(pid)
		if err != nil || !os.SameFile(self, exe) {
			return 0, false
		}
		args, ok := arguments(pid)
		if !ok {
			return 0, false
		}
		if testRun(args) {
			return pid, true
		}
		if pid, ok = parent(pid); !ok {
			return 0, false
		}
	}
	return 0, false
}
