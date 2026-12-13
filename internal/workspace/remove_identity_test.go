package workspace

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Only the nested-repository test uses this wrapper. Facts are read after the
// unchanged check refuses; missing facts cannot change its verdict.
func checkNestedRepository(x *removal) error {
	err := x.check()
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Reason != InUse {
		return err
	}
	pid := 0
	if detail, ok := strings.CutPrefix(refusal.Detail, "process "); ok {
		field, _, _ := strings.Cut(detail, " ")
		pid, _ = strconv.Atoi(strings.TrimSuffix(field, ","))
	}
	return &nestedRepositoryUse{Refusal: refusal, identity: nestedProcessIdentity(pid)}
}

type nestedRepositoryUse struct {
	*Refusal
	identity string
}

func (e *nestedRepositoryUse) Error() string {
	// The original Detail contains file names. Keep it available through Unwrap,
	// but print only the reason and the bounded identity facts.
	return "workspace: removal refused: " + string(e.Reason) + "; " + e.identity
}

func (e *nestedRepositoryUse) Unwrap() error { return e.Refusal }

func nestedProcessIdentity(pid int) string {
	name, descendant, alive := "unknown", "unknown", "unknown"
	if pid <= 0 {
		return "process=unknown executable=unknown descendant=unknown alive=unknown"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	// Each ps invocation selects exactly one PID and one field, never argv or
	// environment. Ancestors are followed only to answer the descendant question.
	field := func(pid int, key string) (string, bool) {
		out, err := exec.CommandContext(ctx, "ps", "-p", strconv.Itoa(pid), "-o", key+"=").Output()
		return strings.TrimSpace(string(out)), err == nil && len(strings.TrimSpace(string(out))) > 0
	}
	if runtime.GOOS == "linux" {
		if exe, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/exe"); err == nil {
			name = filepath.Base(exe)
		}
	} else if exe, ok := field(pid, "comm"); ok {
		name = filepath.Base(exe)
	}
	seen := make(map[int]bool)
	for current := pid; len(seen) < 64 && !seen[current]; {
		if current == os.Getpid() {
			descendant = strconv.FormatBool(current != pid)
			break
		}
		if current == 1 {
			descendant = "false"
			break
		}
		seen[current] = true
		parent, ok := field(current, "ppid")
		next, err := strconv.Atoi(parent)
		if !ok || err != nil || next <= 0 {
			break
		}
		current = next
	}
	// Read liveness last, as close to formatting the message as possible. A
	// zombie is no longer running. An absent record alone is not proof of exit.
	if state, ok := field(pid, "stat"); ok {
		alive = strconv.FormatBool(!strings.HasPrefix(state, "Z"))
	} else if errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		alive = "false"
	}
	return fmt.Sprintf("process=%d executable=%q descendant=%s alive=%s", pid, name, descendant, alive)
}

func TestNestedRepositoryInUseIdentity(t *testing.T) {
	x := newRemoval(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestNestedRepositoryIdentityChild$")
	cmd.Env = append(os.Environ(), "HATAORI_NESTED_IDENTITY_CHILD=1", "HATAORI_NESTED_IDENTITY_FILE="+filepath.Join(x.clone, "a"))
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		input.Close()
		if err := cmd.Wait(); err != nil {
			t.Errorf("identity child: %v", err)
		}
	})
	if ready, err := bufio.NewReader(out).ReadString('\n'); err != nil || ready != "ready\n" {
		t.Fatalf("identity child readiness: %q, %v", ready, err)
	}
	err = checkNestedRepository(x)
	wantRefusal(t, err, InUse, "")
	message := err.Error()
	for _, want := range []string{
		"process=" + strconv.Itoa(cmd.Process.Pid),
		"executable=" + strconv.Quote(filepath.Base(exe)),
		"descendant=true", "alive=true",
	} {
		if !strings.Contains(message, want) {
			t.Errorf("diagnosis %q does not contain %q", message, want)
		}
	}
	for _, private := range []string{x.tmp, x.clone, exe, "HATAORI_NESTED_IDENTITY", "-test.run", string(os.PathSeparator)} {
		if strings.Contains(message, private) {
			t.Errorf("diagnosis contains private process details: %q", message)
		}
	}
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Detail == "" {
		t.Fatal("diagnosis lost the original refusal")
	}
	// Losing access to ps loses only the facts it supplies. The same refusal
	// remains an error, with its original reason and details still available.
	t.Setenv("PATH", t.TempDir())
	missing := &nestedRepositoryUse{Refusal: refusal, identity: nestedProcessIdentity(cmd.Process.Pid)}
	for _, want := range []string{"descendant=unknown", "alive=unknown"} {
		if !strings.Contains(missing.Error(), want) {
			t.Errorf("unreadable identity: %q does not contain %q", missing.Error(), want)
		}
	}
	if runtime.GOOS != "linux" && !strings.Contains(missing.Error(), `executable="unknown"`) {
		t.Errorf("unreadable executable: %q", missing.Error())
	}
	wantRefusal(t, missing, InUse, "")
}

func TestNestedRepositoryIdentityChild(t *testing.T) {
	if os.Getenv("HATAORI_NESTED_IDENTITY_CHILD") != "1" {
		return
	}
	f, err := os.Open(os.Getenv("HATAORI_NESTED_IDENTITY_FILE"))
	if err != nil {
		t.Fatal("identity child could not open its fixture file")
	}
	defer f.Close()
	fmt.Println("ready")
	bufio.NewReader(os.Stdin).ReadByte()
}
