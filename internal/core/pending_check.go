package core

import (
	"database/sql"
	"errors"
	"fmt"
)

// ErrPendingCheckFailed means the authority of a queued input could not be
// read, not that it was refused. It classifies as ErrMachineUnchecked, so the
// runner keeps the row queued and checks it again instead of withdrawing it.
var ErrPendingCheckFailed = fmt.Errorf("queued input authority could not be checked: %w", ErrMachineUnchecked)

// readFailure marks the error of a store read that failed: the read decided
// nothing. It keeps the read's own message and unwraps to it.
type readFailure struct{ error }

func (e readFailure) Unwrap() error { return e.error }

// readFailed marks err, the error of a store read whose failure decides
// nothing. No row is an answer, not a failure, and stays unmarked.
func readFailed(err error) error {
	if err == nil || errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return readFailure{err}
}

// isReadFailure reports whether err says only that a marked store read
// failed. A decided refusal or a hidden thread is never one, whatever it wraps.
func isReadFailure(err error) bool {
	var r readFailure
	return errors.As(err, &r) && !errors.Is(err, ErrForbidden) && !errors.Is(err, ErrNotFound)
}

// IsReadFailure reports whether err says only that a store read failed. Such
// a read decided nothing: the caller keeps the record and tries it again.
func IsReadFailure(err error) bool { return isReadFailure(err) }

// pendingCheckFailed classifies the error of a read RevalidatePending makes
// itself: every failure of such a read is undecided. A missing row has
// nothing left to keep, and a decision stays what it is.
func pendingCheckFailed(err error) error {
	if err == nil || errors.Is(err, ErrForbidden) || errors.Is(err, ErrNotFound) || errors.Is(err, ErrMachineUnchecked) || errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return errors.Join(ErrPendingCheckFailed, err)
}

// pendingReadFailed classifies the error of an authority helper that both
// reads and decides: only its marked read failures are undecided. Any other
// error stays the refusal it is, so an unknown failure still fails closed.
func pendingReadFailed(err error) error {
	if isReadFailure(err) && !errors.Is(err, ErrMachineUnchecked) {
		return errors.Join(ErrPendingCheckFailed, err)
	}
	return err
}
