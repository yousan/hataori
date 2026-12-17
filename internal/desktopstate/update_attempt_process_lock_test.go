package desktopstate

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The update-attempt process-lock tests run the test binary again as the
// owner, contender and reader of one attempt repository. Each child is the
// production OpenUpdateAttempt in a process of its own; the parent only
// starts them, observes the lock and compares the bytes they leave.
const (
	attemptLockRoleEnv    = "HATAORI_TEST_ATTEMPT_LOCK_ROLE"
	attemptLockDirEnv     = "HATAORI_TEST_ATTEMPT_LOCK_DIR"
	attemptLockConfirmEnv = "HATAORI_TEST_ATTEMPT_LOCK_CONFIRMED"
	attemptLockReserveEnv = "HATAORI_TEST_ATTEMPT_LOCK_RESERVATIONS"
	attemptLockControlEnv = "HATAORI_TEST_ATTEMPT_LOCK_CONTROL"
	attemptLockMarker     = "attempt-lock-report "
	attemptLockWait       = 30 * time.Second
)

// attemptLockReport is the one line a child prints for the parent.
type attemptLockReport struct {
	Role       string                 `json:"role"`
	Opened     bool                   `json:"opened"`
	WouldBlock bool                   `json:"would_block"`
	Error      string                 `json:"error,omitempty"`
	Latest     UpdateAttemptReceipt   `json:"latest"`
	Advanced   UpdateAttemptReceipt   `json:"advanced"`
	History    []UpdateAttemptReceipt `json:"history,omitempty"`
}

// TestUpdateAttemptProcessLockHelper is the child side. Without its
// environment it does nothing.
func TestUpdateAttemptProcessLockHelper(t *testing.T) {
	role := os.Getenv(attemptLockRoleEnv)
	if role == "" {
		t.Skip("child process helper of the update-attempt process-lock tests")
	}
	dir := os.Getenv(attemptLockDirEnv)
	var confirmed UpdateAttemptReceipt
	if err := json.Unmarshal([]byte(os.Getenv(attemptLockConfirmEnv)), &confirmed); err != nil {
		t.Fatal(err)
	}
	// Normalized caller checkpoint store: every reservation a child asks for
	// becomes a new file, so a reservation the parent did not expect shows.
	reservations := os.Getenv(attemptLockReserveEnv)
	reserve := func(previous, next UpdateAttemptReceipt) error {
		name := filepath.Join(reservations, fmt.Sprintf("%s-revision-%d.json", role, next.Revision))
		file, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, err = file.Write(updateAttemptJSON(next))
		return errors.Join(err, file.Close())
	}
	report := func(r attemptLockReport) {
		r.Role = role
		data, _ := json.Marshal(r)
		fmt.Fprintln(os.Stdout, attemptLockMarker+string(data))
	}
	// One open: a refusal is reported, never retried.
	a, err := OpenUpdateAttempt(dir, attemptBinding(), confirmedAttempt(confirmed), reserve)
	if err != nil {
		report(attemptLockReport{Error: err.Error(), WouldBlock: errors.Is(err, syscall.EWOULDBLOCK)})
		return
	}
	defer a.Close()
	switch role {
	case "owner":
		if os.Getenv(attemptLockControlEnv) == "bypass-lock" {
			// Negative control: an owner that keeps the repository open but
			// not the process lock.
			if err := syscall.Flock(int(a.lease.Fd()), syscall.LOCK_UN); err != nil {
				t.Fatal(err)
			}
		}
		report(attemptLockReport{Opened: true, Latest: a.Latest()})
		// Hold the lock until the parent says close. If the parent's end of
		// stdin closes first, exit without a close report; -test.timeout
		// bounds the rest.
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		if strings.TrimSpace(line) != "close" {
			return
		}
		if err := a.Close(); err != nil {
			t.Fatal(err)
		}
		report(attemptLockReport{Latest: a.Latest()})
	case "contender":
		// A contender that got in would act as an owner.
		r := attemptLockReport{Opened: true, Latest: a.Latest()}
		r.Advanced, err = a.Advance(confirmed, UpdateReconciled, "contender outcome")
		if err != nil {
			r.Error = err.Error()
		}
		report(r)
	case "reader":
		r := attemptLockReport{Opened: true, Latest: a.Latest()}
		if err := a.Close(); err != nil {
			t.Fatal(err)
		}
		r.History, err = InspectUpdateAttempt(dir, attemptBinding(), confirmedAttempt(confirmed))
		if err != nil {
			r.Error = err.Error()
		}
		report(r)
	default:
		t.Fatal("unknown role", role)
	}
}

type attemptLockProcess struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	reports chan attemptLockReport
	exited  chan error
}

// startAttemptLockProcess starts one bounded child. Cleanup kills and reaps
// it if the test did not see it exit.
func startAttemptLockProcess(t *testing.T, role, dir, reservations string, confirmed UpdateAttemptReceipt, control string) *attemptLockProcess {
	t.Helper()
	data, _ := json.Marshal(confirmed)
	cmd := exec.Command(os.Args[0], "-test.run=^TestUpdateAttemptProcessLockHelper$", "-test.count=1", "-test.timeout=60s")
	cmd.Env = append(os.Environ(),
		attemptLockRoleEnv+"="+role,
		attemptLockDirEnv+"="+dir,
		attemptLockConfirmEnv+"="+string(data),
		attemptLockReserveEnv+"="+reservations,
		attemptLockControlEnv+"="+control,
	)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &attemptLockProcess{cmd: cmd, stdin: stdin, reports: make(chan attemptLockReport, 4), exited: make(chan error, 1)}
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)
		for scanner.Scan() {
			line, ok := strings.CutPrefix(scanner.Text(), attemptLockMarker)
			if !ok {
				continue
			}
			var r attemptLockReport
			if json.Unmarshal([]byte(line), &r) == nil {
				p.reports <- r
			}
		}
		close(p.reports)
		p.exited <- cmd.Wait()
	}()
	t.Cleanup(func() {
		stdin.Close()
		select {
		case <-p.exited:
			return
		default:
		}
		cmd.Process.Kill()
		select {
		case <-p.exited:
		case <-time.After(attemptLockWait):
			t.Errorf("%s child %d was not reaped", role, cmd.Process.Pid)
		}
	})
	return p
}

func (p *attemptLockProcess) report(t *testing.T) attemptLockReport {
	t.Helper()
	select {
	case r, ok := <-p.reports:
		if !ok {
			t.Fatal("child exited without a report")
		}
		return r
	case <-time.After(attemptLockWait):
		t.Fatal("child sent no report in time")
	}
	return attemptLockReport{}
}

func (p *attemptLockProcess) exit(t *testing.T) {
	t.Helper()
	select {
	case err := <-p.exited:
		p.exited <- err // keep it for cleanup
		if err != nil {
			t.Fatal("child exited abnormally:", err)
		}
	case <-time.After(attemptLockWait):
		t.Fatal("child did not exit in time")
	}
}

func (p *attemptLockProcess) alive() bool {
	select {
	case err := <-p.exited:
		p.exited <- err
		return false
	default:
		return true
	}
}

// probeAttemptLock reports whether another open file description of the
// lock file is refused the exclusive lock. It releases at once what it got.
func probeAttemptLock(t *testing.T, dir string) bool {
	t.Helper()
	file, err := os.OpenFile(filepath.Join(dir, "attempt.lock"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		return false
	}
	if !errors.Is(err, syscall.EWOULDBLOCK) {
		t.Fatal(err)
	}
	return true
}

type attemptLockFixture struct {
	dir, reservations string
	prepared, started UpdateAttemptReceipt
}

// newAttemptLockFixture leaves a pending attempt: switch-started, awaiting an
// outcome, acknowledged by the normalized caller checkpoint.
func newAttemptLockFixture(t *testing.T) attemptLockFixture {
	t.Helper()
	dir, a := newAttempt(t)
	prepared := a.Latest()
	started := advanceAttempt(t, a, prepared, UpdateSwitchStarted, "switch intent observed")
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	return attemptLockFixture{dir: dir, reservations: rootFixture(t), prepared: prepared, started: started}
}

// liveContention starts an owner, then a contender while the owner is alive.
func liveContention(t *testing.T, f attemptLockFixture, control string) (owner *attemptLockProcess, held bool, contender attemptLockReport) {
	t.Helper()
	owner = startAttemptLockProcess(t, "owner", f.dir, f.reservations, f.started, control)
	ready := owner.report(t)
	if !ready.Opened || ready.Latest != f.started {
		t.Fatalf("owner did not retain the exact attempt: %+v", ready)
	}
	held = probeAttemptLock(t, f.dir)
	c := startAttemptLockProcess(t, "contender", f.dir, f.reservations, f.started, "")
	contender = c.report(t)
	c.exit(t)
	if !owner.alive() {
		t.Fatal("owner ended before the contender finished")
	}
	return owner, held, contender
}

func contentionRefused(r attemptLockReport) error {
	if r.Opened || !r.WouldBlock {
		return fmt.Errorf("contender was not refused by the live owner's lock: %+v", r)
	}
	return nil
}

func TestUpdateAttemptProcessLockRefusesLiveContender(t *testing.T) {
	ctx := context.Background()
	f := newAttemptLockFixture(t)
	lockBefore, err := os.Stat(filepath.Join(f.dir, "attempt.lock"))
	if err != nil {
		t.Fatal(err)
	}
	attemptBefore := attemptFiles(t, f.dir)

	// Instance state outside the attempt repository: the selected binary,
	// desired Stop and unrelated bytes.
	instance := rootFixture(t)
	s, err := Open(ctx, instance)
	if err != nil {
		t.Fatal(err)
	}
	selected := stagedFixture(t, s, "1.0.0")
	selected.Intent = Stopped
	if err := s.Register(ctx, selected); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if err := os.WriteFile(filepath.Join(instance, "unrelated"), []byte("unrelated bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot := func() map[string]string {
		t.Helper()
		result := map[string]string{}
		if err := filepath.WalkDir(instance, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			result[path] = string(data)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return result
	}
	instanceBefore := snapshot()

	owner, held, contender := liveContention(t, f, "")
	if !held {
		t.Fatal("live owner did not hold the process lock")
	}
	if err := contentionRefused(contender); err != nil {
		t.Fatal(err)
	}
	if !probeAttemptLock(t, f.dir) {
		t.Fatal("owner lost the process lock after the refusal")
	}
	if !reflect.DeepEqual(attemptBefore, attemptFiles(t, f.dir)) {
		t.Fatal("refusal changed the attempt's receipts")
	}
	if len(attemptFiles(t, f.reservations)) != 0 {
		t.Fatal("refusal made a reservation")
	}
	if !reflect.DeepEqual(instanceBefore, snapshot()) {
		t.Fatal("refusal changed instance bytes")
	}

	// Another disposable instance's repository is independently usable while
	// the first owner lives.
	other := attemptBinding()
	other.AttemptID, other.InstanceID = "attempt-B", "instance-B"
	otherDir := rootFixture(t)
	b, err := CreateUpdateAttempt(otherDir, other, "other candidate prepared", testReserveAttempt)
	if err != nil {
		t.Fatal(err)
	}
	otherStarted := advanceAttempt(t, b, b.Latest(), UpdateSwitchStarted, "other switch intent")
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	b, err = OpenUpdateAttempt(otherDir, other, confirmedAttempt(otherStarted), testReserveAttempt)
	if err != nil {
		t.Fatal("other instance's repository was blocked:", err)
	}
	if b.Latest() != otherStarted {
		t.Fatal("other instance's repository lost its attempt")
	}
	b.Close()
	if !owner.alive() || !probeAttemptLock(t, f.dir) || !reflect.DeepEqual(attemptBefore, attemptFiles(t, f.dir)) {
		t.Fatal("other instance's repository affected the first owner")
	}

	// Explicit normal close and exit of the first owner, then one plain open
	// in a new process: no lock-file removal, Create or retry.
	if _, err := io.WriteString(owner.stdin, "close\n"); err != nil {
		t.Fatal(err)
	}
	if closed := owner.report(t); closed.Latest != f.started {
		t.Fatalf("owner closed with another attempt: %+v", closed)
	}
	owner.exit(t)
	reader := startAttemptLockProcess(t, "reader", f.dir, f.reservations, f.started, "")
	read := reader.report(t)
	reader.exit(t)
	if !read.Opened || read.Error != "" || read.Latest != f.started ||
		!reflect.DeepEqual(read.History, []UpdateAttemptReceipt{f.prepared, f.started}) {
		t.Fatalf("new process did not read the exact pending attempt: %+v", read)
	}
	lockAfter, err := os.Stat(filepath.Join(f.dir, "attempt.lock"))
	if err != nil || !os.SameFile(lockBefore, lockAfter) {
		t.Fatal("lock file was replaced", err)
	}
	if !reflect.DeepEqual(attemptBefore, attemptFiles(t, f.dir)) || len(attemptFiles(t, f.reservations)) != 0 {
		t.Fatal("reopen changed receipts or reserved")
	}
	if !reflect.DeepEqual(instanceBefore, snapshot()) {
		t.Fatal("reopen changed instance bytes")
	}
	s, err = Open(ctx, instance)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if selection, err := s.Read(ctx); err != nil || selection != selected {
		t.Fatal("selected binary or desired Stop changed", selection, err)
	}
}

// Negative control: an owner that bypasses the process lock lets the
// contender in, so the live-contention assertion fails.
func TestUpdateAttemptProcessLockControlBypassFailsContention(t *testing.T) {
	f := newAttemptLockFixture(t)
	_, held, contender := liveContention(t, f, "bypass-lock")
	if held {
		t.Fatal("control still held the process lock")
	}
	if contentionRefused(contender) == nil {
		t.Fatal("live-contention assertion passed without the process lock")
	}
	if !contender.Opened || contender.Advanced.Stage != UpdateReconciled || len(attemptFiles(t, f.reservations)) != 1 {
		t.Fatalf("contender without the lock did not act as an owner: %+v", contender)
	}
}
