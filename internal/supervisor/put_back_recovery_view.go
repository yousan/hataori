package supervisor

import (
	"encoding/hex"
	"strings"
)

type putBackRecoveryInventoryStatus string

const (
	putBackRecoveryInventoryComplete    putBackRecoveryInventoryStatus = "complete"
	putBackRecoveryInventoryIncomplete  putBackRecoveryInventoryStatus = "incomplete"
	putBackRecoveryInventoryRefused     putBackRecoveryInventoryStatus = "refused"
	putBackRecoveryInventoryUnavailable putBackRecoveryInventoryStatus = "unavailable"
)

// putBackRecoveryAttempt is an application-owned observation, not evidence read
// from an attempt directory. Evidence and Identity name the supplied outcome's
// preparation and attempt exactly. Keep a preceding retained/uncertain attempt
// here until separately authorized reconciliation; an ordinary retry's result
// must not replace it, including a retry that returned no new attempt identity.
type putBackRecoveryAttempt struct {
	Evidence putBackInventoryEntry
	Identity string
	Result   putBackRestoreResult
}

type putBackRecoveryView struct {
	Inventory              putBackRecoveryInventoryStatus
	Entries                []putBackInventoryEntry
	Attempt                string               // bounded supplied locator, not certified by the scan
	Outcome                putBackRestoreStatus // "unknown" when no bounded outcome can be established
	ReconciliationRequired bool
}

// projectPutBackRecovery is an unwired, read-only projection of a trusted scan
// for one authenticated scope and an optional supplied attempt. It performs no
// I/O and includes no content. Incomplete scans still carry verified entries;
// refused/unavailable scans carry none. Snapshot versions preserve absence (an
// empty version) separately from the hash of an existing empty file.
//
// Neither an empty inventory nor any outcome grants retry, re-preparation, link
// adoption, deletion or restoration authority. A restored outcome describes only
// the supplied primitive result, never reconciliation of preceding attempts or
// historical metadata. Existing source-parent and daemon-owned 0600 restoration
// limits remain unchanged.
func projectPutBackRecovery(scope string, inventory *putBackInventoryResult, attempt *putBackRecoveryAttempt) putBackRecoveryView {
	view := putBackRecoveryView{Inventory: putBackRecoveryInventoryUnavailable, Outcome: "unknown"}
	// Observed risk comes from the supplied facts alone and is computed before
	// any refusal, so an invalid scope, foreign evidence or contradictory claim
	// never reads as a clean primitive refusal. A restored claim counts as risk
	// until the exact-match success path below accepts it. Mutated=false is
	// never evidence that a syscall did not execute.
	if attempt != nil {
		r := attempt.Result
		view.ReconciliationRequired = r.Status == putBackRestoreUncertain ||
			r.Status == putBackRestoreRecoveryRequired || r.Status == putBackRestoreRestored ||
			r.RetentionLinked || r.Mutated
	}
	if !(snapshotBinding{Scope: scope, Path: "recovery"}).valid() {
		view.Inventory, view.Outcome = putBackRecoveryInventoryRefused, putBackRestoreRefused
		return view
	}
	if inventory != nil {
		view.Inventory = putBackRecoveryInventoryRefused
		if len(inventory.Entries) <= 4096 {
			switch inventory.Status {
			case putBackInventoryComplete, putBackInventoryIncomplete:
				view.Inventory = putBackRecoveryInventoryStatus(inventory.Status)
				view.Entries = append([]putBackInventoryEntry(nil), inventory.Entries...)
				for _, entry := range view.Entries {
					if !putBackRecoveryEvidenceInScope(scope, entry) {
						view.Inventory, view.Entries = putBackRecoveryInventoryRefused, nil
						break
					}
				}
			}
		}
	}
	if attempt == nil {
		return view
	}
	if attempt.Evidence.Preparation.binding.Original.Scope != scope {
		view.Outcome = putBackRestoreRefused
		return view
	}
	result := attempt.Result
	if !putBackRecoveryEvidenceInScope(scope, attempt.Evidence) {
		view.Outcome = putBackRestoreRefused
		return view
	}
	// Both identities come from the same caller, so this only catches
	// normalization slips; it does not prove the attempt belongs to this
	// preparation.
	if attempt.Identity != result.Attempt || !putBackRecoveryAttemptIdentity(attempt.Identity) {
		view.Outcome = putBackRestoreRefused
		return view
	}
	// Preserve the preceding same-scope locator even when this scan cannot
	// verify its preparation. It grants no authority and is not an inventory
	// entry. Exact scan matching is still mandatory for the outcome below.
	view.Attempt = attempt.Identity
	matched := false
	for _, entry := range view.Entries {
		if entry == attempt.Evidence {
			matched = true
			break
		}
	}
	if !matched {
		view.Outcome = putBackRestoreRefused
		return view
	}
	switch result.Status {
	case putBackRestoreRestored:
		view.Outcome = putBackRestoreRefused
		if putBackRecoverySuccessShape(attempt.Evidence, result) {
			view.Outcome = putBackRestoreRestored
			view.ReconciliationRequired = false
		}
	case putBackRestoreRefused, putBackRestoreUncertain, putBackRestoreRecoveryRequired:
		view.Outcome = result.Status
	}
	return view
}

// This validates supplied bindings only, not persisted evidence. Inventory
// entries must still originate from scan; supplied attempts are normalized
// application facts associated with the independently authenticated scope.
func putBackRecoveryEvidenceInScope(scope string, entry putBackInventoryEntry) bool {
	b := entry.Preparation.binding
	return b.valid() && b.Original.Scope == scope && b.Original == entry.Original.binding &&
		b.OriginalDigest == entry.Original.digest && heldContentHashValid(entry.Preparation.digest) &&
		entry.Displaced.binding == (snapshotBinding{scope, b.Original.Path, b.Current}) && heldContentHashValid(entry.Displaced.digest)
}

func putBackRecoverySuccessShape(entry putBackInventoryEntry, result putBackRestoreResult) bool {
	originalAbsent, displacedAbsent := entry.Original.binding.Version == "", entry.Displaced.binding.Version == ""
	if originalAbsent && displacedAbsent {
		return result.Attempt == "" && !result.Mutated && !result.RetentionLinked
	}
	return result.Attempt != "" && result.Mutated && result.RetentionLinked == !displacedAbsent
}

func putBackRecoveryAttemptIdentity(identity string) bool {
	// Some refused, already-restored and retry results have no new attempt.
	if identity == "" {
		return true
	}
	if len(identity) != len("restore-")+32 || !strings.HasPrefix(identity, "restore-") {
		return false
	}
	part := strings.TrimPrefix(identity, "restore-")
	_, err := hex.DecodeString(part)
	return err == nil && strings.ToLower(part) == part
}
