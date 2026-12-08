package core

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

// ModelEffortSnapshot is supplied by the existing ordinary effort service.
// Version includes its binding and durable revision. No second effort store
// is maintained here. Stored is the active override, empty when inherited.
type ModelEffortSnapshot struct {
	Agent, Stored, Configured, Effective, Version string
}

// ModelEffortStore is the transaction seam owned jointly with #1175. Its
// implementation must use q/tx, never Store.DB inside a transaction. Write
// performs field CAS without committing. The existing effort-only route must
// use the shared model authority and pair validation before this is enabled.
type ModelEffortStore interface {
	Read(context.Context, store.ModelDefaultReader, string) (ModelEffortSnapshot, error)
	Write(context.Context, *store.Tx, string, string, string) error
}

// ModelSelectionEvidence is already-observed execution-target metadata. Its
// revision covers the scope's eligible execution targets and changes when
// those bindings or their observations change. A local observation does not
// establish a remote target's capability. Neither obtaining
// this snapshot nor ValidateSelection may perform I/O or launch a process.
type ModelSelectionEvidence struct {
	Validator                   agent.SelectionValidator
	Version, Platform, Revision string
}

type ModelControlService struct {
	Effort   ModelEffortStore
	Evidence func(scope, agent string) ModelSelectionEvidence
	ready    bool // initialized before publishing the Core; configuration is immutable
}

func modelSum(value any) string {
	data, _ := json.Marshal(value)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (c *Core) modelBinding(scope, selected string) string {
	sc := c.Scopes[scope]
	model, effort := c.ModelOf(scope, selected, "", "")
	return modelSum([]any{scope, sc.Owner, c.People.Owner(), selected, model, effort,
		c.modelConfiguredSource(scope, selected, true), c.modelConfiguredSource(scope, selected, false)})
}

// InitializeModelDefaults observes the complete active configuration before
// callers are served. Removed/disabled/reassigned bindings are retired once.
// A later return to their former configuration cannot resurrect an override.
func (c *Core) InitializeModelDefaults(ctx context.Context) error {
	service := c.ModelControls
	if service == nil || service.Effort == nil || service.Evidence == nil || c.Store == nil || c.People == nil {
		return control.ErrNotSupported
	}
	var bindings []store.ModelDefaultBinding
	for scope, sc := range c.Scopes {
		selected := cmp.Or(sc.Agent, c.Agent)
		if !sc.Enabled || sc.Owner == "" || selected == "" {
			continue
		}
		if c.Agents != nil {
			if _, ok := c.Agents[selected]; !ok {
				continue
			}
		} else if selected != c.Agent {
			continue
		}
		bindings = append(bindings, store.ModelDefaultBinding{Scope: scope, Agent: selected, Binding: c.modelBinding(scope, selected)})
	}
	if err := c.Store.Update(ctx, func(tx *store.Tx) error { return tx.InvalidateModelDefaults(ctx, bindings) }); err != nil {
		return err
	}
	service.ready = true
	return nil
}

func (c *Core) modelConfiguredSource(scope, selected string, model bool) string {
	field := func(m, e string) string {
		if model {
			return m
		}
		return e
	}
	sc := c.Scopes[scope]
	if selected == cmp.Or(sc.Agent, c.Agent) && field(sc.Model, sc.Effort) != "" {
		return "scope configuration"
	}
	defaults := c.Agents[selected]
	if field(defaults.Model, defaults.Effort) != "" {
		return "adapter configuration"
	}
	if selected == c.Agent && field(c.Model, c.Effort) != "" {
		return "instance configuration"
	}
	return "adapter native default"
}

type modelPreferenceSnapshot struct {
	view      control.ModelPreferenceView
	stored    store.ModelDefault
	effort    ModelEffortSnapshot
	evidence  ModelSelectionEvidence
	selection agent.SelectionResult
	binding   string
}

func modelValidate(e ModelSelectionEvidence, model, effort string) agent.SelectionResult {
	if e.Revision == "" {
		return agent.SelectionResult{State: agent.SelectionUnknown, Reason: "execution-target capability has not been observed"}
	}
	return agent.ValidateSelection(e.Validator, agent.SelectionRequest{Mode: agent.SelectionOrdinary,
		Selection: agent.Selection{Model: model, Effort: effort}, Version: e.Version, Platform: e.Platform})
}

func (c *Core) readModelPreferences(ctx context.Context, q store.ModelDefaultReader, auth modelAuthority) (modelPreferenceSnapshot, error) {
	var out modelPreferenceSnapshot
	svc := c.ModelControls
	if svc == nil || !svc.ready {
		return out, control.ErrNotSupported
	}
	var err error
	out.stored, err = store.ReadModelDefault(ctx, q, auth.Scope, auth.Agent)
	if err != nil {
		return out, err
	}
	out.effort, err = svc.Effort.Read(ctx, q, auth.Scope)
	if err != nil {
		return out, err
	}
	model, effort := c.ModelOf(auth.Scope, auth.Agent, "", "")
	if out.effort.Agent != auth.Agent || out.effort.Configured != effort || out.effort.Version == "" ||
		out.effort.Effective != cmp.Or(out.effort.Stored, effort) {
		return out, control.ErrModelPreferenceConflict
	}
	out.binding = c.modelBinding(auth.Scope, auth.Agent)
	v := &out.view
	v.Target = control.ModelTarget{Kind: control.ModelOrdinaryDefault, Scope: auth.Scope}
	v.Agent = auth.Agent
	v.Applicability = "future ordinary starts only"
	v.Model = control.ModelPreferenceField{Stored: out.stored.Model, Configured: model, Requested: model,
		Source: c.modelConfiguredSource(auth.Scope, auth.Agent, true),
		Stale:  out.stored.Stale || out.stored.Revision != 0 && out.stored.Binding != out.binding}
	if !v.Model.Stale && out.stored.Model != "" {
		v.Model.Requested, v.Model.Source = out.stored.Model, "stored ordinary override"
	}
	v.Effort = control.ModelPreferenceField{Stored: out.effort.Stored, Configured: effort, Requested: out.effort.Effective,
		Source: c.modelConfiguredSource(auth.Scope, auth.Agent, false)}
	if v.Effort.Stored != "" {
		v.Effort.Source = "stored ordinary override"
	}
	out.evidence = svc.Evidence(auth.Scope, auth.Agent)
	checked := modelValidate(out.evidence, v.Model.Requested, v.Effort.Requested)
	out.selection = checked
	v.Compatibility, v.Reason = string(checked.State), checked.Reason
	v.ResolvedModel, v.ResolvedEffort = checked.Selection.Model, checked.Selection.Effort
	v.Version = modelSum([]any{out.binding, out.stored, out.effort, out.evidence.Version, out.evidence.Platform, out.evidence.Revision, checked})
	return out, nil
}

func (a *api) ModelPreferences(ctx context.Context, target control.ModelTarget) (control.ModelPreferenceView, error) {
	auth, err := a.authorizeModelControl(ctx, target, control.ModelRead)
	if err != nil {
		return control.ModelPreferenceView{}, err
	}
	if a.c.Store == nil {
		return control.ModelPreferenceView{}, control.ErrNotSupported
	}
	var view control.ModelPreferenceView
	// One transaction supplies a coherent pair. This read appends no events,
	// creates no rows, and does not initialize/retire any binding.
	err = a.c.Store.Update(ctx, func(tx *store.Tx) error {
		auth, err = a.authorizeModelControl(ctx, target, control.ModelRead)
		if err != nil {
			return err
		}
		snapshot, err := a.c.readModelPreferences(ctx, tx, auth)
		view = snapshot.view
		return err
	})
	if err != nil {
		return control.ModelPreferenceView{}, err
	}
	return view, err
}

func (a *api) SetModelPreferences(ctx context.Context, request control.ModelPreferenceChange) (control.ModelPreferenceView, error) {
	var view control.ModelPreferenceView
	action := control.ModelClear
	for _, value := range []*string{request.Model, request.Effort} {
		if value != nil && *value != "" {
			action = control.ModelSet
		}
	}
	if _, err := a.authorizeModelControl(ctx, request.Target, action); err != nil {
		return view, err
	}
	valid := func(s string, max int) bool {
		return len(s) <= max && utf8.ValidString(s) && strings.TrimSpace(s) == s && !strings.ContainsAny(s, "\x00\r\n\t")
	}
	if request.Model == nil && request.Effort == nil || request.Key == "" || !valid(request.Key, 200) ||
		len(request.Version) != 64 || request.Model != nil && !valid(*request.Model, 200) || request.Effort != nil && !valid(*request.Effort, 32) {
		return view, control.ErrModelPreferenceInvalid
	}
	if a.c.Store == nil {
		return view, control.ErrNotSupported
	}
	err := a.c.Store.Update(ctx, func(tx *store.Tx) error {
		auth, err := a.authorizeModelControl(ctx, request.Target, action)
		if err != nil {
			return err
		}
		before, err := a.c.readModelPreferences(ctx, tx, auth)
		if err != nil {
			return err
		}
		fingerprint := modelSum(request)
		receipt, err := store.ReadModelDefaultReceipt(ctx, tx, auth.Scope, auth.Agent, auth.Owner, request.Key)
		if err == nil {
			if receipt.Binding != before.binding || receipt.Fingerprint != fingerprint {
				return control.ErrModelPreferenceConflict
			}
			return json.Unmarshal(receipt.Data, &view)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if request.Version != before.view.Version {
			return control.ErrModelPreferenceConflict
		}
		model, effort := before.view.Model.Requested, before.view.Effort.Requested
		if request.Model != nil {
			model = cmp.Or(*request.Model, before.view.Model.Configured)
		}
		if request.Effort != nil {
			effort = cmp.Or(*request.Effort, before.view.Effort.Configured)
		}
		checked := modelValidate(before.evidence, model, effort)
		if checked.State != agent.SelectionSupported {
			if checked.State == agent.SelectionUnsupported {
				return fmt.Errorf("%w: %s", control.ErrModelSelectionUnsupported, checked.Reason)
			}
			return fmt.Errorf("%w: %s", control.ErrModelSelectionUnknown, checked.Reason)
		}
		if request.Effort != nil {
			if err := a.c.ModelControls.Effort.Write(ctx, tx, auth.Scope, *request.Effort, before.effort.Version); err != nil {
				return err
			}
		}
		if request.Model != nil {
			next := before.stored
			next.Binding, next.Model = before.binding, *request.Model
			if _, err := tx.WriteModelDefault(ctx, next, before.stored.Revision); err != nil {
				return err
			}
		}
		after, err := a.c.readModelPreferences(ctx, tx, auth)
		if err != nil {
			return err
		}
		// An unchanged pair does not imply unchanged adapter evidence.
		// Compare its revision as well as the target observation revision.
		if after.evidence.Version != before.evidence.Version || after.evidence.Platform != before.evidence.Platform || after.evidence.Revision != before.evidence.Revision ||
			after.selection != checked {
			return control.ErrModelPreferenceConflict
		}
		currentAuthority, err := a.authorizeModelControl(ctx, request.Target, action)
		if err != nil {
			return err
		}
		if currentAuthority != auth || a.c.modelBinding(auth.Scope, auth.Agent) != before.binding {
			return control.ErrModelPreferenceConflict
		}
		view = after.view
		data, err := json.Marshal(view)
		if err != nil {
			return err
		}
		return tx.WriteModelDefaultReceipt(ctx, store.ModelDefaultReceipt{Scope: auth.Scope, Agent: auth.Agent, Principal: auth.Owner,
			Key: request.Key, Binding: before.binding, Fingerprint: fingerprint, Data: data})
	})
	if err != nil {
		return control.ModelPreferenceView{}, err
	}
	return view, nil
}

var _ control.ModelPreferences = (*api)(nil)
