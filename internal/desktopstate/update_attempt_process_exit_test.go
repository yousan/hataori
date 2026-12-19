package desktopstate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// exitCaseEnv makes a run of TestUpdateAttemptProcessExitRetainsUncertainty
// the child: it drives the production attempt store named by the case and
// exits at the case's boundary with os.Exit, so no defer, Close or cleanup of
// the child runs.
const exitCaseEnv = "HATAORI_UPDATE_ATTEMPT_EXIT_CASE"

// exitChildCode is the only exit the parent accepts from a child.
const exitChildCode = 42

type exitCase struct {
	Attempt    string `json:"attempt"`
	Checkpoint string `json:"checkpoint"`
	Create     bool   `json:"create"`
	Boundary   string `json:"boundary"`
}

// After the last write of a transition the child exits before its caller
// acknowledges the result, or right after it does.
const (
	exitUnacknowledged = "unacknowledged"
	exitAcknowledged   = "acknowledged"
)

var (
	errRecoveryClearedPending  = errors.New("recovery cleared or changed the pending reservation")
	errRecoveryReportedSuccess = errors.New("recovery opened an interrupted attempt as confirmed")
	errRecoveryCertain         = errors.New("recovery inspected an interrupted attempt as certain")
	errRecoveryChangedHistory  = errors.New("recovery changed the retained history")
)

// exitCheckpointStore is the test's normalized independent caller store: one
// durable exclusive file per reservation and per acknowledgment, outside the
// attempt directory. It is not the parent integration's checkpoint store.
type exitCheckpointStore struct{ dir string }

type exitReservation struct {
	Previous UpdateAttemptReceipt `json:"previous"`
	Next     UpdateAttemptReceipt `json:"next"`
}

// load returns the checkpoint and the reserved next receipt of a pending
// reservation, as a recovering process reads them.
func (s exitCheckpointStore) load() (UpdateAttemptCheckpoint, UpdateAttemptReceipt, error) {
	var checkpoint UpdateAttemptCheckpoint
	var reserved UpdateAttemptReceipt
	for n := 1; n <= 3; n++ {
		data, err := os.ReadFile(filepath.Join(s.dir, fmt.Sprintf("reserve-%d.json", n)))
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		var r exitReservation
		if err != nil || json.Unmarshal(data, &r) != nil || r.Previous != checkpoint.Confirmed || r.Next.Revision != n {
			return checkpoint, reserved, fmt.Errorf("checkpoint store: bad reservation %d: %v", n, err)
		}
		data, err = os.ReadFile(filepath.Join(s.dir, fmt.Sprintf("ack-%d.json", n)))
		if errors.Is(err, os.ErrNotExist) {
			checkpoint.Pending, reserved = true, r.Next
			break
		}
		var ack UpdateAttemptReceipt
		if err != nil || json.Unmarshal(data, &ack) != nil || ack != r.Next {
			return checkpoint, reserved, fmt.Errorf("checkpoint store: bad acknowledgment %d: %v", n, err)
		}
		checkpoint.Confirmed = ack
	}
	return checkpoint, reserved, nil
}

func (s exitCheckpointStore) reserve(previous, next UpdateAttemptReceipt) error {
	checkpoint, _, err := s.load()
	if err != nil || checkpoint.Pending || checkpoint.Confirmed != previous || next.Revision != previous.Revision+1 {
		return errors.Join(errors.New("checkpoint store: reservation conflict"), err)
	}
	data, _ := json.Marshal(exitReservation{Previous: previous, Next: next})
	return writeExitDurable(s.dir, fmt.Sprintf("reserve-%d.json", next.Revision), data)
}

func (s exitCheckpointStore) acknowledge(receipt UpdateAttemptReceipt) error {
	checkpoint, reserved, err := s.load()
	if err != nil || !checkpoint.Pending || receipt != reserved {
		return errors.Join(errors.New("checkpoint store: acknowledgment does not match the reservation"), err)
	}
	data, _ := json.Marshal(receipt)
	return writeExitDurable(s.dir, fmt.Sprintf("ack-%d.json", receipt.Revision), data)
}

func writeExitDurable(dir, name string, data []byte) error {
	file, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	err = errors.Join(err, file.Sync(), file.Close())
	if err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

// attemptRecovery is what a recovering process concludes from the attempt
// directory and the checkpoint store.
type attemptRecovery struct {
	checkpoint UpdateAttemptCheckpoint
	reserved   UpdateAttemptReceipt
	openErr    error
	latest     UpdateAttemptReceipt
	history    []UpdateAttemptReceipt
	inspectErr error
}

// recoverAttempt reopens with Open and inspects, read-only. It never calls
// Create over existing state and offers no retry, rollback or restoration.
func recoverAttempt(t *testing.T, attempt string, store exitCheckpointStore) attemptRecovery {
	t.Helper()
	checkpoint, reserved, err := store.load()
	if err != nil {
		t.Fatal(err)
	}
	return recoverWith(attempt, checkpoint, reserved, store)
}

// recoverPendingAsConfirmed is the control: it treats the pending
// reservation as if the caller had acknowledged it.
func recoverPendingAsConfirmed(t *testing.T, attempt string, store exitCheckpointStore) attemptRecovery {
	t.Helper()
	checkpoint, reserved, err := store.load()
	if err != nil {
		t.Fatal(err)
	}
	if checkpoint.Pending {
		checkpoint, reserved = UpdateAttemptCheckpoint{Confirmed: reserved}, UpdateAttemptReceipt{}
	}
	return recoverWith(attempt, checkpoint, reserved, store)
}

func recoverWith(attempt string, checkpoint UpdateAttemptCheckpoint, reserved UpdateAttemptReceipt, store exitCheckpointStore) attemptRecovery {
	r := attemptRecovery{checkpoint: checkpoint, reserved: reserved}
	a, err := OpenUpdateAttempt(attempt, attemptBinding(), checkpoint, store.reserve)
	r.openErr = err
	if err == nil {
		r.latest = a.Latest()
		a.Close()
	}
	r.history, r.inspectErr = InspectUpdateAttempt(attempt, attemptBinding(), checkpoint)
	return r
}

// checkInterruptedRecovery is the named assertion for an attempt whose
// process died before its caller acknowledged the transition.
func checkInterruptedRecovery(r attemptRecovery, reserved UpdateAttemptReceipt, retained []UpdateAttemptReceipt) error {
	var errs []error
	if !r.checkpoint.Pending || r.reserved != reserved {
		errs = append(errs, errRecoveryClearedPending)
	}
	if r.openErr == nil {
		errs = append(errs, fmt.Errorf("%w: latest %+v", errRecoveryReportedSuccess, r.latest))
	}
	if !errors.Is(r.inspectErr, ErrUpdateAttemptUncertain) {
		errs = append(errs, fmt.Errorf("%w: %v", errRecoveryCertain, r.inspectErr))
	}
	if len(r.history) != len(retained) || len(retained) > 0 && !reflect.DeepEqual(r.history, retained) {
		errs = append(errs, fmt.Errorf("%w: got %+v, want %+v", errRecoveryChangedHistory, r.history, retained))
	}
	return errors.Join(errs...)
}

// A process that dies at a supported persistence boundary of the production
// attempt store, or right after an acknowledged Advance, leaves state that a
// later process reopens only as it was acknowledged: a complete acknowledged
// record keeps its exact identity, revision and phase, and a partial or
// unacknowledged one stays uncertain with its pending reservation intact.
func TestUpdateAttemptProcessExitRetainsUncertainty(t *testing.T) {
	if spec := os.Getenv(exitCaseEnv); spec != "" {
		runExitChild(t, spec)
		return
	}

	// The desired Stop, the selected binary and unrelated bytes sit outside
	// the separately supplied attempt directories.
	ctx := context.Background()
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
	if err := os.WriteFile(filepath.Join(instance, "unrelated-work"), []byte("only copy of unrelated work"), 0o600); err != nil {
		t.Fatal(err)
	}
	binaryBefore, err := os.ReadFile(selected.Binary)
	if err != nil {
		t.Fatal(err)
	}
	instanceBefore := exitSnapshot(t, instance)

	prepared := UpdateAttemptReceipt{Binding: attemptBinding(), Revision: 1, Stage: UpdatePrepared, Evidence: "candidate prepared; no switch performed"}
	started := UpdateAttemptReceipt{Binding: attemptBinding(), Revision: 2, Stage: UpdateSwitchStarted, Evidence: "switch intent observed", Previous: updateAttemptDigest(prepared)}

	type exitExpectation struct {
		create   bool
		boundary string
		retained int // receipts readable after the exit
	}
	var cases []exitExpectation
	for _, name := range []string{"binding.json", "receipt-1.json", "receipt-1.seal"} {
		for _, point := range []string{"create", "write", "file-sync", "dir-sync"} {
			retained := 0
			if name == "receipt-1.seal" && (point == "file-sync" || point == "dir-sync") {
				retained = 1
			}
			cases = append(cases, exitExpectation{true, name + ":" + point, retained})
		}
	}
	cases = append(cases, exitExpectation{true, exitUnacknowledged, 1})
	for _, name := range []string{"receipt-2.json", "receipt-2.seal"} {
		for _, point := range []string{"create", "write", "file-sync", "dir-sync"} {
			retained := 1
			if name == "receipt-2.seal" && (point == "file-sync" || point == "dir-sync") {
				retained = 2
			}
			cases = append(cases, exitExpectation{false, name + ":" + point, retained})
		}
	}
	cases = append(cases, exitExpectation{false, exitUnacknowledged, 2}, exitExpectation{false, exitAcknowledged, 2})

	for _, c := range cases {
		phase := "advance"
		if c.create {
			phase = "create"
		}
		t.Run(phase+"/"+c.boundary, func(t *testing.T) {
			attempt := rootFixture(t)
			store := exitCheckpointStore{rootFixture(t)}
			reserved := prepared
			if !c.create {
				a, err := CreateUpdateAttempt(attempt, attemptBinding(), prepared.Evidence, store.reserve)
				if err != nil {
					t.Fatal(err)
				}
				if a.Latest() != prepared {
					t.Fatal("created receipt differs from the expected one", a.Latest())
				}
				if err := store.acknowledge(prepared); err != nil {
					t.Fatal(err)
				}
				a.Close()
				reserved = started
			}
			runExitParent(t, exitCase{Attempt: attempt, Checkpoint: store.dir, Create: c.create, Boundary: c.boundary})

			attemptAfterExit := exitSnapshot(t, attempt)
			storeAfterExit := exitSnapshot(t, store.dir)
			retained := []UpdateAttemptReceipt{prepared, started}[:c.retained]
			r := recoverAttempt(t, attempt, store)
			if c.boundary == exitAcknowledged {
				if r.checkpoint != (UpdateAttemptCheckpoint{Confirmed: started}) || r.openErr != nil || r.inspectErr != nil {
					t.Fatalf("acknowledged Advance not reopened: %+v", r)
				}
				if r.latest != started || r.latest.Binding.InstanceID != "instance-A" || r.latest.Binding.AttemptID != "attempt-A" ||
					r.latest.Revision != 2 || r.latest.Stage != UpdateSwitchStarted || !reflect.DeepEqual(r.history, retained) {
					t.Fatalf("acknowledged record changed across process death: latest %+v history %+v", r.latest, r.history)
				}
			} else {
				if err := checkInterruptedRecovery(r, reserved, retained); err != nil {
					t.Fatal(err)
				}
				control := recoverPendingAsConfirmed(t, attempt, store)
				err := checkInterruptedRecovery(control, reserved, retained)
				if !errors.Is(err, errRecoveryClearedPending) {
					t.Fatal("the control that treats a pending attempt as confirmed passed the assertion", err)
				}
				if c.retained == reserved.Revision && !errors.Is(err, errRecoveryReportedSuccess) {
					t.Fatal("the control did not open the complete unacknowledged record as confirmed", err)
				}
			}
			if !reflect.DeepEqual(attemptAfterExit, exitSnapshot(t, attempt)) || !reflect.DeepEqual(storeAfterExit, exitSnapshot(t, store.dir)) {
				t.Fatal("recovery changed the attempt or the checkpoint store")
			}
			if !reflect.DeepEqual(instanceBefore, exitSnapshot(t, instance)) {
				t.Fatal("process death changed the instance's bytes")
			}
		})
	}

	binaryAfter, err := os.ReadFile(selected.Binary)
	if err != nil || !bytes.Equal(binaryBefore, binaryAfter) {
		t.Fatal("the selected binary changed", err)
	}
	s, err = Open(ctx, instance)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if selection, err := s.Read(ctx); err != nil || selection != selected || selection.Intent != Stopped {
		t.Fatal("process death changed the stopped selection", selection, err)
	}
}

// runExitParent starts one bounded child and requires it to end with
// exitChildCode, which only the case's boundary produces.
func runExitParent(t *testing.T, c exitCase) {
	t.Helper()
	spec, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out bytes.Buffer
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestUpdateAttemptProcessExitRetainsUncertainty$", "-test.count=1", "-test.timeout=25s")
	child.Env = append(os.Environ(), exitCaseEnv+"="+string(spec))
	child.Stdout, child.Stderr = &out, &out
	child.WaitDelay = 5 * time.Second
	err = child.Run()
	var exit *exec.ExitError
	if ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != exitChildCode {
		t.Fatalf("child did not exit at %s: %v (context %v)\n%s", c.Boundary, err, ctx.Err(), out.Bytes())
	}
}

func runExitChild(t *testing.T, spec string) {
	var c exitCase
	if err := json.Unmarshal([]byte(spec), &c); err != nil {
		t.Fatal(err)
	}
	store := exitCheckpointStore{c.Checkpoint}
	exitAt := func(step string) error {
		if step == c.Boundary {
			os.Exit(exitChildCode)
		}
		return nil
	}
	if c.Create {
		a, err := createUpdateAttempt(c.Attempt, attemptBinding(), "candidate prepared; no switch performed", store.reserve, exitAt)
		if err != nil {
			t.Fatal(err)
		}
		exitAt(exitUnacknowledged)
		a.Close()
		t.Fatalf("boundary %q was not reached", c.Boundary)
	}
	checkpoint, _, err := store.load()
	if err != nil {
		t.Fatal(err)
	}
	a, err := OpenUpdateAttempt(c.Attempt, attemptBinding(), checkpoint, store.reserve)
	if err != nil {
		t.Fatal(err)
	}
	a.fault = exitAt
	started, err := a.Advance(checkpoint.Confirmed, UpdateSwitchStarted, "switch intent observed")
	if err != nil {
		t.Fatal(err)
	}
	exitAt(exitUnacknowledged)
	if err := store.acknowledge(started); err != nil {
		t.Fatal(err)
	}
	exitAt(exitAcknowledged)
	a.Close()
	t.Fatalf("boundary %q was not reached", c.Boundary)
}

// exitSnapshot reads every regular file and link under dir.
func exitSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	if err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			files[path] = "link:" + target
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}
