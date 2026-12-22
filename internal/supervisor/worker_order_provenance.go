package supervisor

import (
	"slices"
	"strings"

	"github.com/yousan/hataori/internal/control"
)

type workerOrderKind string

const (
	workerOrderStart workerOrderKind = "start"
	workerOrderSend  workerOrderKind = "send"
)

type workerOrderTextOrigin string

const (
	workerOrderClean   workerOrderTextOrigin = "clean"
	workerOrderOutside workerOrderTextOrigin = "outside"
)

// workerOrderOrigin identifies the originating turn, not the conversation's
// current replacement. Action is a stable normalized identity unique within the
// supplied scope/worker history; retrying must not mint a new identity.
// The caller supplies normalized identifiers; this helper compares them exactly.
type workerOrderOrigin struct {
	Scope  string
	Thread control.ThreadID
	Turn   string
	Action string
}

// workerOrderFact is an explicit caller assertion, not proof of authority.
// Approved means a person's approval was authoritatively established; Confirmed
// means the start/send was accepted. Proposals, refusals, uncertain outcomes and
// unapproved actions cannot be converted into these facts by this helper.
// Provenance belongs to Origin's turn, never a later conversation lookup.
type workerOrderFact struct {
	Origin     workerOrderOrigin
	Worker     control.ThreadID
	Kind       workerOrderKind
	Approved   bool
	Confirmed  bool
	Provenance workerOrderTextOrigin
}

// workerOrderHistory is bound by the caller to one scope and worker. Retain all
// accepted facts, including clean ones, to detect conflicting action reuse after
// reload. The caller owns authoritative fact collection, routing, persistence
// and serialization of concurrent reductions; replacing or discarding history
// loses its guarantees. There is deliberately no clearing or expiry operation.
// These private origin identifiers must not be exposed as conversation text.
type workerOrderHistory struct {
	Scope    string
	Worker   control.ThreadID
	Accepted []workerOrderFact
}

type workerOrderReduction string

const (
	workerOrderRefused  workerOrderReduction = "refused"
	workerOrderReplay   workerOrderReduction = "replay"
	workerOrderRecorded workerOrderReduction = "recorded"
)

// reduceWorkerOrder retains approved, confirmed start/send facts monotonically.
// It does not authorize, start/send, assign a core mark, wake, or expose a thread.
// Replays/refusals return the supplied state unchanged. Refused NEVER means
// clean: the caller must fail closed on conflicting facts or invalid history.
// New results have their own canonically ordered slice, independent of arrival
// order for conflict-free facts and independent of input storage.
func reduceWorkerOrder(state workerOrderHistory, fact workerOrderFact) (workerOrderHistory, workerOrderReduction) {
	if !state.valid() || !fact.validFor(state.Scope, state.Worker) {
		return state, workerOrderRefused
	}
	for _, prior := range state.Accepted {
		if prior.Origin.Action == fact.Origin.Action {
			if prior != fact {
				return state, workerOrderRefused
			}
			return state, workerOrderReplay
		}
	}
	next := state
	next.Accepted = append(slices.Clone(state.Accepted), fact)
	slices.SortFunc(next.Accepted, func(a, b workerOrderFact) int { return strings.Compare(a.Origin.Action, b.Origin.Action) })
	return next, workerOrderRecorded
}

// outsideOrigins derives every retained outside origin. False means invalid or
// unknown history, NEVER clean. On success the result owns its storage and has
// deterministic action order, including after serialization/reload. Later clean
// facts and facts from another conversation cannot remove any existing origin.
func (s workerOrderHistory) outsideOrigins() ([]workerOrderOrigin, bool) {
	if !s.valid() {
		return nil, false
	}
	origins := make([]workerOrderOrigin, 0)
	for _, fact := range s.Accepted {
		if fact.Provenance == workerOrderOutside {
			origins = append(origins, fact.Origin)
		}
	}
	slices.SortFunc(origins, func(a, b workerOrderOrigin) int { return strings.Compare(a.Action, b.Action) })
	return origins, true
}

func (s workerOrderHistory) valid() bool {
	if s.Scope == "" || s.Worker <= 0 {
		return false
	}
	seen := make(map[string]bool, len(s.Accepted))
	for _, fact := range s.Accepted {
		if !fact.validFor(s.Scope, s.Worker) || seen[fact.Origin.Action] {
			return false
		}
		seen[fact.Origin.Action] = true
	}
	return true
}

func (f workerOrderFact) validFor(scope string, worker control.ThreadID) bool {
	return f.Origin.Scope == scope && f.Worker == worker &&
		f.Origin.Thread > 0 && f.Origin.Turn != "" && f.Origin.Action != "" &&
		f.Approved && f.Confirmed &&
		(f.Kind == workerOrderStart || f.Kind == workerOrderSend) &&
		(f.Provenance == workerOrderClean || f.Provenance == workerOrderOutside)
}
