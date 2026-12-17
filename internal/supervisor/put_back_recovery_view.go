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
	Attempt                string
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
func projectPutBackRecovery(inventory *putBackInventoryResult, attempt *putBackRecoveryAttempt) putBackRecoveryView {
	view := putBackRecoveryView{Inventory: putBackRecoveryInventoryUnavailable, Outcome: "unknown"}
	if inventory != nil {
		view.Inventory = putBackRecoveryInventoryRefused
		if len(inventory.Entries) <= 4096 {
			switch inventory.Status {
			case putBackInventoryComplete, putBackInventoryIncomplete:
				view.Inventory = putBackRecoveryInventoryStatus(inventory.Status)
				view.Entries = append([]putBackInventoryEntry(nil), inventory.Entries...)
			}
		}
	}
	if attempt == nil {
		return view
	}
	result := attempt.Result
	// These flags report observed risk even when identity matching refuses.
	// Mutated=false is never evidence that a syscall did not execute.
	view.ReconciliationRequired = result.Status == putBackRestoreUncertain ||
		result.Status == putBackRestoreRecoveryRequired || (result.RetentionLinked || result.Mutated) && result.Status != putBackRestoreRestored
	if attempt.Identity != result.Attempt || !putBackRecoveryAttemptIdentity(attempt.Identity) {
		view.Outcome = putBackRestoreRefused
		return view
	}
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
	view.Attempt = attempt.Identity
	switch result.Status {
	case putBackRestoreRefused, putBackRestoreRestored, putBackRestoreUncertain, putBackRestoreRecoveryRequired:
		view.Outcome = result.Status
	}
	return view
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
