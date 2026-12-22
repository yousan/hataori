package agent

// SelectionMode separates launch compatibility from changing an existing
// conversation. Support for one mode never implies support for another.
type SelectionMode string

const (
	SelectionOrdinary SelectionMode = "ordinary-launch"
	SelectionConfined SelectionMode = "confined-launch"
	SelectionExisting SelectionMode = "existing-session"
)

// Selection is a model and its reasoning effort, resolved together. Empty
// fields request the adapter's own default; they are not wildcards.
type Selection struct {
	Model  string
	Effort string
}

// SelectionRequest contains trusted, already observed adapter metadata. The
// caller obtains Version and Platform from the selected execution target,
// never from a user's request. Validation must not probe or launch a process.
type SelectionRequest struct {
	Mode      SelectionMode
	Selection Selection
	Version   string
	Platform  string
}

type SelectionState string

const (
	SelectionSupported   SelectionState = "supported"
	SelectionUnsupported SelectionState = "unsupported"
	SelectionUnknown     SelectionState = "unknown"
)

// SelectionResult describes compatibility, not permission or an applied
// model. Revision identifies the adapter-owned evidence/catalog used. A
// supported result preserves explicit fields and resolves any empty ones.
type SelectionResult struct {
	State     SelectionState
	Selection Selection
	Revision  string
	Reason    string
}

// SelectionValidator is an optional adapter capability. It performs no I/O,
// accesses no credentials, and neither switches adapters nor changes a live
// session. Model names, effort compatibility and evidence belong here, not
// in the core or a frontend. Implementations must not claim more modes or
// versions than their captured evidence establishes.
type SelectionValidator interface {
	ValidateSelection(SelectionRequest) SelectionResult
}

// ValidateSelection closes unknown or malformed capabilities before a
// preference can be accepted. Missing metadata is not evidence of support.
func ValidateSelection(v SelectionValidator, r SelectionRequest) SelectionResult {
	unknown := func(reason string) SelectionResult {
		return SelectionResult{State: SelectionUnknown, Reason: reason}
	}
	switch r.Mode {
	case SelectionOrdinary, SelectionConfined, SelectionExisting:
	default:
		return SelectionResult{State: SelectionUnsupported, Reason: "unsupported selection mode"}
	}
	if v == nil || r.Version == "" || r.Platform == "" {
		return unknown("adapter selection capability is not known")
	}
	out := v.ValidateSelection(r)
	switch out.State {
	case SelectionUnsupported, SelectionUnknown:
		// A refused result must not advertise an effective selection.
		out.Selection = Selection{}
		if out.Reason == "" {
			return unknown("adapter supplied no compatibility evidence")
		}
		return out
	case SelectionSupported:
		if out.Revision == "" || out.Selection.Model == "" || out.Selection.Effort == "" {
			return unknown("adapter did not resolve the exact model and effort")
		}
		if r.Selection.Model != "" && r.Selection.Model != out.Selection.Model ||
			r.Selection.Effort != "" && r.Selection.Effort != out.Selection.Effort {
			return unknown("adapter changed an explicit selection")
		}
		return out
	default:
		return unknown("adapter supplied an unknown compatibility state")
	}
}
