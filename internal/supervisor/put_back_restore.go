package supervisor

import "os"

const errPutBackRestore = refusal("the prepared put-back restoration cannot be verified; retain its recovery evidence")
const putBackRestoreDirectory = "supervisor-put-back-restores"

type putBackRestoreStatus string

const (
	putBackRestoreRefused          putBackRestoreStatus = "refused"
	putBackRestoreRestored         putBackRestoreStatus = "restored"
	putBackRestoreUncertain        putBackRestoreStatus = "uncertain"
	putBackRestoreRecoveryRequired putBackRestoreStatus = "recovery-required"
)

// Attempt is a private recovery directory name, never a cleanup instruction.
// Uncertain means a namespace mutation was attempted but its final state or
// durability could not be certified. Never retry, roll back or discard evidence
// by guess, including when the syscall returned an error.
// Recovery-required means a retention link may have been created, or extra
// live links were observed. Automatic retries (even after re-preparation) stay
// blocked: operator reconciliation is required, not link removal or adoption
// by this primitive. Attempt identifies this call's evidence when available;
// a retry may have no Attempt and must retain the preceding recovery identity.
type putBackRestoreResult struct {
	Status          putBackRestoreStatus
	Attempt         string
	Mutated         bool // a successful syscall was observed; false does not prove non-execution
	RetentionLinked bool // this call observed successful link creation, separate from rename
}

// putBackRestore is an unwired Linux primitive, not an approval operation.
// The caller must authenticate scope/path and approval, supply the exact current
// preparation, and provide a synchronous boundary calling its function exactly
// once while serializing ALL source/state writers (including open descriptors
// and parent namespace changes). Roots remain daemon-owned as for preparation;
// hostile same-UID code is not isolated by permissions or advisory locks.
// Observed violations refuse or return uncertain while retaining all inodes.
//
// Both prepared snapshots and every attempt are retained. The primitive never
// unlinks, truncates, rolls back or garbage-collects recovery evidence. Live
// release/Put back, human authorization and all parent gates remain unwired.
// Existing source parents are required. Restoring bytes into absence creates
// daemon-owned 0600 access; snapshots do not preserve the original file's mode.
type putBackRestore struct {
	preparations *putBackPreparations
	serialize    func(func() error) error
	hook         func(string) error
	syncFn       func(*os.File) error
	renameFn     func(int, string, int, string, uint) error
	linkFn       func(int, string, int, string, int) error
}

func (r *putBackRestore) restore(source *os.Root, ref putBackRef, original snapshotRef, scope string, w placing, current string) (putBackRestoreResult, error) {
	result := putBackRestoreResult{Status: putBackRestoreRefused}
	if r == nil || r.serialize == nil || source == nil || r.preparations == nil || r.preparations.snapshots == nil || r.preparations.snapshots.state == nil {
		return result, errPutBackRestore
	}
	calls := 0
	var operationErr error
	err := r.serialize(func() error {
		calls++
		if calls != 1 {
			return errPutBackRestore
		}
		result, operationErr = r.restoreLocked(source, ref, original, scope, w, current)
		return operationErr
	})
	if calls != 1 || err != nil || operationErr != nil {
		if result.Mutated || result.Status == putBackRestoreUncertain {
			result.Status = putBackRestoreUncertain
		} else if result.Status != putBackRestoreRecoveryRequired {
			result.Status = putBackRestoreRefused
		}
		return result, errPutBackRestore
	}
	return result, nil
}

func (r *putBackRestore) step(at string) error {
	if r.hook != nil {
		return r.hook(at)
	}
	return nil
}

func (r *putBackRestore) sync(f *os.File) error {
	if r.syncFn != nil {
		return r.syncFn(f)
	}
	return f.Sync()
}
