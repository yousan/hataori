package desktopstate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// This is a fixture-owned caller store, independent of the actual journal.
// Its reservation survives closing every journal handle. It is not a production
// coordinator or evidence that a real instance is authorized or compatible.
type attemptSelectionCheckpoint struct {
	Checkpoint UpdateAttemptCheckpoint
	Reserved   UpdateAttemptReceipt
}

func writeAttemptSelectionFile(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	file, err := os.OpenFile(path+".next", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	err = errors.Join(err, file.Close())
	if err != nil {
		return err
	}
	if err := os.Rename(path+".next", path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

func readAttemptSelectionFile[T any](t *testing.T, path string) T {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var value T
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	return value
}

// Only a simulated selection commit is exposed: no lifecycle, rollback,
// executable, process or instance database is available to these callbacks.
type attemptSelectionFixture struct {
	t                   *testing.T
	journal, checkpoint string
	selection           string
	binding             UpdateAttemptBinding
	expected            UpdateSelectionSnapshot
	candidate           UpdateSelectionCandidate
	guard               UpdateSelectionGuard
	inside              bool
	commits             int
	commitErr           error
	apply               bool
}

func newAttemptSelectionFixture(t *testing.T) *attemptSelectionFixture {
	t.Helper()
	caller := rootFixture(t)
	f := &attemptSelectionFixture{
		t: t, journal: rootFixture(t), checkpoint: filepath.Join(caller, "checkpoint.json"),
		selection: filepath.Join(caller, "selection.json"),
		binding:   UpdateAttemptBinding{InstanceID: "instance-a", AttemptID: "attempt-a", CurrentManifest: "release-v1", CandidateManifest: "release-v2"},
		expected:  UpdateSelectionSnapshot{Instance: "instance-a", Revision: "revision-1", Selection: Selection{Intent: Stopped, Version: "v1", Binary: "/versions/v1/hataori", Revision: "integration-1"}},
		candidate: UpdateSelectionCandidate{Identity: "release-v2", Version: "v2", Binary: "/versions/v2/hataori"},
		apply:     true,
	}
	f.write(f.checkpoint, attemptSelectionCheckpoint{})
	f.write(f.selection, f.expected)
	f.guard = UpdateSelectionGuard{
		Serialize: func(_ context.Context, action func() error) error {
			if f.inside {
				t.Fatal("nested fixture boundary")
			}
			f.inside = true
			defer func() { f.inside = false }()
			return action()
		},
		Read: func(context.Context) (UpdateSelectionSnapshot, error) {
			if !f.inside {
				t.Fatal("selection read outside fixture boundary")
			}
			return readAttemptSelectionFile[UpdateSelectionSnapshot](t, f.selection), nil
		},
		Verify: func(_ context.Context, s UpdateSelectionSnapshot, c UpdateSelectionCandidate) (UpdateSelectionProof, error) {
			if !f.inside || s != f.expected || c != f.candidate {
				t.Fatal("verification lost exact selection binding")
			}
			return UpdateSelectionProof{Snapshot: s, Candidate: c, Verified: true, Database: true, Hosts: true}, nil
		},
		Commit: func(_ context.Context, s UpdateSelectionSnapshot, c UpdateSelectionCandidate, next Selection) error {
			f.commits++
			stored := f.loadCheckpoint()
			started := stored.Checkpoint.Confirmed
			if !f.inside || s != readAttemptSelectionFile[UpdateSelectionSnapshot](t, f.selection) || c != f.candidate ||
				started.Binding != f.binding || started.Stage != UpdateSwitchStarted || started.Revision != 2 ||
				stored.Checkpoint.Pending || stored.Reserved != started {
				t.Fatal("commit preceded durable switch-started reservation/checkpoint")
			}
			// Reopen the real journal before the simulated selection mutation.
			history, err := InspectUpdateAttempt(f.journal, f.binding, stored.Checkpoint)
			if err != nil || len(history) != 2 || history[0].Stage != UpdatePrepared || history[1] != started {
				t.Fatalf("commit preceded durable prepared/switch-started evidence: %+v, %v", history, err)
			}
			if f.apply {
				f.write(f.selection, UpdateSelectionSnapshot{Instance: s.Instance, Revision: "revision-2", Selection: next})
			}
			return f.commitErr
		},
	}
	return f
}

func (f *attemptSelectionFixture) write(path string, value any) {
	f.t.Helper()
	if err := writeAttemptSelectionFile(path, value); err != nil {
		f.t.Fatal(err)
	}
}

func (f *attemptSelectionFixture) loadCheckpoint() attemptSelectionCheckpoint {
	return readAttemptSelectionFile[attemptSelectionCheckpoint](f.t, f.checkpoint)
}

func (f *attemptSelectionFixture) reserve(previous, next UpdateAttemptReceipt) error {
	s := f.loadCheckpoint()
	if s.Checkpoint.Pending || s.Checkpoint.Confirmed != previous {
		return errors.New("fixture reservation CAS refused")
	}
	s.Checkpoint.Pending, s.Reserved = true, next
	return writeAttemptSelectionFile(f.checkpoint, s)
}

func (f *attemptSelectionFixture) acknowledge(receipt UpdateAttemptReceipt) {
	f.t.Helper()
	s := f.loadCheckpoint()
	if !s.Checkpoint.Pending || s.Reserved != receipt {
		f.t.Fatal("receipt lacks exact durable reservation")
	}
	s.Checkpoint = UpdateAttemptCheckpoint{Confirmed: receipt}
	f.write(f.checkpoint, s)
}

func (f *attemptSelectionFixture) create() (*UpdateAttempt, UpdateAttemptReceipt) {
	f.t.Helper()
	a, err := CreateUpdateAttempt(f.journal, f.binding, "verified candidate prepared; selection unchanged", f.reserve)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { a.Close() })
	prepared := a.Latest()
	f.acknowledge(prepared)
	return a, prepared
}

func (f *attemptSelectionFixture) advance(a *UpdateAttempt, previous UpdateAttemptReceipt, stage string) UpdateAttemptReceipt {
	f.t.Helper()
	next, err := a.Advance(previous, stage, "fixture caller evidence: "+stage)
	if err != nil {
		f.t.Fatal(err)
	}
	f.acknowledge(next)
	return next
}

func (f *attemptSelectionFixture) reopen(want []UpdateAttemptReceipt, uncertain bool) {
	f.t.Helper()
	// Reconstruct caller state from disk, never from the inspected journal tail.
	checkpoint := f.loadCheckpoint().Checkpoint
	before := attemptFiles(f.t, f.journal)
	calls := f.commits
	history, err := InspectUpdateAttempt(f.journal, f.binding, checkpoint)
	if !reflect.DeepEqual(history, want) || (uncertain && !errors.Is(err, ErrUpdateAttemptUncertain)) || (!uncertain && err != nil) {
		f.t.Fatalf("reopen lost exact evidence/uncertainty: %+v, %v; want %+v, uncertain %v", history, err, want, uncertain)
	}
	a, err := OpenUpdateAttempt(f.journal, f.binding, checkpoint, f.reserve)
	if a != nil {
		defer a.Close()
	}
	if uncertain {
		if !errors.Is(err, ErrUpdateAttemptUncertain) || a != nil {
			f.t.Fatalf("uncertain journal reopened for mutation: %v", err)
		}
	} else if err != nil || a.Latest() != want[len(want)-1] {
		f.t.Fatalf("reopen changed acknowledged receipt: %v", err)
	}
	if f.commits != calls || !reflect.DeepEqual(before, attemptFiles(f.t, f.journal)) {
		f.t.Fatal("recovery repeated selection or changed journal evidence")
	}
}

func TestUpdateAttemptSelectionDurableStoppedReopen(t *testing.T) {
	f := newAttemptSelectionFixture(t)
	a, prepared := f.create()
	started := f.advance(a, prepared, UpdateSwitchStarted)
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	f.reopen([]UpdateAttemptReceipt{prepared, started}, false)
	if err := f.guard.Select(context.Background(), f.expected, f.candidate); err != nil {
		t.Fatal(err)
	}
	a, err := OpenUpdateAttempt(f.journal, f.binding, f.loadCheckpoint().Checkpoint, f.reserve)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	final := f.advance(a, started, UpdateReconciled)
	a.Close()
	f.reopen([]UpdateAttemptReceipt{prepared, started, final}, false)
	selected := readAttemptSelectionFile[UpdateSelectionSnapshot](t, f.selection)
	want := f.expected.Selection
	want.Version, want.Binary = f.candidate.Version, f.candidate.Binary
	if f.commits != 1 || selected.Instance != f.binding.InstanceID || selected.Revision != "revision-2" || selected.Selection != want {
		t.Fatalf("persistent stopped intent or exact selection lost: %+v, commits %d", selected, f.commits)
	}
}

func TestUpdateAttemptSelectionRefusesChangedAuthority(t *testing.T) {
	for _, change := range []string{"revision", "intent", "hosts", "database"} {
		t.Run(change, func(t *testing.T) {
			f := newAttemptSelectionFixture(t)
			a, prepared := f.create()
			started := f.advance(a, prepared, UpdateSwitchStarted)
			a.Close()
			if change == "revision" || change == "intent" {
				current := f.expected
				if change == "revision" {
					current.Revision = "revision-2"
				} else {
					current.Selection.Intent = Running
				}
				f.write(f.selection, current)
			} else {
				verify := f.guard.Verify
				f.guard.Verify = func(ctx context.Context, s UpdateSelectionSnapshot, c UpdateSelectionCandidate) (UpdateSelectionProof, error) {
					proof, err := verify(ctx, s, c)
					if change == "hosts" {
						proof.Hosts = false
					} else {
						proof.Database = false
					}
					return proof, err
				}
			}
			before := readAttemptSelectionFile[UpdateSelectionSnapshot](t, f.selection)
			if err := f.guard.Select(context.Background(), f.expected, f.candidate); !errors.Is(err, ErrUpdateSelectionRefused) || f.commits != 0 {
				t.Fatalf("changed authority reached commit: %v, calls %d", err, f.commits)
			}
			f.reopen([]UpdateAttemptReceipt{prepared, started}, false)
			if got := readAttemptSelectionFile[UpdateSelectionSnapshot](t, f.selection); got != before {
				t.Fatalf("refusal mutated durable selection: %+v", got)
			}
		})
	}
}

func TestUpdateAttemptSelectionUnknownCommitRemainsUnreconciled(t *testing.T) {
	for _, applied := range []bool{false, true} {
		t.Run(fmt.Sprintf("candidate-selected=%v", applied), func(t *testing.T) {
			f := newAttemptSelectionFixture(t)
			a, prepared := f.create()
			started := f.advance(a, prepared, UpdateSwitchStarted)
			a.Close()
			f.apply, f.commitErr = applied, errors.New("simulated unknown commit result")
			if err := f.guard.Select(context.Background(), f.expected, f.candidate); !errors.Is(err, f.commitErr) || f.commits != 1 {
				t.Fatalf("unknown result lost or retried: %v, calls %d", err, f.commits)
			}
			for range 2 {
				// A confirmed switch-started receipt can be reopened, but is not
				// reconciliation evidence. Matching candidate bytes add none.
				f.reopen([]UpdateAttemptReceipt{prepared, started}, false)
			}
			selected := readAttemptSelectionFile[UpdateSelectionSnapshot](t, f.selection)
			want := f.expected.Selection
			if applied {
				want.Version, want.Binary = f.candidate.Version, f.candidate.Binary
			}
			if f.commits != 1 || selected.Selection != want || f.loadCheckpoint().Checkpoint.Confirmed != started {
				t.Fatalf("recovery inferred reconciliation or repeated selection: %+v, calls %d", selected, f.commits)
			}
		})
	}
}

func TestUpdateAttemptSelectionPersistenceFailureRetainsUncertainty(t *testing.T) {
	for _, stage := range []string{UpdateSwitchStarted, UpdateReconciled} {
		for _, point := range []string{"create", "dir-sync"} {
			t.Run(stage+"/"+point, func(t *testing.T) {
				f := newAttemptSelectionFixture(t)
				a, prepared := f.create()
				previous := prepared
				history := []UpdateAttemptReceipt{prepared}
				wantCommits := 0
				if stage == UpdateReconciled {
					previous = f.advance(a, prepared, UpdateSwitchStarted)
					history = append(history, previous)
					a.Close()
					if err := f.guard.Select(context.Background(), f.expected, f.candidate); err != nil {
						t.Fatal(err)
					}
					var err error
					a, err = OpenUpdateAttempt(f.journal, f.binding, f.loadCheckpoint().Checkpoint, f.reserve)
					if err != nil {
						t.Fatal(err)
					}
					defer a.Close()
					wantCommits = 1
				}
				failure := fmt.Sprintf("receipt-%d.seal:%s", previous.Revision+1, point)
				a.fault = func(at string) error {
					if at == failure {
						return errors.New("injected journal persistence failure")
					}
					return nil
				}
				if _, err := a.Advance(previous, stage, "uncertain persistence"); !errors.Is(err, ErrUpdateAttemptUncertain) {
					t.Fatalf("journal failure reported success: %v", err)
				}
				pending := f.loadCheckpoint()
				if !pending.Checkpoint.Pending || pending.Checkpoint.Confirmed != previous || pending.Reserved.Stage != stage || pending.Reserved.Revision != previous.Revision+1 || pending.Reserved.Binding != f.binding {
					t.Fatalf("lost durable pending reservation: %+v", pending)
				}
				before := attemptFiles(t, f.journal)
				if _, err := a.Advance(previous, stage, "uncertain persistence"); !errors.Is(err, ErrUpdateAttemptUncertain) {
					t.Fatal("poisoned handle repeated uncertain write", err)
				}
				a.Close()
				if point == "dir-sync" {
					// Even a complete, readable unacknowledged tail is uncertain.
					history = append(history, pending.Reserved)
				}
				for range 2 {
					f.reopen(history, true)
				}
				if f.commits != wantCommits || !reflect.DeepEqual(before, attemptFiles(t, f.journal)) || f.loadCheckpoint() != pending {
					t.Fatal("uncertain recovery repeated selection or acknowledged the tail")
				}
				selected := readAttemptSelectionFile[UpdateSelectionSnapshot](t, f.selection)
				want := f.expected.Selection
				if stage == UpdateReconciled {
					want.Version, want.Binary = f.candidate.Version, f.candidate.Binary
				}
				if selected.Selection != want {
					t.Fatalf("persistence failure changed stopped intent/selection: %+v", selected)
				}
			})
		}
	}
}
