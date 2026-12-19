package control

import "context"

// BlockedStartCloser is an in-process capability for a blocked-start choice.
// It checks the expected session and trust-blocked failure atomically with the
// close. It is deliberately separate from API and the control socket protocol:
// callers without this capability must refuse, never fall back to CloseThread.
// The caller needs the same authority as CloseThread (OpClose and scope access).
type BlockedStartCloser interface {
	CloseBlockedStart(context.Context, ThreadID, int64) error
}
