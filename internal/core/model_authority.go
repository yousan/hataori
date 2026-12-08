package core

import (
	"cmp"
	"context"

	"github.com/yousan/hataori/internal/control"
)

// modelAuthority is current server-resolved authority, not a reusable grant.
// A write must call authorizeModelControl again inside its transaction.
type modelAuthority struct {
	Scope  string
	Client string
	Owner  string
	Agent  string
}

// authorizeModelControl is the shared authority path for model controls.
// Frontends authenticate and bind callers; they never decide model policy.
// New target handlers extend target resolution here, keeping person/grant
// checks shared. Unimplemented targets remain closed without reading them.
func (a *api) authorizeModelControl(ctx context.Context, target control.ModelTarget, action control.ModelAction) (modelAuthority, error) {
	const operation = "ModelPreferences"
	if err := ctx.Err(); err != nil {
		return modelAuthority{}, err
	}
	// From is resolved again so a caller cached before an identity change
	// cannot continue as the old person.
	a = a.c.As(a.caller).(*api)
	op := control.OpRead
	switch action {
	case control.ModelRead:
	case control.ModelSet, control.ModelClear:
		op = control.OpModelControl
	default:
		return modelAuthority{}, a.refused(operation, "", "unknown model action")
	}
	if target.Kind != control.ModelOrdinaryDefault {
		return modelAuthority{}, control.ErrNotSupported
	}
	if target.Scope == "" || target.Thread != 0 {
		return modelAuthority{}, a.refused(operation, "", "invalid model target")
	}
	// Reject an unbound scope before using its configuration or returning
	// its identity. act preserves limited-operation and current people checks.
	if err := a.act(ctx, op, operation, target.Scope); err != nil {
		return modelAuthority{}, err
	}
	if action != control.ModelRead {
		if a.caller.Principal == "" || string(a.caller.Principal) != a.c.People.Owner() ||
			a.caller.OrdinaryOnly || a.caller.Propose || a.caller.AsksIn != 0 ||
			a.caller.Limit != nil || a.caller.Via == control.ViaProposal {
			return modelAuthority{}, a.refused(operation, target.Scope, "only the current human owner may change model preferences")
		}
	}
	scope, ok := a.c.Scopes[target.Scope]
	if !ok || !scope.Enabled || scope.Owner == "" {
		return modelAuthority{}, ErrDisabled
	}
	chosen := cmp.Or(scope.Agent, a.c.Agent)
	if chosen == "" {
		return modelAuthority{}, control.ErrUnknownAgent
	}
	if a.c.Agents != nil {
		if _, ok := a.c.Agents[chosen]; !ok {
			return modelAuthority{}, control.ErrUnknownAgent
		}
	} else if chosen != a.c.Agent {
		return modelAuthority{}, control.ErrUnknownAgent
	}
	return modelAuthority{Scope: target.Scope, Client: scope.Owner, Owner: a.c.People.Owner(), Agent: chosen}, nil
}
