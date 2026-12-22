package core

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
)

// These are synthetic observation changes, not execution-target observations.
// The fixture never probes a CLI, worker, host or provider.
type modelCatalogRevisionFixture struct {
	modelSelectionFixture
	revision string
}

func (f modelCatalogRevisionFixture) ValidateSelection(r agent.SelectionRequest) agent.SelectionResult {
	out := f.modelSelectionFixture.ValidateSelection(r)
	out.Revision = f.revision
	return out
}

func TestModelPreferencesExecutionEvidenceLoss(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*ModelSelectionEvidence)
	}{
		{"validator", func(e *ModelSelectionEvidence) { e.Validator = nil }},
		{"version", func(e *ModelSelectionEvidence) { e.Version = "" }},
		{"platform", func(e *ModelSelectionEvidence) { e.Platform = "" }},
		{"observation revision", func(e *ModelSelectionEvidence) { e.Revision = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, a, _, _ := modelPreferencesFixture(t)
			ctx := context.Background()
			before := modelView(t, a)
			set, err := a.SetModelPreferences(ctx, control.ModelPreferenceChange{Target: before.Target,
				Model: modelString("model-b"), Version: before.Version, Key: "stored"})
			if err != nil {
				t.Fatal(err)
			}
			observe := c.ModelControls.Evidence
			c.ModelControls.Evidence = func(scope, selected string) ModelSelectionEvidence {
				e := observe(scope, selected)
				tc.change(&e)
				return e
			}
			unknown := modelView(t, a)
			if unknown.Compatibility != "unknown" || unknown.ResolvedModel != "" || unknown.ResolvedEffort != "" ||
				unknown.Model.Stored != set.Model.Stored || unknown.Model.Requested != set.Model.Requested || unknown.Version == set.Version {
				t.Fatalf("missing execution evidence misrepresented stored/requested/verified state: %+v", unknown)
			}
			_, err = a.SetModelPreferences(ctx, control.ModelPreferenceChange{Target: unknown.Target,
				Model: modelString("model-a"), Version: unknown.Version, Key: "refused"})
			if !errors.Is(err, control.ErrModelSelectionUnknown) {
				t.Fatalf("fresh version bypassed missing evidence: %v", err)
			}
			if got := modelView(t, a); !reflect.DeepEqual(got, unknown) {
				t.Fatalf("refusal mutated preferences: %+v", got)
			}
		})
	}
}

func TestModelPreferencesExecutionEvidenceChangesDuringWrite(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*ModelSelectionEvidence)
	}{
		{"target binding revision", func(e *ModelSelectionEvidence) { e.Revision = "binding-generation-2" }},
		{"CLI version", func(e *ModelSelectionEvidence) { e.Version = "fixture-v2" }},
		{"platform", func(e *ModelSelectionEvidence) { e.Platform = "other-platform" }},
		{"expired observation", func(e *ModelSelectionEvidence) { e.Revision = "" }},
		{"adapter evidence revision", func(e *ModelSelectionEvidence) {
			e.Validator = modelCatalogRevisionFixture{revision: "fixture-catalog-v2"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, a, _, _ := modelPreferencesFixture(t)
			ctx := context.Background()
			before := modelView(t, a)
			observe := c.ModelControls.Evidence
			reads := 0
			c.ModelControls.Evidence = func(scope, selected string) ModelSelectionEvidence {
				e := observe(scope, selected)
				reads++
				if reads > 1 {
					tc.change(&e)
				}
				return e
			}
			request := control.ModelPreferenceChange{Target: before.Target, Model: modelString("model-b"),
				Effort: modelString("low"), Version: before.Version, Key: "both-fields"}
			if _, err := a.SetModelPreferences(ctx, request); !errors.Is(err, control.ErrModelPreferenceConflict) {
				t.Fatalf("changed execution evidence committed a preference: %v", err)
			}
			c.ModelControls.Evidence = observe
			if got := modelView(t, a); !reflect.DeepEqual(got, before) {
				t.Fatalf("execution evidence change did not roll back both fields and revisions: %+v", got)
			}
			var receipts int
			if err := c.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM model_default_receipts`).Scan(&receipts); err != nil {
				t.Fatal(err)
			}
			if receipts != 0 {
				t.Fatal("refused transaction left a success receipt")
			}
			// The identical key is reusable because the refused transaction
			// recorded no receipt and consumed neither field's version.
			if _, err := a.SetModelPreferences(ctx, request); err != nil {
				t.Fatalf("rolled-back request could not be retried: %v", err)
			}
		})
	}
}
