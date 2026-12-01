package host

import (
	"errors"
	"syscall"
	"testing"
	"time"
)

func init() {
	extraRoles["start-error"] = func(args []string) int {
		writeStatus(args[0], Status{Error: "refused by the test host"})
		return 1
	}
}

// The caller stays alive after each host ends. Start must wait for every
// child, including one that exits by itself or returns a readiness error.
func TestStartReapsEveryHost(t *testing.T) {
	for _, how := range []string{"self-exit", "stop", "start-error"} {
		t.Run(how, func(t *testing.T) {
			dir := t.TempDir()
			t.Cleanup(func() { killGroups(dir) })
			c := hostCommand()
			spec := Spec{Argv: self("exit", "0"), Env: []string{}}
			if how == "stop" {
				spec.Argv = self("echo")
			}
			if how == "start-error" {
				c.Args = []string{"role", "start-error"}
			}
			pid, err := Start(c, dir, spec)
			if (err != nil) != (how == "start-error") || pid <= 1 {
				t.Fatalf("Start: pid %d, error %v", pid, err)
			}
			// Also collect a zombie left by the negative control, after
			// the assertion has failed. Never wait for unrelated children.
			t.Cleanup(func() { _, _ = syscall.Wait4(pid, nil, syscall.WNOHANG, nil) })
			if how == "stop" {
				if _, err := Stop(dir, time.Second, time.Second); err != nil {
					t.Fatal(err)
				}
			}
			waitFor(t, "the host child to be reaped", func() bool {
				return errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
			})
		})
	}
}
