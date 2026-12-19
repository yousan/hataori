package supervisor

import (
	"encoding/hex"
	"strings"
)

// heldContentRequest describes the exact content shown by one request. Revision
// increases for every replacement request for this scope/path, even if the bytes
// return to a previous version. Identity is the (ID, Revision) pair. A press
// must carry both displayed values; never fill its revision from current state.
type heldContentRequest struct {
	ID            string
	Revision      uint64
	Scope         string
	Path          string
	DisplayedHash string
}

// heldFreshnessState is supplied history, not a store. The caller must retain
// consumed identities and establish the authoritative latest Current request.
// Replacing Current, persistence and serialization with concurrent observations
// are caller obligations. Losing this history would lose replay protection.
type heldFreshnessState struct {
	Current  heldContentRequest
	Consumed []heldContentRequest
}

// heldContentObservation must come from the caller's authoritative observation
// of the bound file. Unknown or missing content has no usable SHA-256 hash;
// an existing empty file has the normal SHA-256 hash of empty bytes.
type heldContentObservation struct {
	Scope string
	Path  string
	Hash  string
}

type heldFreshnessResult string

const (
	heldContentRefused heldFreshnessResult = "refused"
	heldContentStale   heldFreshnessResult = "stale"
	heldContentReplay  heldFreshnessResult = "replay"
	heldContentFresh   heldFreshnessResult = "fresh"
)

// reduceHeldFreshness consumes an exact current request once, solely as a
// content-freshness fact. Fresh does NOT authorize the presser, approve content,
// release a file, clear a mark or attest that content remains current afterward.
// The caller must authenticate and authorize the person, prove complete literal
// display, and serialize observation/consumption with any eventual operation.
// Replay describes consumed identity regardless of the later observation.
// All non-fresh results return the supplied state unchanged. A fresh result
// owns its history slice so later reductions cannot mutate an earlier state.
func reduceHeldFreshness(state heldFreshnessState, request heldContentRequest, observed heldContentObservation) (heldFreshnessState, heldFreshnessResult) {
	if !state.valid() || !request.valid() || request.Scope != state.Current.Scope || request.Path != state.Current.Path {
		return state, heldContentRefused
	}
	for _, prior := range state.Consumed {
		if prior.ID == request.ID && prior.Revision == request.Revision {
			if prior != request {
				return state, heldContentRefused
			}
			return state, heldContentReplay
		}
	}
	if request != state.Current {
		return state, heldContentRefused
	}
	if observed.Scope != request.Scope || observed.Path != request.Path {
		return state, heldContentRefused
	}
	if !heldContentHashValid(observed.Hash) || observed.Hash != request.DisplayedHash {
		return state, heldContentStale
	}
	next := state
	next.Consumed = append(append([]heldContentRequest(nil), state.Consumed...), request)
	return next, heldContentFresh
}

func (r heldContentRequest) valid() bool {
	if r.ID == "" || r.Revision == 0 || r.Scope == "" || !heldContentHashValid(r.DisplayedHash) {
		return false
	}
	_, err := filePath(r.Path)
	return err == nil
}

func (s heldFreshnessState) valid() bool {
	if !s.Current.valid() {
		return false
	}
	revisions := make(map[uint64]bool, len(s.Consumed))
	for _, prior := range s.Consumed {
		if !prior.valid() || prior.Scope != s.Current.Scope || prior.Path != s.Current.Path || prior.Revision > s.Current.Revision || revisions[prior.Revision] {
			return false
		}
		if prior.Revision == s.Current.Revision && prior != s.Current {
			return false
		}
		revisions[prior.Revision] = true
	}
	return true
}

func heldContentHashValid(hash string) bool {
	raw, err := hex.DecodeString(hash)
	return err == nil && len(raw) == 32 && strings.ToLower(hash) == hash
}
