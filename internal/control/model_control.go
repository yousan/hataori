package control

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
	Kind   ModelTargetKind
	Scope  string
	Thread ThreadID
}

type ModelAction string

const (
	ModelRead  ModelAction = "read"
	ModelSet   ModelAction = "set"
	ModelClear ModelAction = "clear"
)
