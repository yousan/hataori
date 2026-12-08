package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestModelDefaultCASClearAndRestart(t *testing.T) {
	ctx := context.Background()
	root := newRoot(t)
	s, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	read := func() ModelDefault {
		t.Helper()
		out, err := ReadModelDefault(ctx, s.DB, "scope", "adapter")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := read(); got.Revision != 0 {
		t.Fatalf("read created an override: %+v", got)
	}
	var count int
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM model_defaults`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("read mutated storage: count=%d error=%v", count, err)
	}
	write := func(model string, version int64) error {
		return s.Update(ctx, func(tx *Tx) error {
			_, err := tx.WriteModelDefault(ctx, ModelDefault{Scope: "scope", Agent: "adapter", Binding: "binding", Model: model}, version)
			return err
		})
	}
	for _, step := range []struct {
		model    string
		expected int64
	}{
		{"model-a", 0}, {"", 1}, {"model-a", 2},
	} {
		if err := write(step.model, step.expected); err != nil {
			t.Fatal(err)
		}
		if got := read(); got.Model != step.model || got.Revision != step.expected+1 || got.Stale {
			t.Fatalf("wrong committed readback: %+v", got)
		}
	}
	for _, old := range []int64{0, 1, 2} {
		if err := write("lost-update", old); !errors.Is(err, ErrModelDefaultConflict) {
			t.Fatalf("accepted stale/ABA version %d: %v", old, err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(); got.Model != "model-a" || got.Revision != 3 {
		t.Fatalf("restart lost the override or tombstone revision: %+v", got)
	}
	if err := write("lost-after-restart", 1); !errors.Is(err, ErrModelDefaultConflict) {
		t.Fatalf("restart accepted a stale version: %v", err)
	}
}

func TestModelDefaultBindingRetirementDoesNotResurrect(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, newRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	original := []ModelDefaultBinding{{"scope", "adapter-a", "original"}, {"other", "adapter-b", "unchanged"}}
	if err := s.Update(ctx, func(tx *Tx) error {
		for _, b := range original {
			if _, err := tx.WriteModelDefault(ctx, ModelDefault{Scope: b.Scope, Agent: b.Agent, Binding: b.Binding, Model: "chosen"}, 0); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, current := range [][]ModelDefaultBinding{
		{{"scope", "adapter-b", "changed-agent"}, original[1]},
		original,
		{original[1]}, // removal does not discard stale evidence either
		original,
	} {
		if err := s.Update(ctx, func(tx *Tx) error { return tx.InvalidateModelDefaults(ctx, current) }); err != nil {
			t.Fatal(err)
		}
		got, err := ReadModelDefault(ctx, s.DB, "scope", "adapter-a")
		if err != nil || !got.Stale || got.Revision != 2 || got.Model != "chosen" {
			t.Fatalf("retired binding resurrected or lost readback: %+v, %v", got, err)
		}
		other, err := ReadModelDefault(ctx, s.DB, "other", "adapter-b")
		if err != nil || other.Stale || other.Revision != 1 {
			t.Fatalf("unrelated scope changed: %+v, %v", other, err)
		}
	}
	if err := s.Update(ctx, func(tx *Tx) error {
		_, err := tx.WriteModelDefault(ctx, ModelDefault{Scope: "scope", Agent: "adapter-a", Binding: "original", Model: "reconfirmed"}, 2)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	got, err := ReadModelDefault(ctx, s.DB, "scope", "adapter-a")
	if err != nil || got.Stale || got.Revision != 3 || got.Model != "reconfirmed" {
		t.Fatalf("explicit reconfirmation failed: %+v, %v", got, err)
	}
}

func TestModelDefaultReceiptAndPreferenceCommitTogether(t *testing.T) {
	ctx := context.Background()
	root := newRoot(t)
	s, err := Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close() }()
	want := ModelDefaultReceipt{Scope: "scope", Agent: "adapter", Principal: "owner", Key: "request", Binding: "binding", Fingerprint: "payload", Data: []byte(`{"stored":"model-a","version":"one"}`)}
	interrupted := errors.New("composed field failed")
	write := func(fail bool) error {
		return s.Update(ctx, func(tx *Tx) error {
			if _, err := tx.WriteModelDefault(ctx, ModelDefault{Scope: want.Scope, Agent: want.Agent, Binding: want.Binding, Model: "model-a"}, 0); err != nil {
				return err
			}
			if err := tx.WriteModelDefaultReceipt(ctx, want); err != nil {
				return err
			}
			if fail {
				return interrupted
			}
			return nil
		})
	}
	if err := write(true); !errors.Is(err, interrupted) {
		t.Fatal(err)
	}
	if got, err := ReadModelDefault(ctx, s.DB, want.Scope, want.Agent); err != nil || got.Revision != 0 {
		t.Fatalf("partial preference committed: %+v, %v", got, err)
	}
	if _, err := ReadModelDefaultReceipt(ctx, s.DB, want.Scope, want.Agent, want.Principal, want.Key); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("partial receipt committed: %v", err)
	}
	if err := write(false); err != nil {
		t.Fatal(err)
	}
	if err := s.Update(ctx, func(tx *Tx) error {
		if _, err := tx.WriteModelDefault(ctx, ModelDefault{Scope: want.Scope, Agent: want.Agent, Binding: want.Binding, Model: "replacement"}, 1); err != nil {
			return err
		}
		return tx.WriteModelDefaultReceipt(ctx, want)
	}); !errors.Is(err, ErrModelDefaultConflict) {
		t.Fatalf("duplicate receipt overwrote original: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ReadModelDefaultReceipt(ctx, s.DB, want.Scope, want.Agent, want.Principal, want.Key)
	if err != nil || got.Fingerprint != want.Fingerprint || got.Binding != want.Binding || !bytes.Equal(got.Data, want.Data) {
		t.Fatalf("receipt changed across restart: %+v, %v", got, err)
	}
	if got, err := ReadModelDefault(ctx, s.DB, want.Scope, want.Agent); err != nil || got.Model != "model-a" || got.Revision != 1 {
		t.Fatalf("duplicate receipt left a partial write: %+v, %v", got, err)
	}
	for _, principal := range []string{"member", "new-owner"} {
		if _, err := ReadModelDefaultReceipt(ctx, s.DB, want.Scope, want.Agent, principal, want.Key); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("receipt crossed principal binding: %v", err)
		}
	}
}
