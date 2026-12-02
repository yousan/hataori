package control

import (
	"context"
	"errors"
)

// ModelTargetKind identifies an authority boundary, not an adapter. Only
// ordinary defaults are implemented by the first model-control operation.
type ModelTargetKind string

const (
	ModelOrdinaryDefault   ModelTargetKind = "ordinary-default"
	ModelSupervisorDefault ModelTargetKind = "supervisor-default"
	ModelExistingThread    ModelTargetKind = "thread"
)

// ModelTarget names one exact target. A default uses Scope and no Thread;
// a future thread operation will resolve Scope from Thread server-side.
type ModelTarget struct {
	Kind   ModelTargetKind `json:"kind"`
	Scope  string          `json:"scope"`
	Thread ThreadID        `json:"thread,omitempty"`
}

type ModelAction string

const (
	ModelRead  ModelAction = "read"
	ModelSet   ModelAction = "set"
	ModelClear ModelAction = "clear"
)

var ErrModelPreferenceConflict = errors.New("model preferences changed; read them again")
var ErrModelPreferenceInvalid = errors.New("invalid model preference request")
var ErrModelSelectionUnknown = errors.New("model selection is not verified")
var ErrModelSelectionUnsupported = errors.New("model selection is unsupported")

// ModelPreferences is an optional in-process API. It is not a control-socket
// protocol operation. Unsupported implementations must not emulate it with
// Start, Send, terminal input or config edits.
type ModelPreferences interface {
	ModelPreferences(context.Context, ModelTarget) (ModelPreferenceView, error)
	SetModelPreferences(context.Context, ModelPreferenceChange) (ModelPreferenceView, error)
}

type ModelPreferenceChange struct {
	Target  ModelTarget `json:"target"`
	Model   *string     `json:"model,omitempty"`  // nil retains; empty clears
	Effort  *string     `json:"effort,omitempty"` // nil retains; empty clears
	Version string      `json:"version"`
	Key     string      `json:"key"`
}

// ModelPreferenceField separates the stored override from the configured
// fallback and the value requested for a future launch. None is session state.
type ModelPreferenceField struct {
	Stored     string `json:"stored"`
	Configured string `json:"configured"`
	Requested  string `json:"requested"`
	Source     string `json:"source"`
	Stale      bool   `json:"stale"`
}

type ModelPreferenceView struct {
	Target         ModelTarget          `json:"target"`
	Agent          string               `json:"agent"`
	Model          ModelPreferenceField `json:"model"`
	Effort         ModelPreferenceField `json:"effort"`
	ResolvedModel  string               `json:"resolved_model"`
	ResolvedEffort string               `json:"resolved_effort"`
	Compatibility  string               `json:"compatibility"`
	Reason         string               `json:"reason,omitempty"`
	Version        string               `json:"version"`
	Applicability  string               `json:"applicability"`
}
