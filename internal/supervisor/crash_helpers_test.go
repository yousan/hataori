package supervisor

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	osexec "os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/proctest"
)

const (
	snapshotCrashRole    = "supervisor-snapshot-crash"
	preparationCrashRole = "supervisor-preparation-crash"
	restoreCrashRole     = "supervisor-restore-crash"
	crashHelperEnv       = "HATAORI_SUPERVISOR_CRASH_HELPER"
	crashHoldEnv         = "HATAORI_SUPERVISOR_CRASH_HOLD"
	crashParentEnv       = "HATAORI_SUPERVISOR_CRASH_PARENT"
)

// The restore role is registered only by the Linux test file.
var crashHelpers = map[string]func(){
	snapshotCrashRole:    runSnapshotCrashHelper,
	preparationCrashRole: runPreparationCrashHelper,
}

func TestMain(m *testing.M) {
	proctest.EndWithTest()
	if len(os.Args) == 2 && os.Getenv(crashHelperEnv) == "1" {
		if helper := crashHelpers[os.Args[1]]; helper != nil {
			helper()
			os.Exit(1) // Every helper must reach its injected exit or hold boundary.
		}
	}
	os.Exit(m.Run())
}

func crashHelperCommand(role string) *osexec.Cmd {
	cmd := osexec.Command(os.Args[0], role)
	cmd.Env = append(os.Environ(), crashHelperEnv+"=1")
	return cmd
}

func crashHelperFatal(err any) {
	fmt.Fprintln(os.Stderr, err)
	os.Exit(1)
}

func crashHelperFatalf(format string, args ...any) {
	crashHelperFatal(fmt.Sprintf(format, args...))
}

type crashProcess struct {
	PID   int
	Start string
}

func crashProcessIdentity(pid int) (crashProcess, error) {
	start, ok := crashProcessStart(pid)
	if !ok {
		return crashProcess{}, fmt.Errorf("cannot observe start of test-owned process %d", pid)
	}
	return crashProcess{pid, start}, nil
}

func (p crashProcess) running() bool {
	start, ok := crashProcessStart(p.PID)
	return ok && start == p.Start && !proctest.Ended(p.PID)
}

func writeCrashProcess(path string, p crashProcess) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	if err = os.WriteFile(path+".tmp", raw, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// Hold inside each actual helper, after opening its roots and decoding its
// inputs, before platform-specific file operations. This boundary is portable
// even where the production privacy check deliberately refuses preparation.
func holdCrashHelper() {
	path := os.Getenv(crashHoldEnv)
	if path == "" {
		return
	}
	identity, err := crashProcessIdentity(os.Getpid())
	if err != nil {
		crashHelperFatal(err)
	}
	if err := writeCrashProcess(path, identity); err != nil {
		crashHelperFatal(err)
	}
	// Only the outer test holds the write end. Closing it during failure
	// cleanup releases an orphan without looking up or signalling its PID.
	cleanup := os.NewFile(3, "crash-helper-cleanup")
	if _, err := io.Copy(io.Discard, cleanup); err != nil {
		crashHelperFatal(err)
	}
	os.Exit(0)
}

// This test runs only in the sacrificial test binary. Its -test.run argument
// makes it the test run that EndWithTest must bind the explicit helper to.
func TestCrashHelperLifetimeParent(t *testing.T) {
	role := os.Getenv(crashParentEnv)
	if role == "" {
		t.Skip("only runs in the disposable lifetime parent")
	}
	if crashHelpers[role] == nil {
		t.Fatalf("unsupported crash role %q", role)
	}
	f := newSnapshotRoots(t)
	cmd := crashHelperCommand(role)
	switch role {
	case snapshotCrashRole:
		cmd.Env = append(cmd.Env, "HATAORI_SNAPSHOT_STATE="+f.stateDir, "HATAORI_SNAPSHOT_SOURCE="+f.sourceDir, "HATAORI_SNAPSHOT_CRASH_STEP=source-read")
	case preparationCrashRole:
		binding, _ := json.Marshal(snapshotBinding{"scope", "note", versionOf("original")})
		cmd.Env = append(cmd.Env, "HATAORI_PUT_BACK_STATE="+f.stateDir, "HATAORI_PUT_BACK_SOURCE="+f.sourceDir, "HATAORI_PUT_BACK_ORIGINAL_BINDING="+string(binding), "HATAORI_PUT_BACK_CRASH=current-checked")
	case restoreCrashRole:
		cmd.Env = append(cmd.Env, "HATAORI_RESTORE_TEST_STATE="+f.stateDir, "HATAORI_RESTORE_TEST_SOURCE="+f.sourceDir, "HATAORI_RESTORE_TEST_CRASH=validated")
	}
	cleanup := os.NewFile(3, "crash-helper-cleanup")
	defer cleanup.Close()
	cmd.ExtraFiles = []*os.File{cleanup}
	child := startCrashLifetimeProcess(t, cmd)
	// On failure the outer test closes stdin, allowing this parent's cleanups
	// to run even if the helper never reached its readiness boundary.
	cancel := make(chan struct{})
	go func() { io.Copy(io.Discard, os.Stdin); close(cancel) }()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-cancel:
			return
		case <-ticker.C:
			if !child.identity.running() {
				t.Fatal("helper ended before parent")
			}
		}
	}
}

// A direct child is never reaped until after our last possible signal. Its
// PID cannot be reused in between the identity check and Kill, including on
// Darwin where Wait and Signal on os.Process must not run concurrently.
type crashLifetimeChild struct {
	cmd      *osexec.Cmd
	identity crashProcess
	done     chan error
	err      error
}

func (c *crashLifetimeChild) wait(t *testing.T) error {
	t.Helper()
	if c.done == nil {
		c.done = make(chan error)
		go func() { c.err = c.cmd.Wait(); close(c.done) }()
	}
	select {
	case <-c.done:
		return c.err
	case <-time.After(5 * time.Second):
		t.Fatal("test-owned process did not finish")
		return nil
	}
}

func startCrashLifetimeProcess(t *testing.T, cmd *osexec.Cmd) *crashLifetimeChild {
	t.Helper()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	identity, err := crashProcessIdentity(cmd.Process.Pid)
	if err != nil {
		// Wait has not run: the child cannot have been reaped and its PID
		// cannot have been reused. This is still our direct child.
		cmd.Process.Kill()
		cmd.Wait()
		t.Fatal(err)
	}
	child := &crashLifetimeChild{cmd: cmd, identity: identity}
	t.Cleanup(func() {
		if child.done == nil && identity.running() {
			if err := cmd.Process.Kill(); err != nil {
				t.Errorf("kill test-owned child: %v", err)
			}
		}
		child.wait(t)
	})
	return child
}

func TestCrashHelpersEndWithTheirTestRun(t *testing.T) {
	for _, role := range []string{snapshotCrashRole, preparationCrashRole, restoreCrashRole} {
		t.Run(role, func(t *testing.T) {
			t.Parallel()
			if crashHelpers[role] == nil {
				t.Skip("restore crash helper is Linux-only")
			}
			// An independent process outside the sacrificial parent's tree.
			sentinel := startCrashLifetimeProcess(t, osexec.Command("sleep", "600"))
			ready := filepath.Join(t.TempDir(), "helper.json")
			parentCmd := osexec.Command(os.Args[0], "-test.run=^TestCrashHelperLifetimeParent$", "-test.timeout=2m")
			parentCmd.Env = append(os.Environ(), crashParentEnv+"="+role, crashHoldEnv+"="+ready, "TMPDIR="+t.TempDir())
			input, err := parentCmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			cleanupRead, cleanupWrite, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { cleanupRead.Close(); cleanupWrite.Close() })
			parentCmd.ExtraFiles = []*os.File{cleanupRead}
			parent := startCrashLifetimeProcess(t, parentCmd)
			cleanupRead.Close()
			t.Cleanup(func() {
				input.Close()
				// Registered after the parent's fallback cleanup, so it runs
				// first. The helper exits on EOF even without the guard.
				cleanupWrite.Close()
			})
			var helper crashProcess
			for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if raw, err := os.ReadFile(ready); err == nil {
					if err := json.Unmarshal(raw, &helper); err != nil || helper.PID <= 1 || helper.PID == parent.identity.PID || helper.PID == sentinel.identity.PID || !helper.running() {
						t.Fatalf("invalid helper identity: %+v, %v", helper, err)
					}
					break
				}
				if !parent.identity.running() || time.Now().After(deadline) {
					t.Fatal("actual crash helper did not reach its hold boundary")
				}
			}
			// Let the guard observe the living parent before killing it.
			time.Sleep(600 * time.Millisecond)
			if !helper.running() {
				t.Fatal("helper ended while its test run was alive")
			}
			deadline := time.Now().Add(60 * time.Second)
			// Signal before Wait can reap this direct child. Kill only the
			// parent, without cleanup or a process-group signal.
			if err := parentCmd.Process.Kill(); err != nil {
				t.Fatalf("SIGKILL disposable parent: %v", err)
			}
			err = parent.wait(t)
			exit, ok := err.(*osexec.ExitError)
			if !ok {
				t.Fatalf("parent did not exit from SIGKILL: %v", err)
			}
			status, ok := exit.Sys().(syscall.WaitStatus)
			if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
				t.Fatalf("parent did not exit from SIGKILL: %v", err)
			}
			for helper.running() && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			if helper.running() {
				t.Error("actual crash helper still runs 60 s after its test run was killed")
			}
			if !sentinel.identity.running() {
				t.Error("unrelated sentinel ended")
			}
		})
	}
}
