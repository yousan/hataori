package supervisor

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	osexec "os/exec"
	"path/filepath"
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

func (p crashProcess) kill() {
	if p.running() {
		process, err := os.FindProcess(p.PID)
		if err == nil {
			process.Kill()
			process.Release()
		}
	}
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
	for {
		time.Sleep(time.Hour)
	}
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
	_, done := startCrashLifetimeProcess(t, cmd)
	// On failure the outer test closes stdin, allowing this parent's cleanups
	// to run even if the helper never reached its readiness boundary.
	cancel := make(chan struct{})
	go func() { io.Copy(io.Discard, os.Stdin); close(cancel) }()
	select {
	case <-cancel:
	case err := <-done:
		t.Fatalf("helper ended before parent: %v", err)
	}
}

func startCrashLifetimeProcess(t *testing.T, cmd *osexec.Cmd) (crashProcess, <-chan error) {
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
	done := make(chan error, 1)
	go func() { done <- cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		identity.kill()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("test-owned process did not finish cleanup")
		}
	})
	return identity, done
}

func TestCrashHelpersEndWithTheirTestRun(t *testing.T) {
	for _, role := range []string{snapshotCrashRole, preparationCrashRole, restoreCrashRole} {
		t.Run(role, func(t *testing.T) {
			t.Parallel()
			if crashHelpers[role] == nil {
				t.Skip("restore crash helper is Linux-only")
			}
			// An independent process outside the sacrificial parent's tree.
			sentinel, _ := startCrashLifetimeProcess(t, osexec.Command("sleep", "600"))
			ready := filepath.Join(t.TempDir(), "helper.json")
			parentCmd := osexec.Command(os.Args[0], "-test.run=^TestCrashHelperLifetimeParent$", "-test.timeout=2m")
			parentCmd.Env = append(os.Environ(), crashParentEnv+"="+role, crashHoldEnv+"="+ready, "TMPDIR="+t.TempDir())
			input, err := parentCmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			parent, parentDone := startCrashLifetimeProcess(t, parentCmd)
			t.Cleanup(func() {
				input.Close()
				select {
				case <-parentDone:
				case <-time.After(5 * time.Second):
					t.Error("disposable parent did not finish cleanup")
				}
			})
			var helper crashProcess
			for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if raw, err := os.ReadFile(ready); err == nil {
					if err := json.Unmarshal(raw, &helper); err != nil || helper.PID <= 1 || helper.PID == parent.PID || helper.PID == sentinel.PID || !helper.running() {
						t.Fatalf("invalid helper identity: %+v, %v", helper, err)
					}
					t.Cleanup(helper.kill)
					break
				}
				if !parent.running() || time.Now().After(deadline) {
					t.Fatal("actual crash helper did not reach its hold boundary")
				}
			}
			// Let the guard observe the living parent before killing it.
			time.Sleep(600 * time.Millisecond)
			if !helper.running() {
				t.Fatal("helper ended while its test run was alive")
			}
			parent.kill() // SIGKILL only this parent; no cleanup and no group kill.
			<-parentDone
			deadline := time.Now().Add(60 * time.Second)
			for helper.running() && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			if helper.running() {
				t.Error("actual crash helper still runs 60 s after its test run was killed")
			}
			if !sentinel.running() {
				t.Error("unrelated sentinel ended")
			}
		})
	}
}
