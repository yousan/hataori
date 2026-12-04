package core

import (
	"cmp"
	"context"
	"fmt"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// ordinaryPreferenceSelection is the narrow handoff to #1175's start
// insertion. Its caller must already authorize Start and accept/deduplicate
// its key, and must exclude confined starts and approved proposal replay.
// A proposal's initial resolution may call it before recording that proposal.
// It changes no session: only the eventual start records the returned pair.
// Do not call it from ModelOf, supervisor configuration, or an existing turn.
func (c *Core) ordinaryPreferenceSelection(ctx context.Context, tx *store.Tx, scope, selected, model, effort string) (string, string, error) {
	configuredModel, configuredEffort := c.ModelOf(scope, selected, model, effort)
	sc := c.Scopes[scope]
	if selected != cmp.Or(sc.Agent, c.Agent) || model != "" && effort != "" {
		return configuredModel, configuredEffort, nil
	}
	// The caller preserves #1175's independent resolver when the composed
	// service is not active. Missing composition is not a new empty override.
	if c.ModelControls == nil || !c.ModelControls.ready {
		return "", "", control.ErrNotSupported
	}
	snapshot, err := c.readModelPreferences(ctx, tx, modelAuthority{Scope: scope, Client: sc.Owner, Owner: c.People.Owner(), Agent: selected})
	if err != nil {
		return "", "", err
	}
	usesModel := model == "" && snapshot.view.Model.Stored != "" && !snapshot.view.Model.Stale
	usesEffort := effort == "" && snapshot.view.Effort.Stored != ""
	if !usesModel && !usesEffort {
		return configuredModel, configuredEffort, nil
	}
	if usesModel {
		configuredModel = snapshot.view.Model.Requested
	}
	if usesEffort {
		configuredEffort = snapshot.view.Effort.Requested
	}
	checked := modelValidate(snapshot.evidence, configuredModel, configuredEffort)
	if checked.State == agent.SelectionUnsupported {
		return "", "", fmt.Errorf("%w: %s", control.ErrModelSelectionUnsupported, checked.Reason)
	}
	if checked.State != agent.SelectionSupported {
		return "", "", fmt.Errorf("%w: %s", control.ErrModelSelectionUnknown, checked.Reason)
	}
	return checked.Selection.Model, checked.Selection.Effort, nil
}
