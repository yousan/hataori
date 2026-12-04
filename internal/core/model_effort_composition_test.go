package core

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// This exercises the consumer of #1175's provisional contract, using only the
// synthetic effort store. It does not implement or authorize the legacy route,
// or establish the real store's source-generation/invalidation behavior.
func TestModelEffortCompositionLegacyVersionInvalidatesCombinedCAS(t *testing.T) {
	c, a, effort, _ := modelPreferencesFixture(t)
	ctx := context.Background()
	initial := modelView(t, a)
	for _, value := range []string{"", "low", "low", ""} {
		before := modelView(t, a)
		// Simulate the field transaction after the legacy caller's authority
		// and exact resulting-pair checks. Clear and same-value writes still
		// advance the field version even when the resolved pair is identical.
		if err := c.Store.Update(ctx, func(tx *store.Tx) error {
			field, err := effort.Read(ctx, tx, "scope")
			if err != nil {
				return err
			}
			return effort.Write(ctx, tx, "scope", value, field.Version)
		}); err != nil {
			t.Fatal(err)
		}
		after := modelView(t, a)
		if after.Version == before.Version || after.Effort.Stored != value || after.ResolvedModel != "model-a" || after.ResolvedEffort != "low" {
			t.Fatalf("field edit did not invalidate combined CAS with exact readback: before=%+v after=%+v", before, after)
		}
		_, err := a.SetModelPreferences(ctx, control.ModelPreferenceChange{Target: before.Target,
			Model: modelString("model-b"), Version: before.Version, Key: "stale-" + before.Version})
		if !errors.Is(err, control.ErrModelPreferenceConflict) {
			t.Fatalf("old combined version survived an effort-only edit: %v", err)
		}
		if got := modelView(t, a); !reflect.DeepEqual(got, after) {
			t.Fatalf("stale save changed field state: %+v", got)
		}
	}
	after := modelView(t, a)
	if !reflect.DeepEqual(after.Model, initial.Model) || !reflect.DeepEqual(after.Effort, initial.Effort) || after.Version == initial.Version {
		t.Fatalf("return to inherited values lost version history: %+v", after)
	}
}

func TestModelEffortCompositionReadYourWritesAndCallerRollback(t *testing.T) {
	c, _, effort, _ := modelPreferencesFixture(t)
	ctx := context.Background()
	before, err := effort.Read(ctx, c.Store.DB, "scope")
	if err != nil {
		t.Fatal(err)
	}
	rollback := errors.New("synthetic composed caller refusal")
	err = c.Store.Update(ctx, func(tx *store.Tx) error {
		if err := effort.Write(ctx, tx, "scope", "high", before.Version); err != nil {
			return err
		}
		field, err := effort.Read(ctx, tx, "scope")
		if err != nil {
			return err
		}
		if field.Stored != "high" || field.Effective != "high" || field.Configured != "low" || field.Version == before.Version {
			t.Fatalf("composed read did not observe this transaction's field write: %+v", field)
		}
		model, selectedEffort, err := c.ordinaryPreferenceSelection(ctx, tx, "scope", "fixture", "", "")
		if err != nil || model != "model-a" || selectedEffort != "high" {
			t.Fatalf("ordinary helper did not use supplied transaction snapshot: %s/%s, %v", model, selectedEffort, err)
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("caller did not retain rollback ownership: %v", err)
	}
	after, err := effort.Read(ctx, c.Store.DB, "scope")
	if err != nil || after != before {
		t.Fatalf("failed caller committed the field value or revision: %+v, %v", after, err)
	}
}
