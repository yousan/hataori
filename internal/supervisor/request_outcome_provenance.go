package supervisor

import (
	"errors"
	"slices"
	"strings"

	"github.com/yousan/hataori/internal/control"
)

type requestProvenanceKind string

const (
	requestProvenanceProposal  requestProvenanceKind = "proposal"
	requestProvenanceInterrupt requestProvenanceKind = "interrupt"
)

// requestProducer binds a request identity to its creating turn. Provenance is
// an explicit, effective fact about that turn, never a current conversation
// lookup. An outcome must carry this exact binding, even after replacement.
type requestProducer struct {
	Scope      string
	ID         control.RequestID
	Kind       requestProvenanceKind
	Origin     WakeOrigin
	Provenance WakeProvenance
}

type requestCreation struct {
	Producer requestProducer
	Text     string
}

type requestTerminalKind string

const (
	requestTerminalAllowed   requestTerminalKind = "allowed"
	requestTerminalDenied    requestTerminalKind = "denied"
	requestTerminalCancelled requestTerminalKind = "cancelled"
	requestTerminalFailed    requestTerminalKind = "failed"
)

// These are normalized facts, not wire events or a decoder. Allowed records a
// supplied outcome only; this helper grants no authority to execute an action.
type requestTerminalOutcome struct {
	Producer requestProducer
	Kind     requestTerminalKind
	Text     string
}

type requestOutcomeRecord struct {
	Creation requestCreation
	Outcome  *requestTerminalOutcome
}

// The caller retains this private state, serializes concurrent reductions, and
// supplies authoritative facts. Every creation, including clean ones, must
// survive reload to detect ID reuse. There is no clear/expiry operation here.
type requestOutcomeHistory struct {
	Scope    string
	Requests []requestOutcomeRecord
}

type requestOutcomeReduction string

const (
	requestOutcomeRefused  requestOutcomeReduction = "refused"
	requestOutcomeReplay   requestOutcomeReduction = "replay"
	requestOutcomeRecorded requestOutcomeReduction = "recorded"
)

func reduceRequestCreation(state requestOutcomeHistory, creation requestCreation) (requestOutcomeHistory, requestOutcomeReduction) {
	if !state.valid() || !creation.Producer.validFor(state.Scope) {
		return state, requestOutcomeRefused
	}
	for _, prior := range state.Requests {
		if prior.Creation.Producer.ID == creation.Producer.ID {
			if prior.Creation == creation {
				return state, requestOutcomeReplay
			}
			return state, requestOutcomeRefused
		}
	}
	next := state.clone()
	next.Requests = append(next.Requests, requestOutcomeRecord{Creation: creation})
	slices.SortFunc(next.Requests, func(a, b requestOutcomeRecord) int {
		return strings.Compare(string(a.Creation.Producer.ID), string(b.Creation.Producer.ID))
	})
	if !next.valid() {
		return state, requestOutcomeRefused
	}
	return next, requestOutcomeRecorded
}

func reduceRequestOutcome(state requestOutcomeHistory, outcome requestTerminalOutcome) (requestOutcomeHistory, requestOutcomeReduction) {
	if !state.valid() || !outcome.validFor(state.Scope) {
		return state, requestOutcomeRefused
	}
	for i, prior := range state.Requests {
		if prior.Creation.Producer.ID != outcome.Producer.ID {
			continue
		}
		if prior.Creation.Producer != outcome.Producer {
			return state, requestOutcomeRefused
		}
		if prior.Outcome != nil {
			if *prior.Outcome == outcome {
				return state, requestOutcomeReplay
			}
			return state, requestOutcomeRefused
		}
		next := state.clone()
		next.Requests[i].Outcome = &outcome
		return next, requestOutcomeRecorded
	}
	return state, requestOutcomeRefused
}

// outcomeWake supplies attribution to the existing partitioner, not permission
// to deliver either retained text or a wake. The caller independently resolves
// the event identity and authorized destination. No current conversation enters
// this projection; outcome text keeps the creating turn's provenance.
func (s requestOutcomeHistory) outcomeWake(id control.RequestID, event WakeItemID, target control.ThreadID) (WakeItem, error) {
	if s.valid() && event.Position > 0 && target > 0 {
		for _, r := range s.Requests {
			if r.Creation.Producer.ID == id && r.Outcome != nil {
				p := r.Creation.Producer
				return WakeItem{ID: event, Origin: p.Origin, Target: target, Provenance: p.Provenance}, nil
			}
		}
	}
	return WakeItem{}, errors.New("request outcome: attribution could not be verified")
}

func (p requestProducer) validFor(scope string) bool {
	return scope != "" && p.Scope == scope && p.ID != "" && p.Origin.Thread > 0 && p.Origin.Turn > 0 &&
		(p.Kind == requestProvenanceProposal || p.Kind == requestProvenanceInterrupt) &&
		(p.Provenance == WakeClean || p.Provenance == WakeOutside)
}

func (o requestTerminalOutcome) validFor(scope string) bool {
	return o.Producer.validFor(scope) && (o.Kind == requestTerminalAllowed || o.Kind == requestTerminalDenied ||
		o.Kind == requestTerminalCancelled || o.Kind == requestTerminalFailed)
}

func (s requestOutcomeHistory) valid() bool {
	if s.Scope == "" {
		return false
	}
	seen := make(map[control.RequestID]bool)
	origins := make(map[WakeOrigin]WakeProvenance)
	for _, r := range s.Requests {
		p := r.Creation.Producer
		if !p.validFor(s.Scope) || seen[p.ID] || r.Outcome != nil &&
			(!r.Outcome.validFor(s.Scope) || r.Outcome.Producer != p) {
			return false
		}
		if provenance, ok := origins[p.Origin]; ok && provenance != p.Provenance {
			return false
		}
		seen[p.ID] = true
		origins[p.Origin] = p.Provenance
	}
	return true
}

func (s requestOutcomeHistory) clone() requestOutcomeHistory {
	s.Requests = slices.Clone(s.Requests)
	for i := range s.Requests {
		if s.Requests[i].Outcome != nil {
			outcome := *s.Requests[i].Outcome
			s.Requests[i].Outcome = &outcome
		}
	}
	return s
}
