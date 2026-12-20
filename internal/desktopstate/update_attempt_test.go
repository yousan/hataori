package desktopstate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// These tests supply normalized durable-reservation acknowledgments. The
// parent integration must implement the actual independent checkpoint store.
func testReserveAttempt(previous, next UpdateAttemptReceipt) error { return nil }
func confirmedAttempt(receipt UpdateAttemptReceipt) UpdateAttemptCheckpoint {
	return UpdateAttemptCheckpoint{Confirmed: receipt}
}

func attemptBinding() UpdateAttemptBinding {
	return UpdateAttemptBinding{AttemptID: "attempt-A", InstanceID: "instance-A", CurrentManifest: "exact-current-manifest", CandidateManifest: "exact-candidate-manifest"}
}

func newAttempt(t *testing.T) (string, *UpdateAttempt) {
	t.Helper()
	dir := rootFixture(t)
	a, err := CreateUpdateAttempt(dir, attemptBinding(), "candidate prepared; no switch performed", testReserveAttempt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	return dir, a
}

func advanceAttempt(t *testing.T, a *UpdateAttempt, previous UpdateAttemptReceipt, stage, evidence string) UpdateAttemptReceipt {
	t.Helper()
	r, err := a.Advance(previous, stage, evidence)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestUpdateAttemptRestartAndExactReplay(t *testing.T) {
	for _, outcome := range []string{UpdateReconciled, UpdateFailed} {
		t.Run(outcome, func(t *testing.T) {
			dir, a := newAttempt(t)
			prepared := a.Latest()
			if prepared.Stage != UpdatePrepared || prepared.Revision != 1 || prepared.Binding != attemptBinding() {
				t.Fatal(prepared)
			}
			a.Close()
			a, err := OpenUpdateAttempt(dir, attemptBinding(), confirmedAttempt(prepared), testReserveAttempt)
			if err != nil {
				t.Fatal(err)
			}
			started := advanceAttempt(t, a, prepared, UpdateSwitchStarted, "switch intent observed")
			a.Close()
			a, err = OpenUpdateAttempt(dir, attemptBinding(), confirmedAttempt(started), testReserveAttempt)
			if err != nil {
				t.Fatal(err)
			}
			final := advanceAttempt(t, a, started, outcome, "caller supplied outcome evidence")
			before := attemptFiles(t, dir)
			if replay := advanceAttempt(t, a, prepared, UpdateSwitchStarted, "switch intent observed"); replay != started {
				t.Fatal("old exact replay changed the receipt")
			}
			if replay := advanceAttempt(t, a, started, outcome, "caller supplied outcome evidence"); replay != final {
				t.Fatal("outcome replay changed the receipt")
			}
			if !reflect.DeepEqual(before, attemptFiles(t, dir)) {
				t.Fatal("idempotent replay changed files")
			}
			a.Close()
			history, err := InspectUpdateAttempt(dir, attemptBinding(), confirmedAttempt(final))
			if err != nil || !reflect.DeepEqual(history, []UpdateAttemptReceipt{prepared, started, final}) {
				t.Fatalf("restart lost exact evidence: %+v %v", history, err)
			}
			a, err = OpenUpdateAttempt(dir, attemptBinding(), confirmedAttempt(final), testReserveAttempt)
			if err != nil {
				t.Fatal(err)
			}
			defer a.Close()
			if a.Latest() != final {
				t.Fatal("restart synthesized another state")
			}
			if _, err := a.Advance(final, UpdateSwitchStarted, "retry after terminal outcome"); err == nil {
				t.Fatal("terminal history advanced")
			}
		})
	}
}

func TestUpdateAttemptRefusesIdentityRevisionAndTransitionConflicts(t *testing.T) {
	dir, a := newAttempt(t)
	prepared := a.Latest()
	before := attemptFiles(t, dir)
	for _, stage := range []string{UpdateReconciled, UpdatePrepared, "installed", ""} {
		if _, err := a.Advance(prepared, stage, "unproved"); err == nil {
			t.Fatal("prepared interpreted as a completed switch", stage)
		}
	}
	for _, mutate := range []func(*UpdateAttemptReceipt){
		func(r *UpdateAttemptReceipt) { r.Binding.InstanceID += "-other" },
		func(r *UpdateAttemptReceipt) { r.Binding.AttemptID += "-other" },
		func(r *UpdateAttemptReceipt) { r.Binding.CurrentManifest += "-other" },
		func(r *UpdateAttemptReceipt) { r.Binding.CandidateManifest += "-other" },
		func(r *UpdateAttemptReceipt) { r.Revision++ },
		func(r *UpdateAttemptReceipt) { r.Evidence = "different" },
	} {
		wrong := prepared
		mutate(&wrong)
		if _, err := a.Advance(wrong, UpdateSwitchStarted, "start"); err == nil {
			t.Fatal("conflicting predecessor admitted", wrong)
		}
	}
	if !reflect.DeepEqual(before, attemptFiles(t, dir)) {
		t.Fatal("refusal changed evidence")
	}
	started := advanceAttempt(t, a, prepared, UpdateSwitchStarted, "start")
	if _, err := a.Advance(prepared, UpdateSwitchStarted, "different evidence"); err == nil {
		t.Fatal("stale conflicting revision admitted")
	}
	if _, err := a.Advance(prepared, UpdateFailed, "different outcome"); err == nil {
		t.Fatal("stale competing transition admitted")
	}
	a.Close()
	for _, checkpoint := range []UpdateAttemptReceipt{{}, prepared} {
		if reopened, err := OpenUpdateAttempt(dir, attemptBinding(), confirmedAttempt(checkpoint), testReserveAttempt); err == nil {
			reopened.Close()
			t.Fatal("missing/stale checkpoint admitted")
		}
		if history, err := InspectUpdateAttempt(dir, attemptBinding(), confirmedAttempt(checkpoint)); !errors.Is(err, ErrUpdateAttemptUncertain) || len(history) != 2 {
			t.Fatal("unacknowledged tail not exposed", history, err)
		}
	}
	wrong := attemptBinding()
	wrong.CandidateManifest += "-other"
	if reopened, err := OpenUpdateAttempt(dir, wrong, confirmedAttempt(started), testReserveAttempt); err == nil {
		reopened.Close()
		t.Fatal("reopened a different identity")
	}
}

func attemptFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = string(data)
	}
	return files
}

func TestUpdateAttemptMissingCorruptOrUnknownHistoryRefusesWithoutReset(t *testing.T) {
	for _, damage := range []string{"missing-first", "missing-middle", "missing-tail", "missing-seal", "corrupt", "duplicate-key", "oversized", "too-many-entries", "link"} {
		t.Run(damage, func(t *testing.T) {
			dir, a := newAttempt(t)
			prepared := a.Latest()
			started := advanceAttempt(t, a, prepared, UpdateSwitchStarted, "start")
			final := advanceAttempt(t, a, started, UpdateFailed, "failure retained")
			a.Close()
			write := func(name string, data []byte) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			switch damage {
			case "missing-first", "missing-middle", "missing-tail":
				i := map[string]int{"missing-first": 1, "missing-middle": 2, "missing-tail": 3}[damage]
				for _, suffix := range []string{"json", "seal"} {
					if err := os.Remove(filepath.Join(dir, fmt.Sprintf("receipt-%d.%s", i, suffix))); err != nil {
						t.Fatal(err)
					}
				}
			case "missing-seal":
				if err := os.Remove(filepath.Join(dir, "receipt-2.seal")); err != nil {
					t.Fatal(err)
				}
			case "corrupt":
				write("receipt-2.json", []byte("partial"))
			case "duplicate-key":
				data := updateAttemptJSON(started)
				write("receipt-2.json", bytes.Replace(data, []byte(`"revision":2`), []byte(`"revision":1,"revision":2`), 1))
			case "oversized":
				write("receipt-2.json", bytes.Repeat([]byte(" "), updateAttemptLimit+1))
			case "too-many-entries":
				write("only-copy", []byte("untracked work"))
			case "link":
				if err := os.Remove(filepath.Join(dir, "receipt-2.json")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("receipt-1.json", filepath.Join(dir, "receipt-2.json")); err != nil {
					t.Fatal(err)
				}
			}
			before := attemptFiles(t, dir)
			if reopened, err := OpenUpdateAttempt(dir, attemptBinding(), confirmedAttempt(final), testReserveAttempt); err == nil {
				reopened.Close()
				t.Fatal("damaged history accepted")
			}
			if _, err := InspectUpdateAttempt(dir, attemptBinding(), confirmedAttempt(final)); err == nil {
				t.Fatal("recovery synthesized certainty")
			}
			if retry, err := CreateUpdateAttempt(dir, attemptBinding(), "retry", testReserveAttempt); err == nil {
				retry.Close()
				t.Fatal("existing evidence reset")
			}
			if !reflect.DeepEqual(before, attemptFiles(t, dir)) {
				t.Fatal("refusal changed existing evidence")
			}
		})
	}
}

func TestUpdateAttemptReplacedLockRefusesOriginalHandle(t *testing.T) {
	dir, a := newAttempt(t)
	prepared := a.Latest()
	// Keep the old lease open but unlinked, so the replacement adds no entry
	// and a second handle can lock a different inode in the same directory.
	lock := filepath.Join(dir, "attempt.lock")
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	before := attemptFiles(t, dir)
	if len(before) != 4 {
		t.Fatalf("lock replacement must stay below the inventory limit: %d entries", len(before))
	}
	other, err := OpenUpdateAttempt(dir, attemptBinding(), confirmedAttempt(prepared), testReserveAttempt)
	if err != nil {
		t.Fatal("replacement lock should admit a second handle", err)
	}
	defer other.Close()
	if _, err := a.Advance(prepared, UpdateSwitchStarted, "start"); !errors.Is(err, ErrUpdateAttemptUncertain) {
		t.Fatal("original handle accepted a replaced lock", err)
	}
	if a.Latest() != prepared || !reflect.DeepEqual(before, attemptFiles(t, dir)) {
		t.Fatal("replaced-lock refusal changed acknowledged evidence")
	}
}

func TestUpdateAttemptUnknownFileBelowInventoryLimit(t *testing.T) {
	dir, a := newAttempt(t)
	prepared := a.Latest()
	a.Close()
	if err := os.WriteFile(filepath.Join(dir, "only-copy"), []byte("untracked work"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := attemptFiles(t, dir)
	if len(before) != 5 {
		t.Fatalf("unknown-file fixture must stay below the inventory limit: %d entries", len(before))
	}
	if reopened, err := OpenUpdateAttempt(dir, attemptBinding(), confirmedAttempt(prepared), testReserveAttempt); err == nil {
		reopened.Close()
		t.Fatal("unknown file accepted below the inventory limit")
	}
	if _, err := InspectUpdateAttempt(dir, attemptBinding(), confirmedAttempt(prepared)); !errors.Is(err, ErrUpdateAttemptUncertain) {
		t.Fatal("inspection accepted an unknown file", err)
	}
	if !reflect.DeepEqual(before, attemptFiles(t, dir)) {
		t.Fatal("unknown-file refusal changed evidence")
	}
}

func TestUpdateAttemptAdvanceRefusesLostAcknowledgedHistory(t *testing.T) {
	dir, a := newAttempt(t)
	prepared := a.Latest()
	started := advanceAttempt(t, a, prepared, UpdateSwitchStarted, "start")
	for _, suffix := range []string{"json", "seal"} {
		if err := os.Remove(filepath.Join(dir, "receipt-2."+suffix)); err != nil {
			t.Fatal(err)
		}
	}
	before := attemptFiles(t, dir)
	if _, err := a.Advance(prepared, UpdateFailed, "different outcome"); !errors.Is(err, ErrUpdateAttemptUncertain) {
		t.Fatal("lost acknowledged history admitted a competing receipt", err)
	}
	if a.Latest() != started || !reflect.DeepEqual(before, attemptFiles(t, dir)) {
		t.Fatal("lost-history refusal changed acknowledged evidence")
	}
}

func TestUpdateAttemptFailurePoisonsHandleBeforeAnyWrite(t *testing.T) {
	for _, failure := range []string{"reservation", "persistence"} {
		t.Run(failure, func(t *testing.T) {
			dir, a := newAttempt(t)
			prepared := a.Latest()
			before := attemptFiles(t, dir)
			reservations := 0
			a.reserve = func(previous, next UpdateAttemptReceipt) error {
				reservations++
				if failure == "reservation" && reservations == 1 {
					return errors.New("reservation result uncertain")
				}
				return nil
			}
			if failure == "persistence" {
				a.fault = func(step string) error {
					if step == "receipt-2.json:create" {
						return errors.New("persistence failed before file creation")
					}
					return nil
				}
			}
			if _, err := a.Advance(prepared, UpdateSwitchStarted, "start"); !errors.Is(err, ErrUpdateAttemptUncertain) {
				t.Fatal("failure did not report uncertainty", err)
			}
			if !reflect.DeepEqual(before, attemptFiles(t, dir)) {
				t.Fatal("failure fixture must leave the on-disk history unchanged")
			}
			a.fault = nil
			if _, err := a.Advance(prepared, UpdateSwitchStarted, "start"); !errors.Is(err, ErrUpdateAttemptUncertain) {
				t.Fatal("uncertain handle accepted retry after a transient failure", err)
			}
			if reservations != 1 || a.Latest() != prepared || !reflect.DeepEqual(before, attemptFiles(t, dir)) {
				t.Fatal("uncertain retry reserved or changed evidence")
			}
		})
	}
}

func TestUpdateAttemptFaultsRetainUncertaintyAndLeaveInstanceUntouched(t *testing.T) {
	// Actual launcher intent/selection plus inert instance bytes outside the
	// separately supplied attempt directory. No executable or database is opened
	// by the receipt helper, even at failed persistence boundaries.
	instance := rootFixture(t)
	s, err := Open(context.Background(), instance)
	if err != nil {
		t.Fatal(err)
	}
	selected := stagedFixture(t, s, "1.0.0")
	selected.Intent = Stopped
	if err := s.Register(context.Background(), selected); err != nil {
		t.Fatal(err)
	}
	s.Close()
	for _, name := range []string{"hataori.db", "host-binary", "hook-binary"} {
		if err := os.WriteFile(filepath.Join(instance, name), []byte(name+" unchanged"), 0o600); err != nil {
			t.Fatal(err)
		}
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
	before := snapshot()
	for _, name := range []string{"receipt-2.json", "receipt-2.seal"} {
		for _, point := range []string{"write", "file-sync", "dir-sync"} {
			t.Run(name+":"+point, func(t *testing.T) {
				dir, a := newAttempt(t)
				prepared := a.Latest()
				a.fault = func(step string) error {
					if step == name+":"+point {
						return errors.New("injected persistence failure")
					}
					return nil
				}
				if _, err := a.Advance(prepared, UpdateSwitchStarted, "start"); !errors.Is(err, ErrUpdateAttemptUncertain) {
					t.Fatal("fault did not refuse", err)
				}
				a.fault = nil
				files := attemptFiles(t, dir)
				if _, err := a.Advance(prepared, UpdateSwitchStarted, "start"); !errors.Is(err, ErrUpdateAttemptUncertain) {
					t.Fatal("uncertain handle mutated again", err)
				}
				a.Close()
				if reopened, err := OpenUpdateAttempt(dir, attemptBinding(), confirmedAttempt(prepared), testReserveAttempt); err == nil {
					reopened.Close()
					t.Fatal("unacknowledged persistence accepted")
				}
				if history, err := InspectUpdateAttempt(dir, attemptBinding(), confirmedAttempt(prepared)); !errors.Is(err, ErrUpdateAttemptUncertain) || len(history) < 1 || history[0] != prepared {
					t.Fatal("recovery lost prepared evidence or hid uncertainty", history, err)
				}
				if !reflect.DeepEqual(files, attemptFiles(t, dir)) || !reflect.DeepEqual(before, snapshot()) {
					t.Fatal("fault/reset changed history or instance bytes")
				}
			})
		}
	}
	s, err = Open(context.Background(), instance)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	selection, err := s.Read(context.Background())
	if err != nil || selection != selected {
		t.Fatal("receipt failure changed stopped selection", selection, err)
	}
}

func TestUpdateAttemptInterruptedInitializationAndLease(t *testing.T) {
	for _, name := range []string{"binding.json", "receipt-1.json", "receipt-1.seal"} {
		for _, point := range []string{"write", "file-sync", "dir-sync"} {
			t.Run(name+":"+point, func(t *testing.T) {
				dir := rootFixture(t)
				_, err := createUpdateAttempt(dir, attemptBinding(), "prepare", testReserveAttempt, func(step string) error {
					if step == name+":"+point {
						return errors.New("interrupted initialization")
					}
					return nil
				})
				if err == nil {
					t.Fatal("initialization failure ignored")
				}
				before := attemptFiles(t, dir)
				if retry, err := CreateUpdateAttempt(dir, attemptBinding(), "prepare", testReserveAttempt); err == nil {
					retry.Close()
					t.Fatal("interrupted initialization reset")
				}
				if _, err := InspectUpdateAttempt(dir, attemptBinding(), UpdateAttemptCheckpoint{}); !errors.Is(err, ErrUpdateAttemptUncertain) {
					t.Fatal("interrupted initialization was certain", err)
				}
				if !reflect.DeepEqual(before, attemptFiles(t, dir)) {
					t.Fatal("initialization retry changed evidence")
				}
			})
		}
	}
	dir, a := newAttempt(t)
	if other, err := OpenUpdateAttempt(dir, attemptBinding(), confirmedAttempt(a.Latest()), testReserveAttempt); err == nil {
		other.Close()
		t.Fatal("concurrent owner admitted")
	}
	if _, err := InspectUpdateAttempt(dir, attemptBinding(), confirmedAttempt(a.Latest())); err == nil {
		t.Fatal("read inspected an in-progress writer")
	}
}

func TestUpdateAttemptRequiresSuccessfulFileAndDirectoryDurability(t *testing.T) {
	for _, target := range []string{"receipt-2.json", ".", "receipt-2.seal"} {
		t.Run(target, func(t *testing.T) {
			dir, a := newAttempt(t)
			prepared := a.Latest()
			calls := 0
			a.fileSync = func(file *os.File) error {
				calls++
				if filepath.Base(file.Name()) == target {
					return errors.New("durability unavailable")
				}
				return file.Sync()
			}
			if _, err := a.Advance(prepared, UpdateSwitchStarted, "start"); !errors.Is(err, ErrUpdateAttemptUncertain) {
				t.Fatal("successful durability was not required", calls, err)
			}
			if calls == 0 || a.Latest() != prepared {
				t.Fatal("failed durability acknowledged new evidence", calls, a.Latest())
			}
			a.Close()
			if reopened, err := OpenUpdateAttempt(dir, attemptBinding(), confirmedAttempt(prepared), testReserveAttempt); err == nil {
				reopened.Close()
				t.Fatal("failed durability tail was adopted")
			}
		})
	}
}

func TestUpdateAttemptIndependentPendingSurvivesLostUnacknowledgedTail(t *testing.T) {
	for _, point := range []string{"create", "write", "file-sync", "dir-sync"} {
		t.Run(point, func(t *testing.T) {
			// Normalized independently durable caller facts, deliberately kept
			// outside the journal while simulating lost unacknowledged entries.
			checkpoint := UpdateAttemptCheckpoint{}
			var pending UpdateAttemptReceipt
			reserve := func(previous, next UpdateAttemptReceipt) error {
				if checkpoint.Pending || checkpoint.Confirmed != previous {
					return errors.New("checkpoint reservation conflict")
				}
				checkpoint.Pending = true
				pending = next
				return nil
			}
			dir := rootFixture(t)
			a, err := CreateUpdateAttempt(dir, attemptBinding(), "prepare", reserve)
			if err != nil {
				t.Fatal(err)
			}
			prepared := a.Latest()
			if !checkpoint.Pending || pending != prepared {
				t.Fatal("creation wrote without an independent pending reservation")
			}
			checkpoint = confirmedAttempt(prepared) // caller acknowledges success
			a.fault = func(step string) error {
				if step == "receipt-2.json:"+point {
					if !checkpoint.Pending || pending.Previous != updateAttemptDigest(prepared) {
						t.Fatal("write preceded independent durable reservation")
					}
					return errors.New("lost unacknowledged transition")
				}
				return nil
			}
			if _, err := a.Advance(prepared, UpdateSwitchStarted, "start"); !errors.Is(err, ErrUpdateAttemptUncertain) {
				t.Fatal(err)
			}
			a.Close()
			// Model power loss of the new, unacknowledged directory entries.
			for _, suffix := range []string{"json", "seal"} {
				if err := os.Remove(filepath.Join(dir, "receipt-2."+suffix)); err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
			}
			before := attemptFiles(t, dir)
			if !checkpoint.Pending {
				t.Fatal("failed write cleared independent pending evidence")
			}
			if reopened, err := OpenUpdateAttempt(dir, attemptBinding(), checkpoint, reserve); err == nil {
				reopened.Close()
				t.Fatal("lost tail bypassed pending reservation")
			}
			if history, err := InspectUpdateAttempt(dir, attemptBinding(), checkpoint); !errors.Is(err, ErrUpdateAttemptUncertain) || len(history) != 1 || history[0] != prepared {
				t.Fatal("lost-tail recovery hid uncertainty", history, err)
			}
			if !reflect.DeepEqual(before, attemptFiles(t, dir)) {
				t.Fatal("uncertain restart changed history")
			}
		})
	}
}

func TestUpdateAttemptRequiresReservationBeforeMutation(t *testing.T) {
	dir, a := newAttempt(t)
	prepared := a.Latest()
	before := attemptFiles(t, dir)
	a.reserve = func(previous, next UpdateAttemptReceipt) error { return errors.New("durable pending unavailable") }
	if _, err := a.Advance(prepared, UpdateSwitchStarted, "start"); !errors.Is(err, ErrUpdateAttemptUncertain) {
		t.Fatal("reservation failure admitted mutation", err)
	}
	if !reflect.DeepEqual(before, attemptFiles(t, dir)) {
		t.Fatal("failed reservation wrote history")
	}
	fresh := rootFixture(t)
	if created, err := CreateUpdateAttempt(fresh, attemptBinding(), "prepare", a.reserve); err == nil {
		created.Close()
		t.Fatal("creation bypassed reservation failure")
	}
	if len(attemptFiles(t, fresh)) != 0 {
		t.Fatal("creation wrote before independent pending reservation")
	}
}

func TestUpdateAttemptRejectsImplicitDirectoryAndMissingReservation(t *testing.T) {
	// t.Chdir points at an empty 0700 directory to prove an empty path does not
	// silently become the current working directory.
	dir := rootFixture(t)
	t.Chdir(dir)
	if a, err := CreateUpdateAttempt("", attemptBinding(), "prepare", testReserveAttempt); err == nil {
		a.Close()
		t.Fatal("empty path selected the current directory")
	}
	if a, err := CreateUpdateAttempt(dir, attemptBinding(), "prepare", nil); err == nil {
		a.Close()
		t.Fatal("missing reservation contract admitted creation")
	}
	if len(attemptFiles(t, dir)) != 0 {
		t.Fatal("invalid creation changed the current directory")
	}
	if a, err := OpenUpdateAttempt("", attemptBinding(), UpdateAttemptCheckpoint{}, testReserveAttempt); err == nil {
		a.Close()
		t.Fatal("empty open path selected the current directory")
	}
	if _, err := InspectUpdateAttempt("", attemptBinding(), UpdateAttemptCheckpoint{}); err == nil {
		t.Fatal("empty inspect path selected the current directory")
	}
}

func TestUpdateAttemptLostInitializationStillRequiresPendingResolution(t *testing.T) {
	dir := rootFixture(t)
	pending := false
	reserve := func(previous, next UpdateAttemptReceipt) error {
		if pending {
			return errors.New("initialization pending")
		}
		pending = true
		return nil
	}
	_, err := createUpdateAttempt(dir, attemptBinding(), "prepare", reserve, func(step string) error {
		if step == "receipt-1.json:dir-sync" {
			return errors.New("initialization entry lost")
		}
		return nil
	})
	if err == nil || !pending {
		t.Fatal("interrupted creation had no independent reservation", err)
	}
	for _, name := range []string{"attempt.lock", "binding.json", "receipt-1.json"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := InspectUpdateAttempt(dir, attemptBinding(), UpdateAttemptCheckpoint{Pending: true}); !errors.Is(err, ErrUpdateAttemptUncertain) {
		t.Fatal("lost pending initialization did not report uncertainty", err)
	}
	if a, err := CreateUpdateAttempt(dir, attemptBinding(), "prepare", reserve); err == nil {
		a.Close()
		t.Fatal("lost initialization was silently retried")
	}
	if len(attemptFiles(t, dir)) != 0 {
		t.Fatal("refused initialization retry changed evidence")
	}
}

func TestUpdateAttemptOldReplayCannotAcknowledgeAnotherReservation(t *testing.T) {
	checkpoint := UpdateAttemptCheckpoint{}
	var reserved UpdateAttemptReceipt
	reserve := func(previous, next UpdateAttemptReceipt) error {
		if checkpoint.Pending || checkpoint.Confirmed != previous {
			return errors.New("reservation conflict")
		}
		checkpoint.Pending = true
		reserved = next
		return nil
	}
	// Model the caller's required exact-next CAS. It is not an implementation
	// of the integration's independent durable checkpoint store.
	acknowledge := func(receipt UpdateAttemptReceipt) error {
		if !checkpoint.Pending || receipt != reserved {
			return errors.New("acknowledgment does not match reserved next")
		}
		checkpoint = confirmedAttempt(receipt)
		reserved = UpdateAttemptReceipt{}
		return nil
	}
	dir := rootFixture(t)
	a, err := CreateUpdateAttempt(dir, attemptBinding(), "prepare", reserve)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	prepared := a.Latest()
	if err := acknowledge(prepared); err != nil {
		t.Fatal(err)
	}
	started := advanceAttempt(t, a, prepared, UpdateSwitchStarted, "start")
	if err := acknowledge(started); err != nil {
		t.Fatal(err)
	}
	final := advanceAttempt(t, a, started, UpdateReconciled, "reconciled evidence")
	replay := advanceAttempt(t, a, prepared, UpdateSwitchStarted, "start")
	if err := acknowledge(replay); err == nil || !checkpoint.Pending || reserved != final {
		t.Fatal("old replay cleared a different pending reservation", err)
	}
	a.Close()
	if reopened, err := OpenUpdateAttempt(dir, attemptBinding(), checkpoint, reserve); err == nil {
		reopened.Close()
		t.Fatal("unacknowledged final outcome admitted restart")
	}
	if err := acknowledge(final); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenUpdateAttempt(dir, attemptBinding(), checkpoint, reserve)
	if err != nil {
		t.Fatal(err)
	}
	reopened.Close()
}
