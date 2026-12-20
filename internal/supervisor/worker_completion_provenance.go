package supervisor

import (
	"errors"

	"github.com/yousan/hataori/internal/control"
)

// workerCompletionAttribution is the caller's authoritative association of one
// completed worker turn with its retained order history. It is not inferred
// from attempted orders, a current agent conversation, or event text.
type workerCompletionAttribution struct {
	Scope  string
	Worker control.ThreadID
	Turn   int64
}

// workerCompletionEvent supplies independent normalized event and destination
// attribution. Provenance is the producing turn's effective provenance, not a
// lookup of the worker's current conversation. Unknown never means clean.
type workerCompletionEvent struct {
	Scope       string
	ID          WakeItemID
	Origin      WakeOrigin
	TargetScope string
	Target      control.ThreadID
	Provenance  WakeProvenance
}

// projectWorkerCompletion is an unwired projection, not an authorization or
// delivery operation. The caller supplies a complete authoritative history of
// approved, confirmed orders through this completion, including after reload;
// discarding history would lose the monotonic inheritance guarantee. An empty
// valid history explicitly asserts no such orders, not an unavailable history.
// All retained outside origins apply, even after later clean orders or agent
// replacement. The result identifies the worker's producing turn, and contains
// neither order text nor the private supervisor order-origin identifiers.
func projectWorkerCompletion(history workerOrderHistory, completion workerCompletionAttribution, event workerCompletionEvent) (WakeItem, error) {
	origins, known := history.outsideOrigins()
	if !known || completion.Scope != history.Scope || completion.Worker != history.Worker || completion.Turn <= 0 ||
		event.Scope != completion.Scope || event.Origin.Thread != completion.Worker || event.Origin.Turn != completion.Turn ||
		event.ID.Position == 0 || event.TargetScope != completion.Scope || event.Target <= 0 ||
		(event.Provenance != WakeClean && event.Provenance != WakeOutside) {
		return WakeItem{}, errors.New("worker completion: attribution could not be verified")
	}
	provenance := event.Provenance
	if len(origins) > 0 {
		provenance = WakeOutside
	}
	return WakeItem{ID: event.ID, Origin: event.Origin, Target: event.Target, Provenance: provenance}, nil
}
