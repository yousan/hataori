package workerssh

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/proctest"
)

const lifetimeDirEnv = "HATAORI_WORKERSSH_LIFETIME_DIR"
const lifetimeRoleEnv = "HATAORI_WORKERSSH_LIFETIME_ROLE"

// Only the disposable run enters this body. Its cleanup deliberately does not
// run: the outer test kills the run after observing a live production relay or
// the original stderr helper child, through the normal helper launch paths.
func TestDisposableSSHHelperRun(t *testing.T) {
	dir := os.Getenv(lifetimeDirEnv)
	if dir == "" {
		t.Skip("only used by the disposable lifetime check")
	}
	t.Cleanup(func() { writePrivate(t, filepath.Join(dir, "cleanup-ran"), []byte("yes")) })
	switch os.Getenv(lifetimeRoleEnv) {
	case "relay":
		if _, err := host.Start(readinessHostCommand(), filepath.Join(dir, "relay"), host.Spec{Identity: "lifetime-relay", Relay: true}); err != nil {
			t.Fatal(err)
		}
	case "stderr":
		wrapper := filepath.Join(dir, "ssh-helper")
		if err := os.WriteFile(wrapper, []byte(sshStderrScript(dir)), 0700); err != nil {
			t.Fatal(err)
		}
		parent := exec.Command(wrapper)
		if err := parent.Run(); err != nil {
			t.Fatal(err)
		}
		// The immediate parent has now exited and was reaped. The handshake
		// in sshStderrHelper made the child see this still-live test run.
	default:
		t.Fatal("unknown disposable helper role")
	}
	writePrivate(t, filepath.Join(dir, "ready"), []byte("yes"))
	select {} // the outer test ends this run without t.Cleanup
}

func TestSSHHelpersEndWithTheirTestRun(t *testing.T) {
	// This unrelated process is not a descendant of either disposable run.
	sentinel := exec.Command("sleep", "60")
	if err := sentinel.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sentinel.Process.Kill(); sentinel.Wait() })
	for _, role := range []string{"relay", "stderr"} {
		t.Run(role, func(t *testing.T) {
			dir := t.TempDir()
			pidFiles := []string{filepath.Join(dir, "relay", host.HostPIDFile), filepath.Join(dir, "parent.pid"), filepath.Join(dir, "child.pid")}
			// Register before launch, so a partially started helper is also
			// covered. PID files identify only these disposable processes;
			// proctest refuses a PID reused since the file was written.
			t.Cleanup(func() {
				for _, path := range pidFiles {
					proctest.Kill(path)
				}
				for _, path := range pidFiles {
					if pid, ok := proctest.PID(path); ok {
						eventually(t, "disposable helper cleanup", func() bool { return proctest.Ended(pid) })
					}
				}
				// An abrupt host exit cannot remove its socket. Long paths
				// (especially macOS TMPDIR) place it outside t.TempDir.
				relayDir := filepath.Join(dir, "relay")
				socket := host.ComputedSocketPath(relayDir)
				if socket != filepath.Join(relayDir, host.SocketFile) {
					for _, path := range []string{socket, filepath.Dir(socket)} {
						// Remove only this socket and its empty directory.
						if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
							t.Error(err)
						}
					}
				}
			})
			run := exec.Command(os.Args[0], "-test.run=^TestDisposableSSHHelperRun$", "-test.timeout=90s")
			run.Env = append(os.Environ(), lifetimeDirEnv+"="+dir, lifetimeRoleEnv+"="+role)
			log, err := os.Create(filepath.Join(dir, "run.log"))
			if err != nil {
				t.Fatal(err)
			}
			defer log.Close()
			run.Stdout, run.Stderr = log, log
			if err := run.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- run.Wait() }()
			t.Cleanup(func() {
				run.Process.Kill()
				<-done
				if t.Failed() {
					data, _ := os.ReadFile(log.Name())
					t.Logf("disposable run: %s", data)
				}
			})
			eventually(t, "disposable helper ready", func() bool {
				_, err := os.Stat(filepath.Join(dir, "ready"))
				return err == nil
			})
			path := filepath.Join(dir, "child.pid")
			if role == "relay" {
				path = filepath.Join(dir, "relay", host.HostPIDFile)
				c, err := host.DialIdentity(context.Background(), filepath.Join(dir, "relay"), "lifetime-relay")
				if err != nil {
					t.Fatal("actual relay host is not running:", err)
				}
				c.Close()
			} else {
				parent, ok := proctest.PID(filepath.Join(dir, "parent.pid"))
				if !ok || !proctest.Ended(parent) {
					t.Fatal("stderr child's immediate parent has not exited")
				}
			}
			helper, ok := proctest.PID(path)
			if !ok || proctest.Ended(helper) {
				t.Fatal("recorded helper is not running")
			}
			// Give several EndWithTest polls a chance to catch an incorrect
			// immediate-parent binding before killing the actual test run.
			time.Sleep(time.Second)
			if proctest.Ended(helper) {
				t.Fatal("helper ended while the actual test run was alive")
			}
			if err := run.Process.Kill(); err != nil {
				t.Fatal(err)
			}
			// Bound lifetime well below 60 seconds. Check the child's expiry
			// marker too: scheduler delays must not let its natural fallback
			// make missing lifetime wiring pass.
			deadline := time.Now().Add(5 * time.Second)
			for !proctest.Ended(helper) {
				if time.Now().After(deadline) {
					t.Fatal("helper survived its test run for five seconds")
				}
				time.Sleep(10 * time.Millisecond)
			}
			if _, err := os.Stat(filepath.Join(dir, "child-expired")); !os.IsNotExist(err) {
				t.Error("stderr child reached its natural fallback:", err)
			}
			if proctest.Ended(sentinel.Process.Pid) {
				t.Error("unrelated sentinel was killed")
			}
			if _, err := os.Stat(filepath.Join(dir, "cleanup-ran")); !os.IsNotExist(err) {
				t.Fatal("disposable run cleanup unexpectedly ran:", err)
			}
		})
	}
}
