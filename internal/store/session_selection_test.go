package store

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

var selectionCtx = context.Background()

func selectionStore(t *testing.T) (*Store, func() *Store) {
	t.Helper()
	path := filepath.Join(newRoot(t), File)
	steps := append(append([]Migration(nil), migrations...), sessionSelectionMigration)
	openStore := func() *Store {
		s, err := open(selectionCtx, path, steps)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		return s
	}
	s := openStore()
	for _, query := range []string{
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'scope','selection','owner','idle',1,1)`,
		`INSERT INTO sessions(id,thread_id,agent,agent_session_id,state,created_at,updated_at) VALUES(1,1,'fake','native','idle',1,1)`,
	} {
		if _, err := s.DB.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	return s, openStore
}

func selectionValues() (SelectionChange, SelectionResolved, SelectionBoundary) {
	model, effort := "model-a", "high"
	return SelectionChange{Key: "request-a", Model: &model, Effort: &effort}, SelectionResolved{
		Binding: SelectionBinding{Session: 1, Thread: 1, Scope: "scope", Agent: "fake", Native: "native", Actor: "owner", Authority: "auth-1", Config: "config-1", Capability: "capture-1", Target: "local-platform-protocol-1"},
		Pair:    SelectionPair{Model: model, Effort: effort}, Source: "explicit-thread",
	}, SelectionBoundary{Known: true, Detached: true, Quiescent: true, Native: "native", Generation: "process-1"}
}

func selectionUpdate(t *testing.T, s *Store, fn func(*Tx) (SessionSelection, error)) SessionSelection {
	t.Helper()
	var got SessionSelection
	if err := s.Update(selectionCtx, func(tx *Tx) error { var err error; got, err = fn(tx); return err }); err != nil {
		t.Fatal(err)
	}
	return got
}

func selectionRequest(t *testing.T, s *Store) SessionSelection {
	t.Helper()
	c, r, b := selectionValues()
	return selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) { return tx.RequestSessionSelection(selectionCtx, c, r, b) })
}

// Most state tests discard dispatch tokens; the dedicated token test checks
// that only a committed applying transition can produce one.
func beginSelection(tx *Tx, ctx context.Context, session, expected int64, current SelectionResolved, boundary SelectionBoundary, attempt string) (SessionSelection, error) {
	s, _, err := tx.BeginSessionSelection(ctx, session, expected, current, boundary, attempt)
	return s, err
}

func selectionProof() SelectionEvidence {
	return SelectionEvidence{OriginGeneration: "process-1", Target: "local-platform-protocol-1", Attempt: "attempt-1", Actual: SelectionActual{Pair: SelectionPair{"model-a", "high"}, Native: "native", Generation: "process-2", Adapter: "fake", Capability: "capture-1", Target: "local-platform-protocol-1", Source: "native-readback", Evidence: "readback-1"}}
}

func TestSessionSelectionCrashBoundaries(t *testing.T) {
	s, reopen := selectionStore(t)
	change, resolved, boundary := selectionValues()
	pending := selectionRequest(t, s)
	if pending.Revision != 1 || !pending.BlocksInput() || pending.Actual != nil {
		t.Fatalf("not a pending-only receipt: %+v", pending)
	}
	s.Close()
	s = reopen()
	duplicate := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
		return tx.RequestSessionSelection(selectionCtx, change, resolved, boundary)
	})
	if !reflect.DeepEqual(pending, duplicate) {
		t.Fatal("retry changed receipt")
	}
	applying := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
		return beginSelection(tx, selectionCtx, 1, pending.Revision, resolved, boundary, "attempt-1")
	})
	if applying.Intent.State != "applying" || applying.Actual != nil {
		t.Fatal(applying)
	}
	s.Close()
	s = reopen()
	unknown := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) { return tx.RecoverSessionSelection(selectionCtx, 1) })
	if unknown.Intent.State != "unknown" || !unknown.BlocksInput() || unknown.Intent.Attempt != "attempt-1" {
		t.Fatal(unknown)
	}
	again := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) { return tx.RecoverSessionSelection(selectionCtx, 1) })
	if !reflect.DeepEqual(again, unknown) {
		t.Fatal("recovery is not idempotent")
	}
	err := s.Update(selectionCtx, func(tx *Tx) error {
		_, err := beginSelection(tx, selectionCtx, 1, unknown.Revision, resolved, boundary, "attempt-2")
		return err
	})
	if !errors.Is(err, ErrSelectionConflict) {
		t.Fatalf("replayed ambiguous native operation: %v", err)
	}
	err = s.Update(selectionCtx, func(tx *Tx) error { _, err := tx.CancelSessionSelection(selectionCtx, 1, unknown.Revision); return err })
	if !errors.Is(err, ErrSelectionConflict) {
		t.Fatalf("cancelled ambiguous application: %v", err)
	}
	applied := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
		return tx.FinishSessionSelection(selectionCtx, 1, unknown.Revision, resolved, selectionProof())
	})
	if applied.Intent.State != "applied" || applied.BlocksInput() || applied.Actual.Pair != resolved.Pair || applied.Actual.Revision != applied.Revision {
		t.Fatal(applied)
	}
	s.Close()
	s = reopen()
	read, err := ReadSessionSelection(selectionCtx, s.DB, 1)
	if err != nil || !reflect.DeepEqual(applied, read) {
		t.Fatalf("lost actual: %+v %v", read, err)
	}
	// Sleep/resume does not relabel the previous verified receipt.
	if _, err := s.DB.Exec(`UPDATE sessions SET state='asleep' WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	read, err = ReadSessionSelection(selectionCtx, s.DB, 1)
	if err != nil || !reflect.DeepEqual(applied, read) {
		t.Fatal("sleep rewrote history")
	}
	duplicate = selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
		return tx.RequestSessionSelection(selectionCtx, change, resolved, boundary)
	})
	if !reflect.DeepEqual(pending, duplicate) {
		t.Fatal("retry is not original committed receipt")
	}
	var count int
	if err := s.DB.QueryRow(`SELECT count(*) FROM session_selection_history`).Scan(&count); err != nil || count != 4 {
		t.Fatalf("history: %d %v", count, err)
	}
}

func TestSessionSelectionBoundaryRefusals(t *testing.T) {
	cases := []struct {
		name, sql string
		boundary  func(*SelectionBoundary)
	}{
		{name: "unknown", boundary: func(b *SelectionBoundary) { b.Known = false }},
		{name: "attached", boundary: func(b *SelectionBoundary) { b.Detached = false }},
		{name: "unavailable", boundary: func(b *SelectionBoundary) { b.Generation = "" }},
		{name: "unreported", boundary: func(b *SelectionBoundary) { b.Quiescent = false }},
		{name: "wrong native", boundary: func(b *SelectionBoundary) { b.Native = "different" }},
		{name: "running", sql: `UPDATE sessions SET state='running'`},
		{name: "waiting", sql: `UPDATE sessions SET state='waiting'`},
		{name: "starting", sql: `UPDATE sessions SET launch=1`},
		{name: "first input", sql: `UPDATE sessions SET first_input='{}'`},
		{name: "set aside", sql: `UPDATE sessions SET set_aside='conversation'`},
		{name: "turn", sql: `INSERT INTO turns(session_id,started_by,started_at) VALUES(1,'owner',1)`},
		{name: "background", sql: `INSERT INTO turns(session_id,started_by,started_at,ended_at,background) VALUES(1,'owner',1,2,1)`},
		{name: "async question", sql: `INSERT INTO requests(session_id,request,handle,state,opened_at) VALUES(1,'q','handle','open',1)`},
		{name: "pending input", sql: `INSERT INTO pending_inputs(session_id,request,data) VALUES(1,'','{}')`},
		{name: "pending answer", sql: `INSERT INTO pending_inputs(session_id,request,data) VALUES(1,'q','{}')`},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			s, _ := selectionStore(t)
			change, resolved, boundary := selectionValues()
			if test.sql != "" {
				if _, err := s.DB.Exec(test.sql); err != nil {
					t.Fatal(err)
				}
			}
			if test.boundary != nil {
				test.boundary(&boundary)
			}
			change.When = "refuse"
			err := s.Update(selectionCtx, func(tx *Tx) error {
				_, err := tx.RequestSessionSelection(selectionCtx, change, resolved, boundary)
				return err
			})
			if !errors.Is(err, ErrSelectionBusy) {
				t.Fatalf("refuse: %v", err)
			}
			for _, table := range []string{"session_selections", "session_selection_history", "session_selection_receipts"} {
				var count int
				if err := s.DB.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil || count != 0 {
					t.Fatalf("refusal wrote %s: %d %v", table, count, err)
				}
			}
			change.When = "idle"
			pending := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
				return tx.RequestSessionSelection(selectionCtx, change, resolved, boundary)
			})
			if !pending.BlocksInput() {
				t.Fatal("pending did not fence input")
			}
			err = s.Update(selectionCtx, func(tx *Tx) error {
				_, err := beginSelection(tx, selectionCtx, 1, pending.Revision, resolved, boundary, "attempt-1")
				return err
			})
			if !errors.Is(err, ErrSelectionBusy) {
				t.Fatalf("applied without idle: %v", err)
			}
		})
	}
}

func TestSessionSelectionBindingInvalidation(t *testing.T) {
	cases := []struct {
		name, sql string
		change    func(*SelectionResolved)
	}{
		{name: "revoked", change: func(r *SelectionResolved) { r.Binding = SelectionBinding{} }},
		{name: "owner", change: func(r *SelectionResolved) { r.Binding.Actor = "new-owner" }},
		{name: "authority revision", change: func(r *SelectionResolved) { r.Binding.Authority = "auth-2" }},
		{name: "config revision", change: func(r *SelectionResolved) { r.Binding.Config = "config-2" }},
		{name: "capability", change: func(r *SelectionResolved) { r.Binding.Capability = "capture-2" }},
		{name: "platform", change: func(r *SelectionResolved) { r.Binding.Target = "different-target" }},
		{name: "pair", change: func(r *SelectionResolved) { r.Pair.Effort = "low" }},
		{name: "closed", sql: `UPDATE sessions SET state='closed'`},
		{name: "removed", sql: `UPDATE threads SET state='removed'`},
		{name: "native replaced", sql: `UPDATE sessions SET agent_session_id='different'`},
		{name: "agent replaced", sql: `UPDATE sessions SET agent='different'`},
		{name: "new session", sql: `INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(2,1,'fake','idle',2,2)`},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			s, _ := selectionStore(t)
			pending := selectionRequest(t, s)
			_, current, b := selectionValues()
			if test.sql != "" {
				if _, err := s.DB.Exec(test.sql); err != nil {
					t.Fatal(err)
				}
			}
			if test.change != nil {
				test.change(&current)
			}
			invalid := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
				return beginSelection(tx, selectionCtx, 1, pending.Revision, current, b, "attempt-1")
			})
			if invalid.Intent.State != "invalidated" || invalid.BlocksInput() || invalid.Actual != nil {
				t.Fatal(invalid)
			}
			_, original, _ := selectionValues()
			err := s.Update(selectionCtx, func(tx *Tx) error {
				_, err := beginSelection(tx, selectionCtx, 1, invalid.Revision, original, b, "attempt-1")
				return err
			})
			if !errors.Is(err, ErrSelectionConflict) {
				t.Fatalf("old binding revived after return: %v", err)
			}
		})
	}
}

func TestSessionSelectionExactReadback(t *testing.T) {
	for _, field := range []string{"effort", "model", "native", "adapter", "capability", "generation", "source", "evidence"} {
		t.Run(field, func(t *testing.T) {
			s, _ := selectionStore(t)
			pending := selectionRequest(t, s)
			_, r, b := selectionValues()
			applying := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
				return beginSelection(tx, selectionCtx, 1, pending.Revision, r, b, "attempt-1")
			})
			proof := selectionProof()
			switch field {
			case "effort":
				proof.Actual.Pair.Effort = ""
			case "model":
				proof.Actual.Pair.Model = ""
			case "native":
				proof.Actual.Native = "other"
			case "adapter":
				proof.Actual.Adapter = "other"
			case "capability":
				proof.Actual.Capability = "other"
			case "generation":
				proof.Actual.Generation = ""
			case "source":
				proof.Actual.Source = ""
			case "evidence":
				proof.Actual.Evidence = ""
			}
			unknown := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
				return tx.FinishSessionSelection(selectionCtx, 1, applying.Revision, r, proof)
			})
			if unknown.Intent.State != "unknown" || unknown.Actual != nil || !unknown.BlocksInput() {
				t.Fatal(unknown)
			}
			var model, effort string
			if err := s.DB.QueryRow(`SELECT model,effort FROM sessions WHERE id=1`).Scan(&model, &effort); err != nil || model != "" || effort != "" {
				t.Fatal("intent relabelled sessions")
			}
		})
	}
}

func TestSessionSelectionCASCancelReplaceAndRollback(t *testing.T) {
	s, _ := selectionStore(t)
	change, r, b := selectionValues()
	pending := selectionRequest(t, s)
	// Same key, changed payload is never another write.
	changed := change
	model := "other"
	changed.Model = &model
	err := s.Update(selectionCtx, func(tx *Tx) error { _, err := tx.RequestSessionSelection(selectionCtx, changed, r, b); return err })
	if !errors.Is(err, ErrSelectionConflict) {
		t.Fatalf("duplicate changed payload: %v", err)
	}
	change.Key = "replace"
	change.Expected = pending.Revision
	err = s.Update(selectionCtx, func(tx *Tx) error { _, err := tx.RequestSessionSelection(selectionCtx, change, r, b); return err })
	if !errors.Is(err, ErrSelectionConflict) {
		t.Fatal("implicit replacement")
	}
	change.Replace = true
	replaced := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) { return tx.RequestSessionSelection(selectionCtx, change, r, b) })
	err = s.Update(selectionCtx, func(tx *Tx) error { _, err := tx.CancelSessionSelection(selectionCtx, 1, pending.Revision); return err })
	if !errors.Is(err, ErrSelectionConflict) {
		t.Fatal("stale cancellation")
	}
	cancelled := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
		return tx.CancelSessionSelection(selectionCtx, 1, replaced.Revision)
	})
	if cancelled.BlocksInput() {
		t.Fatal("cancel retained admission fence")
	}
	change.Key = "aba"
	change.Expected = 0
	err = s.Update(selectionCtx, func(tx *Tx) error { _, err := tx.RequestSessionSelection(selectionCtx, change, r, b); return err })
	if !errors.Is(err, ErrSelectionConflict) {
		t.Fatal("ABA revision accepted")
	}
	change.Expected = cancelled.Revision
	rollback := errors.New("rollback")
	err = s.Update(selectionCtx, func(tx *Tx) error {
		if _, err := tx.RequestSessionSelection(selectionCtx, change, r, b); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	read, err := ReadSessionSelection(selectionCtx, s.DB, 1)
	if err != nil || !reflect.DeepEqual(read, cancelled) {
		t.Fatal("rollback changed journal")
	}
}

func TestSessionSelectionConcurrentCAS(t *testing.T) {
	s, _ := selectionStore(t)
	change, r, b := selectionValues()
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, key := range []string{"one", "two"} {
		wg.Add(1)
		go func(key string) {
			defer wg.Done()
			c := change
			c.Key = key
			errs <- s.Update(selectionCtx, func(tx *Tx) error { _, err := tx.RequestSessionSelection(selectionCtx, c, r, b); return err })
		}(key)
	}
	wg.Wait()
	close(errs)
	success, conflicts := 0, 0
	for err := range errs {
		if err == nil {
			success++
		} else if errors.Is(err, ErrSelectionConflict) {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatalf("writers: %d success, %d conflicts", success, conflicts)
	}
}

func TestSessionSelectionOmittedAndClearedOverrides(t *testing.T) {
	s, _ := selectionStore(t)
	pending := selectionRequest(t, s)
	_, r, b := selectionValues()
	applying := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
		return beginSelection(tx, selectionCtx, 1, pending.Revision, r, b, "attempt-1")
	})
	applied := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
		return tx.FinishSessionSelection(selectionCtx, 1, applying.Revision, r, selectionProof())
	})
	empty := ""
	change := SelectionChange{Key: "clear-model", Expected: applied.Revision, Model: &empty}
	r.Pair.Model = "inherited-model"
	r.Source = "inherited-model-explicit-effort"
	next := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) { return tx.RequestSessionSelection(selectionCtx, change, r, b) })
	if next.Intent.Overrides.Model != "" || next.Intent.Overrides.Effort != "high" || !reflect.DeepEqual(next.Actual, applied.Actual) || next.Overrides != applied.Overrides {
		t.Fatal("clear/omission rewrote actual or lost explicit effort")
	}
}

func TestSessionSelectionReconcilesNoEffectWithCurrentAuthority(t *testing.T) {
	s, reopen := selectionStore(t)
	pending := selectionRequest(t, s)
	_, r, b := selectionValues()
	selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
		return beginSelection(tx, selectionCtx, 1, pending.Revision, r, b, "attempt-1")
	})
	r.Binding.Authority = "auth-2"
	r.Binding.Actor = "new-owner"
	r.Binding.Config = "config-2"
	unknown := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
		return tx.RecoverSessionSelection(selectionCtx, 1)
	})
	if unknown.Intent.State != "unknown" {
		t.Fatal(unknown)
	}
	proof := SelectionEvidence{OriginGeneration: "process-1", Target: "local-platform-protocol-1", Attempt: "attempt-1", NotApplied: true, Reason: "native operation refused before applying", NoEffectEvidence: "refusal-capture-1"}
	failed := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
		return tx.FinishSessionSelection(selectionCtx, 1, unknown.Revision, r, proof)
	})
	if failed.Intent.State != "failed" || failed.BlocksInput() || failed.Actual != nil || failed.Intent.OutcomeEvidence != proof.NoEffectEvidence || failed.Intent.ReconciledBy != r.Binding {
		t.Fatal(failed)
	}
	s.Close()
	s = reopen()
	read, err := ReadSessionSelection(selectionCtx, s.DB, 1)
	if err != nil || !reflect.DeepEqual(failed, read) {
		t.Fatalf("lost reconciliation evidence: %+v %v", read, err)
	}

}

func TestSessionSelectionAttemptCannotBeReused(t *testing.T) {
	s, reopen := selectionStore(t)
	pending := selectionRequest(t, s)
	change, r, b := selectionValues()
	applying := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
		return beginSelection(tx, selectionCtx, 1, pending.Revision, r, b, "attempt-1")
	})
	proof := SelectionEvidence{OriginGeneration: "process-1", Target: "local-platform-protocol-1", Attempt: "attempt-1", NotApplied: true, Reason: "native refused", NoEffectEvidence: "refusal-1"}
	failed := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
		return tx.FinishSessionSelection(selectionCtx, 1, applying.Revision, r, proof)
	})
	s.Close()
	s = reopen()
	change.Key = "second"
	change.Expected = failed.Revision
	pending = selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) { return tx.RequestSessionSelection(selectionCtx, change, r, b) })
	err := s.Update(selectionCtx, func(tx *Tx) error {
		_, err := beginSelection(tx, selectionCtx, 1, pending.Revision, r, b, "attempt-1")
		return err
	})
	if !errors.Is(err, ErrSelectionConflict) {
		t.Fatalf("attempt identity reused: %v", err)
	}
	applying = selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
		return beginSelection(tx, selectionCtx, 1, pending.Revision, r, b, "attempt-2")
	})
	err = s.Update(selectionCtx, func(tx *Tx) error {
		_, err := tx.FinishSessionSelection(selectionCtx, 1, applying.Revision, r, proof)
		return err
	})
	if !errors.Is(err, ErrSelectionConflict) {
		t.Fatalf("stale refusal retired new attempt: %v", err)
	}
}

func TestSessionSelectionReconcilesAppliedWithCurrentAuthority(t *testing.T) {
	s, _ := selectionStore(t)
	pending := selectionRequest(t, s)
	_, r, b := selectionValues()
	applying := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
		return beginSelection(tx, selectionCtx, 1, pending.Revision, r, b, "attempt-1")
	})
	current := r
	current.Binding.Actor = "new-owner"
	current.Binding.Authority = "auth-2"
	current.Binding.Config = "config-2"
	revoked := current
	revoked.Binding = SelectionBinding{}
	unknown := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
		return tx.FinishSessionSelection(selectionCtx, 1, applying.Revision, revoked, selectionProof())
	})
	if unknown.Intent.State != "unknown" || !unknown.BlocksInput() {
		t.Fatal("revoked authority released fence")
	}
	applied := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
		return tx.FinishSessionSelection(selectionCtx, 1, unknown.Revision, current, selectionProof())
	})
	if applied.Intent.State != "applied" || applied.BlocksInput() || applied.Intent.Binding != r.Binding {
		t.Fatal("reconciliation rewrote original actor or did not acknowledge actual")
	}
}

func TestSessionSelectionDispatchTokenOnlyForNewAttempt(t *testing.T) {
	for _, valid := range []bool{false, true} {
		t.Run(map[bool]string{false: "invalidated", true: "applying"}[valid], func(t *testing.T) {
			s, _ := selectionStore(t)
			pending := selectionRequest(t, s)
			_, r, b := selectionValues()
			if !valid {
				r.Binding.Authority = "revoked"
				b = SelectionBoundary{}
			}
			var dispatch *SelectionDispatch
			var got SessionSelection
			err := s.Update(selectionCtx, func(tx *Tx) error {
				var err error
				got, dispatch, err = tx.BeginSessionSelection(selectionCtx, 1, pending.Revision, r, b, "attempt-1")
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			if !valid {
				if dispatch != nil || got.Intent.State != "invalidated" {
					t.Fatal("invalidation returned dispatch identity")
				}
				return
			}
			session, revision, attempt := dispatch.Identity()
			if session != 1 || revision != got.Revision || attempt != "attempt-1" || got.Intent.StartedGeneration != "process-1" {
				t.Fatal("wrong attempt identity")
			}
		})
	}
}

func TestSessionSelectionEvidenceTargetAndGeneration(t *testing.T) {
	for _, change := range []string{"target", "generation", "actual target", "current capability", "current target"} {
		t.Run(change, func(t *testing.T) {
			s, _ := selectionStore(t)
			pending := selectionRequest(t, s)
			_, r, b := selectionValues()
			applying := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
				return beginSelection(tx, selectionCtx, 1, pending.Revision, r, b, "attempt-1")
			})
			proof := selectionProof()
			switch change {
			case "target":
				proof.Target = "other"
			case "generation":
				proof.OriginGeneration = "old"
			case "actual target":
				proof.Actual.Target = "other"
			case "current capability":
				r.Binding.Capability = "new-capture"
			case "current target":
				r.Binding.Target = "other"
			}
			unknown := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
				return tx.FinishSessionSelection(selectionCtx, 1, applying.Revision, r, proof)
			})
			if unknown.Intent.State != "unknown" || !unknown.BlocksInput() {
				t.Fatal("unbound evidence released fence")
			}
			again := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
				return tx.FinishSessionSelection(selectionCtx, 1, unknown.Revision, r, proof)
			})
			if !reflect.DeepEqual(unknown, again) {
				t.Fatal("unchanged unknown is not idempotent")
			}
		})
	}
}

func TestSessionSelectionRechecksCurrentCapabilityDuringReconciliation(t *testing.T) {
	s, _ := selectionStore(t)
	pending := selectionRequest(t, s)
	_, r, b := selectionValues()
	applying := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
		return beginSelection(tx, selectionCtx, 1, pending.Revision, r, b, "attempt-1")
	})
	r.Binding.Capability = "new-capture"
	proof := selectionProof()
	proof.Actual.Capability = r.Binding.Capability
	applied := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
		return tx.FinishSessionSelection(selectionCtx, 1, applying.Revision, r, proof)
	})
	if applied.Intent.State != "applied" || applied.Actual.Capability != "new-capture" || applied.Intent.Binding.Capability != "capture-1" {
		t.Fatal("lost original or current capability")
	}
}

// Exact readback bound to the attempt must end an ambiguous application even
// when the current resolution moved on; otherwise the input fence never lifts.
func TestSessionSelectionExactReadbackEndsUnknown(t *testing.T) {
	for _, change := range []string{"none", "current pair", "current target", "other actual pair"} {
		t.Run(change, func(t *testing.T) {
			s, _ := selectionStore(t)
			pending := selectionRequest(t, s)
			_, r, b := selectionValues()
			selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
				return beginSelection(tx, selectionCtx, 1, pending.Revision, r, b, "attempt-1")
			})
			unknown := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) { return tx.RecoverSessionSelection(selectionCtx, 1) })
			proof := selectionProof()
			want := "applied"
			switch change {
			case "current pair":
				r.Pair.Model = "model-b"
			case "current target":
				r.Binding.Target = "local-platform-protocol-2"
				proof.Actual.Target = r.Binding.Target
			case "other actual pair":
				proof.Actual.Pair = SelectionPair{"model-z", "low"}
				want = "failed"
			}
			done := selectionUpdate(t, s, func(tx *Tx) (SessionSelection, error) {
				return tx.FinishSessionSelection(selectionCtx, 1, unknown.Revision, r, proof)
			})
			if done.Intent.State != want || done.BlocksInput() || done.Actual == nil || done.Actual.Pair != proof.Actual.Pair {
				t.Fatalf("exact readback did not end unknown: %+v %+v", done.Intent, done.Actual)
			}
			moved := change == "current pair" || change == "current target"
			if moved != strings.Contains(done.Intent.Reason, "new intent is required") {
				t.Fatalf("reason %q", done.Intent.Reason)
			}
			if want == "failed" && (done.Overrides != (SelectionOverride{}) || !strings.Contains(done.Intent.Reason, "model-z/low")) {
				t.Fatalf("failed outcome adopted overrides or hid observed pair: %+v", done)
			}
			c, r2, b2 := selectionValues()
			c.Key, c.Expected = "request-b", done.Revision
			if err := s.Update(selectionCtx, func(tx *Tx) error { _, err := tx.RequestSessionSelection(selectionCtx, c, r2, b2); return err }); err != nil {
				t.Fatal("ended intent still fences a new request:", err)
			}
		})
	}
}
