// Package reviewrequest reduces supplied review facts into intents. It performs
// no verification, I/O or review execution and is deliberately not wired in.
package reviewrequest

// Vendor is an authoritative author attribution supplied by the caller.
// VendorA is the policy vendor whose review route requires the supplied secret
// fact. VendorB is the other approved vendor. The caller must map real adapters
// to these fixed policy roles; unknown vendors must not be mapped to VendorB.
type Vendor string

const (
	VendorA Vendor = "vendor-a"
	VendorB Vendor = "vendor-b"
)

type Route string

const (
	ReviewA               Route = "vendor-a"
	ReviewB               Route = "vendor-b"
	IndependentSameVendor Route = "independent-same-vendor"
)

type Event string

const (
	Ready               Event = "ready"
	ControlledRerequest Event = "controlled-rerequest"
)

// Binding identifies an exact authoritative author decision, not just a SHA.
// Revision must change if the authoritative attribution changes.
type Binding struct {
	Head     string
	Vendor   Vendor
	Revision uint64
}

// Facts must be freshly established by the caller for this repository/PR.
// False includes unknown. SecretAvailable is a supplied fact, never a probe.
// The caller owns authorization of events, storage, and atomic consumption of
// returned state with eventual requests. Separate authority/provider gates stay
// with the caller; a successful ordinary review does not discharge those gates.
type Facts struct {
	Binding         Binding
	Fresh           bool
	Ready           bool
	SameRepository  bool
	SecretAvailable bool
}

type Request struct {
	ID      string
	Binding Binding
	Event   Event
}

type Outcome string

const (
	Pending        Outcome = "pending"
	Succeeded      Outcome = "succeeded"
	Failed         Outcome = "failed"
	QuotaExhausted Outcome = "quota-exhausted"
)

// Receipt records one exact intent and its supplied result. QuotaExhausted is
// valid only when the caller established actual exhaustion, not a generic error.
type Receipt struct {
	Request Request
	Route   Route
	Outcome Outcome
}

type State struct {
	Receipts []Receipt
	// Suppressed retains distinct event identities deduplicated while another
	// request for the binding was pending or successful. They remain consumed
	// even if that other request subsequently fails.
	Suppressed []Request
}

type Decision struct {
	Intent   *Receipt
	Accepted bool // exact-current-head successful ordinary review evidence only
	Replay   bool
	Reason   string
}

func eligible(f Facts) bool {
	return f.Fresh && f.Ready && f.SameRepository && f.Binding.Head != "" &&
		f.Binding.Revision > 0 && (f.Binding.Vendor == VendorA || f.Binding.Vendor == VendorB)
}

func primary(b Binding) Route {
	if b.Vendor == VendorA {
		return ReviewB
	}
	return ReviewA
}

// ReduceRequest consumes an authorized normalized event. An outstanding or
// successful head deduplicates even with another request ID. A failed head may
// be retried only through a new controlled re-request. Histories must be retained
// across retries/restarts and scoped to one PR; absence is not proof of novelty.
func ReduceRequest(s State, f Facts, r Request) (State, Decision) {
	if !eligible(f) || r.Binding != f.Binding || r.ID == "" ||
		(r.Event != Ready && r.Event != ControlledRerequest) ||
		(primary(r.Binding) == ReviewA && !f.SecretAvailable) {
		return s, Decision{Reason: "ineligible request facts or event"}
	}
	for _, prior := range s.Suppressed {
		if prior.ID == r.ID {
			if prior != r {
				return s, Decision{Reason: "conflicting request identity"}
			}
			return s, Decision{Replay: true}
		}
	}
	for _, prior := range s.Receipts {
		if prior.Request.ID == r.ID {
			if prior.Request != r {
				return s, Decision{Reason: "conflicting request identity"}
			}
			return s, Decision{Replay: true}
		}
	}
	seenHead := false
	for _, prior := range s.Receipts {
		if prior.Request.Binding == r.Binding {
			seenHead = true
			if prior.Outcome == Pending || prior.Outcome == Succeeded {
				next := s
				next.Suppressed = append(append([]Request(nil), s.Suppressed...), r)
				return next, Decision{Replay: true}
			}
		}
	}
	if seenHead && r.Event != ControlledRerequest {
		return s, Decision{Reason: "retry requires controlled re-request"}
	}
	receipt := Receipt{Request: r, Route: primary(r.Binding), Outcome: Pending}
	next := s
	next.Receipts = append(append([]Receipt(nil), s.Receipts...), receipt)
	return next, Decision{Intent: &receipt}
}

// ReduceResult accepts only a result for an existing exact pending intent and a
// still-eligible binding. Changed heads, attribution, drafts and unknown facts
// never count as success. Only established quota exhaustion on the other-vendor
// route records a fresh independent same-vendor fallback intent. No paid fallback
// or provider execution is authorized here. Results must be normalized by the
// caller; arbitrary errors are Failed, never QuotaExhausted.
func ReduceResult(s State, f Facts, result Receipt) (State, Decision) {
	if !eligible(f) || result.Request.Binding != f.Binding ||
		(result.Route == ReviewA && !f.SecretAvailable) ||
		(result.Outcome != Succeeded && result.Outcome != Failed && result.Outcome != QuotaExhausted) {
		return s, Decision{Reason: "ineligible or stale result"}
	}
	for i, prior := range s.Receipts {
		if prior.Request != result.Request || prior.Route != result.Route {
			continue
		}
		if prior.Outcome != Pending {
			return s, Decision{Replay: prior == result, Reason: "result already recorded"}
		}
		next := s
		next.Receipts = append([]Receipt(nil), s.Receipts...)
		next.Receipts[i] = result
		d := Decision{Accepted: result.Outcome == Succeeded}
		if result.Outcome == QuotaExhausted && result.Route == primary(f.Binding) {
			fallback := Receipt{Request: result.Request, Route: IndependentSameVendor, Outcome: Pending}
			next.Receipts = append(next.Receipts, fallback)
			d.Intent = &fallback
		}
		return next, d
	}
	return s, Decision{Reason: "no exact pending intent"}
}
