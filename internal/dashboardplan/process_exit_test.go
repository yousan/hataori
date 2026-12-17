package dashboardplan

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/instance"
)

// The writer child is this test binary run again with these variables set.
const (
	childDirEnv  = "HATAORI_DASHBOARDPLAN_EXIT_CHILD_DIR"
	childModeEnv = "HATAORI_DASHBOARDPLAN_EXIT_CHILD_MODE"
	childLimit   = 30 * time.Second
)

// exitAck is what the writer child reports on its test pipe after its writes
// returned: the saved request and the metadata of the final persisted revision.
type exitAck struct {
	Saved  Request `json:"saved"`
	Status Status  `json:"status"`
	Err    string  `json:"err,omitempty"`
}

// exitClock and exitBinding match the fixture in repository_test.go; normalized
// policy/storage fixtures, not service or agent output.
var (
	exitNow     = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	exitExpires = exitNow.Add(time.Hour)
	exitBinding = Binding{strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64)}
	exitID      = strings.Repeat("a", 32)
)

func exitPlan(url string) (instance.RemoteDashboardPlan, error) {
	return instance.PlanRemoteDashboard([]byte(source), instance.RemoteDashboardChoice{Route: instance.RemoteRouteHTTPS, Device: instance.RemoteDevicePhone, URL: url})
}

// TestProcessExitWriterChild is the writer process. It does nothing unless the
// parent test started it. It never calls Close: it waits to be killed.
func TestProcessExitWriterChild(t *testing.T) {
	dir := os.Getenv(childDirEnv)
	if dir == "" {
		t.Skip("writer child of TestRepositoryRecoversAfterWriterProcessDies")
	}
	pipe := os.NewFile(3, "ack")
	ack := runWriterChild(dir, os.Getenv(childModeEnv))
	if err := json.NewEncoder(pipe).Encode(ack); err != nil || ack.Err != "" {
		os.Exit(2)
	}
	// Hold the repository (and its lock) open until the parent kills us. If the
	// parent goes away first, stdin closes; exit without Close either way.
	io.Copy(io.Discard, os.Stdin)
	os.Exit(3)
}

func runWriterChild(dir, mode string) exitAck {
	fail := func(err error) exitAck { return exitAck{Err: fmt.Sprint(err)} }
	r, err := Create(dir, exitBinding.Instance)
	if err != nil {
		return fail(err)
	}
	plan, err := exitPlan("https://dashboard.example")
	if err != nil {
		return fail(err)
	}
	saved, err := r.Save(exitBinding, exitID, 0, []byte(source), plan, exitExpires, exitNow)
	if err != nil {
		return fail(err)
	}
	status := statusOf(saved)
	switch mode {
	case Unverified:
	case Cancelled:
		status, err = r.Cancel(exitBinding, exitID, saved.Revision, exitNow)
	case Expired:
		status, err = r.Status(exitBinding, exitID, exitExpires)
	default:
		err = fmt.Errorf("unknown mode %q", mode)
	}
	if err != nil {
		return fail(err)
	}
	return exitAck{Saved: saved, Status: status}
}

type writerChild struct {
	cmd    *exec.Cmd
	stdin  io.Closer
	done   chan error
	reaped bool
}

func startWriterChild(t *testing.T, dir, mode string) (*writerChild, exitAck) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestProcessExitWriterChild$", "-test.count=1")
	cmd.Env = append(os.Environ(), childDirEnv+"="+dir, childModeEnv+"="+mode)
	cmd.ExtraFiles = []*os.File{write}
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	write.Close()
	c := &writerChild{cmd: cmd, stdin: stdin, done: make(chan error, 1)}
	go func() { c.done <- cmd.Wait() }()
	t.Cleanup(func() {
		// Only on failure paths: the test itself kills and reaps the child.
		if !c.reaped {
			cmd.Process.Kill()
			select {
			case <-c.done:
			case <-time.After(childLimit):
				t.Errorf("writer child %d not reaped within %v", cmd.Process.Pid, childLimit)
			}
		}
	})
	acks := make(chan exitAck, 1)
	errs := make(chan error, 1)
	go func() {
		var ack exitAck
		if err := json.NewDecoder(read).Decode(&ack); err != nil {
			errs <- err
			return
		}
		acks <- ack
	}()
	select {
	case ack := <-acks:
		if ack.Err != "" {
			t.Fatal("writer child failed:", ack.Err)
		}
		return c, ack
	case err := <-errs:
		t.Fatal("no acknowledgement from writer child:", err)
	case <-time.After(childLimit):
		t.Fatal("writer child did not acknowledge in time")
	}
	return nil, exitAck{}
}

// kill terminates exactly this child, without letting it run Close, and waits
// for it within a bound.
func (c *writerChild) kill(t *testing.T) {
	t.Helper()
	pid := c.cmd.Process.Pid
	started := time.Now()
	if err := c.cmd.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	select {
	case <-c.done:
		c.reaped = true
	case <-time.After(childLimit):
		t.Fatalf("writer child %d not reaped within %v", pid, childLimit)
	}
	status, ok := c.cmd.ProcessState.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatalf("writer child %d did not die by SIGKILL: %v", pid, c.cmd.ProcessState)
	}
	c.stdin.Close()
	t.Logf("writer child %d killed by SIGKILL, reaped after %v (bound %v)", pid, time.Since(started).Round(time.Millisecond), childLimit)
}

// recovered checks, read-only, that the repository in dir still holds exactly
// the acknowledged record in its acknowledged state.
func recovered(dir string, ack exitAck) error {
	r, err := Open(dir, exitBinding.Instance)
	if err != nil {
		return fmt.Errorf("open after writer exit: %w", err)
	}
	defer r.Close()
	status, err := r.Status(exitBinding, exitID, exitNow)
	if err != nil || status != ack.Status {
		return fmt.Errorf("status %+v %v, acknowledged %+v", status, err, ack.Status)
	}
	got, err := r.Load(exitBinding, exitID, ack.Status.Revision, []byte(source), exitNow)
	want := ack.Saved
	want.Revision, want.State = ack.Status.Revision, ack.Status.State
	if err != nil || got != want {
		return fmt.Errorf("load %+v %v, acknowledged %+v", got, err, want)
	}
	if got.Binding != exitBinding || got.Plan.Status != instance.RemotePlanUnverified || got.Plan != ack.Saved.Plan {
		return fmt.Errorf("binding or plan changed: %+v", got)
	}
	changed := []byte(source + "\n")
	if _, err := r.Load(exitBinding, exitID, ack.Status.Revision, changed, exitNow); !errors.Is(err, ErrConflict) {
		return fmt.Errorf("load under changed configuration: %v", err)
	}
	if ack.Status.State == Unverified {
		return nil
	}
	// A terminal ID is not usable again: not as a new request, nor revived.
	if _, err := r.Save(exitBinding, exitID, 0, []byte(source), ack.Saved.Plan, exitExpires, exitNow); !errors.Is(err, ErrConflict) {
		return fmt.Errorf("terminal ID reused for a new request: %v", err)
	}
	if _, err := r.Save(exitBinding, exitID, ack.Status.Revision, []byte(source), ack.Saved.Plan, exitExpires, exitNow); !errors.Is(err, ErrInactive) {
		return fmt.Errorf("terminal request revived: %v", err)
	}
	if again, err := r.Status(exitBinding, exitID, exitNow); err != nil || again != ack.Status || again.State == Unverified {
		return fmt.Errorf("status became active: %+v %v", again, err)
	}
	return nil
}

type fileState struct {
	ino  uint64
	mode os.FileMode
	data []byte
}

func snapshotDir(t *testing.T, dir string) map[string]fileState {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]fileState{}
	for _, entry := range entries {
		name := filepath.Join(dir, entry.Name())
		info, err := os.Lstat(name)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = fileState{info.Sys().(*syscall.Stat_t).Ino, info.Mode(), data}
	}
	return files
}

func names(files map[string]fileState) []string {
	var out []string
	for name := range files {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// mutatedCopy copies the repository into a new private directory and edits the
// acknowledged record there; the original repository is not touched.
func mutatedCopy(t *testing.T, dir string, edit func(map[string]Request)) string {
	t.Helper()
	copyDir := t.TempDir()
	if err := os.Chmod(copyDir, 0700); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, journalName))
	if err != nil {
		t.Fatal(err)
	}
	var j journal
	if err := json.Unmarshal(data, &j); err != nil {
		t.Fatal(err)
	}
	edit(j.Requests)
	if data, err = json.Marshal(j); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"repository.lock": nil, journalName: data} {
		if err := os.WriteFile(filepath.Join(copyDir, name), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return copyDir
}

func TestRepositoryRecoversAfterWriterProcessDies(t *testing.T) {
	for _, mode := range []string{Unverified, Cancelled, Expired} {
		t.Run(mode, func(t *testing.T) {
			parent := t.TempDir()
			// Ancestors of the private directory must not be group-writable,
			// whatever the umask.
			if err := os.Chmod(parent, 0700); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(parent, "plans")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(parent, "outside")
			if err := os.WriteFile(outside, []byte("outside sentinel"), 0600); err != nil {
				t.Fatal(err)
			}

			child, ack := startWriterChild(t, dir, mode)
			wantRevision := map[string]uint64{Unverified: 1, Cancelled: 2, Expired: 2}[mode]
			if ack.Saved.Revision != 1 || ack.Saved.State != Unverified || ack.Status.State != mode || ack.Status.Revision != wantRevision {
				t.Fatalf("unexpected acknowledgement %+v", ack)
			}

			// While the writer lives, a second opener is refused and writes nothing.
			journalAtAck, err := os.ReadFile(filepath.Join(dir, journalName))
			if err != nil {
				t.Fatal(err)
			}
			if r, err := Open(dir, exitBinding.Instance); !errors.Is(err, ErrLocked) {
				if r != nil {
					r.Close()
				}
				t.Fatal("second opener admitted while the writer lives:", err)
			}
			// Unrelated files the repository must leave alone: a scratch file
			// as a crashed write leaves it, and a foreign file.
			scratch := ".plans-" + strings.Repeat("c", 32)
			for name, content := range map[string]string{scratch: `{"partial":`, "unrelated": "keep me"} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			atAck := snapshotDir(t, dir)
			if !bytes.Equal(atAck[journalName].data, journalAtAck) {
				t.Fatal("refused opener changed the journal")
			}

			child.kill(t)

			if err := recovered(dir, ack); err != nil {
				t.Fatal(err)
			}
			afterRecovery := snapshotDir(t, dir)
			if got, want := names(afterRecovery), names(atAck); !slices.Equal(got, want) {
				t.Fatalf("files changed: %v, want %v", got, want)
			}
			for name, before := range atAck {
				after := afterRecovery[name]
				// Same inode: the lock file was not removed and the journal
				// was not replaced; same bytes: history was not reset.
				if after.ino != before.ino || after.mode != before.mode || !bytes.Equal(after.data, before.data) {
					t.Fatalf("%s changed across writer exit and recovery", name)
				}
			}

			// The new opener can also write, still without cleaning up.
			r, err := Open(dir, exitBinding.Instance)
			if err != nil {
				t.Fatal(err)
			}
			other := strings.Repeat("b", 32)
			if _, err := r.Save(exitBinding, other, 0, []byte(source), ack.Saved.Plan, exitExpires, exitNow); err != nil {
				t.Fatal("new opener cannot write:", err)
			}
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			afterWrite := snapshotDir(t, dir)
			if got, want := names(afterWrite), names(atAck); !slices.Equal(got, want) {
				t.Fatalf("files after write: %v, want %v", got, want)
			}
			for _, name := range []string{scratch, "unrelated", "repository.lock"} {
				if afterWrite[name].ino != atAck[name].ino || !bytes.Equal(afterWrite[name].data, atAck[name].data) {
					t.Fatalf("%s changed by a later write", name)
				}
			}
			if err := recovered(dir, ack); err != nil {
				t.Fatal("acknowledged record changed by a later write:", err)
			}
			if data, err := os.ReadFile(outside); err != nil || string(data) != "outside sentinel" {
				t.Fatal("file outside the repository changed", err)
			}

			// Negative controls: the same check fails when the acknowledged
			// record is lost or its terminal history is revived.
			lost := mutatedCopy(t, dir, func(requests map[string]Request) { delete(requests, exitID) })
			if err := recovered(lost, ack); err == nil {
				t.Fatal("control: a lost acknowledged record passed the check")
			}
			if mode != Unverified {
				revived := mutatedCopy(t, dir, func(requests map[string]Request) {
					p := requests[exitID]
					p.State = Unverified
					requests[exitID] = p
				})
				if err := recovered(revived, ack); err == nil {
					t.Fatal("control: revived terminal history passed the check")
				}
			} else {
				changedPlan := mutatedCopy(t, dir, func(requests map[string]Request) {
					p := requests[exitID]
					p.Plan, _ = exitPlan("https://other.example")
					requests[exitID] = p
				})
				if err := recovered(changedPlan, ack); err == nil {
					t.Fatal("control: a changed acknowledged plan passed the check")
				}
			}
		})
	}
}
