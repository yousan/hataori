package slack

import (
	"context"
	"errors"
	"time"
)

type pacedCallKind uint8

const (
	pacedWrite pacedCallKind = iota
	pacedRead
)

type pacedCallState uint8

const (
	pacedUncertain pacedCallState = iota
	pacedSucceeded
	pacedNotApplied
	pacedRateLimited
)

// pacedAttempt is normalized evidence, not an HTTP response. RateLimited
// means a confirmed rejection without application, with a positive Retry-After.
// NotApplied requires independent evidence that this attempt had no effect.
// A missing/unknown outcome is uncertain, including for a nil error.
type pacedAttempt struct {
	state      pacedCallState
	retryAfter time.Duration
}

type pacedCallResult struct {
	attempt  pacedAttempt
	attempts int
}

// The workspace pacer implements this seam; tests can also control admission.
type pacedAdmission interface {
	wait(context.Context, string, string) error
	retryAfter(string, time.Duration)
}

var (
	errPacedUncertain   = errors.New("slack: paced call outcome is uncertain")
	errPacedNotApplied  = errors.New("slack: paced call was not applied")
	errPacedRateLimited = errors.New("slack: paced call was rate limited")
	errPacedInvalid     = errors.New("slack: invalid paced call input or outcome")
)

// callPaced executes inline with a caller-supplied attempt limit. Each initial
// call and safe retry obtains fresh admission from the same workspace pacer
// using these exact keys. Channel is the shared channel key for posts (not a
// thread key), or empty for methods without channel pacing, as for pacer.wait.
// Callbacks must return normally and honor ctx when blocking.
//
// pacedRead is an explicit promise that the operation has no write effects.
// Writes retry only confirmed non-applied or rate-limited attempts. Uncertain
// writes stop even if their error might normally be considered transient; their
// caller must reconcile before attempting another write. A success with an
// error is uncertain. This helper performs no parsing or autonomous retries
// after returning, and does not establish provider-level delivery guarantees.
func callPaced(ctx context.Context, admission pacedAdmission, channel, method string, kind pacedCallKind, maxAttempts int, callback func(context.Context) (pacedAttempt, error)) (pacedCallResult, error) {
	var result pacedCallResult
	if admission == nil || method == "" || maxAttempts <= 0 || callback == nil || (kind != pacedWrite && kind != pacedRead) {
		return result, errPacedInvalid
	}
	for result.attempts < maxAttempts {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if err := admission.wait(ctx, channel, method); err != nil {
			return result, err
		}
		if err := ctx.Err(); err != nil {
			return result, err
		}
		attempt, err := callback(ctx)
		result.attempts++
		if attempt.state == pacedSucceeded && err != nil {
			attempt = pacedAttempt{state: pacedUncertain}
		}
		result.attempt = attempt
		switch attempt.state {
		case pacedSucceeded:
			return result, nil
		case pacedRateLimited:
			if attempt.retryAfter <= 0 {
				return result, errPacedInvalid
			}
			// Publish even on the last attempt: other calls share this method's
			// cooldown and must not bypass a confirmed Retry-After.
			admission.retryAfter(method, attempt.retryAfter)
			if err == nil {
				err = errPacedRateLimited
			}
		case pacedNotApplied:
			if err == nil {
				err = errPacedNotApplied
			}
		case pacedUncertain:
			if err == nil {
				err = errPacedUncertain
			}
			if kind == pacedWrite {
				return result, err
			}
		default:
			return result, errPacedInvalid
		}
		if result.attempts == maxAttempts {
			return result, err
		}
	}
	panic("unreachable: positive attempt limit required")
}
