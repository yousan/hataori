package core

import (
	"context"
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

func TestModelDefaultsStartFieldPrecedenceAndAdapterBinding(t *testing.T) {
	c, a, _, _ := modelPreferencesFixture(t)
	ctx := context.Background()
	view := modelView(t, a)
	if _, err := a.SetModelPreferences(ctx, control.ModelPreferenceChange{Target: view.Target, Model: modelString("model-b"), Version: view.Version, Key: "model-default"}); err != nil {
		t.Fatal(err)
	}
	c.Agents["other"] = AgentDefaults{Model: "other-model", Effort: "other-effort"}
	for _, tc := range []struct {
		agent, model, effort, wantModel, wantEffort string
		refused                                     bool
	}{
		{"fixture", "", "", "model-b", "low", false},
		{"fixture", "model-a", "", "model-a", "low", false},
		{"fixture", "", "high", "", "", true}, // stored model cannot silently lower explicit effort
		{"fixture", "model-a", "high", "model-a", "high", false},
		{"other", "", "", "other-model", "other-effort", false},
	} {
		var model, effort string
		err := c.Store.Update(ctx, func(tx *store.Tx) error {
			var err error
			model, effort, err = c.ordinaryPreferenceSelection(ctx, tx, "scope", tc.agent, tc.model, tc.effort)
			return err
		})
		if tc.refused {
			if !errors.Is(err, control.ErrModelSelectionUnsupported) {
				t.Fatalf("invalid pair was not refused: %s/%s %v", model, effort, err)
			}
		} else if err != nil || model != tc.wantModel || effort != tc.wantEffort {
			t.Fatalf("wrong precedence for %+v: %s/%s %v", tc, model, effort, err)
		}
	}
	// No live launch or session mutation is simulated by this helper test.
	// The owned start insertion still has to preserve kind/key/proposal gates.
}
