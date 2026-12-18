package slack

import (
	"context"
	"errors"
)

// errPacedDirectOpenUncertain is fixed text: it never carries the callback's
// error text, identity or returned conversation.
var errPacedDirectOpenUncertain = errors.New("slack: paced direct open outcome is unconfirmed")

// newPacedDirectOpener composes directOpener with the workspace's shared
// pacer. Keep admission across calls/reconnects. Each callback invocation
// first obtains method admission for conversations.open (no channel interval)
// and runs only once admitted. An exact confirmed binding is reused by
// directOpener without another callback or admission.
//
// The callback has the directOpenCallback contract and supplies normalized
// facts only. Opening a conversation may have effects, so it is paced as a
// write with one attempt: refused or cancelled admission invokes nothing, and
// an error or an unconfirmed result is uncertain. An uncertain outcome is
// returned as fixed text without the callback's result, so directOpener caches
// nothing, and it is never retried here; only a later explicit open invokes
// the callback again. This adds no wire decoding, Retry-After evidence or
// provider delivery guarantee.
func newPacedDirectOpener(workspace string, admission pacedAdmission, callback directOpenCallback) (*directOpener, error) {
	if admission == nil || callback == nil {
		return nil, errPacedInvalid
	}
	return newDirectOpener(workspace, func(ctx context.Context, id directOpenIdentity) (directOpenResult, error) {
		var opened directOpenResult
		_, err := callPaced(ctx, admission, "", directOpenWireMethod, pacedWrite, 1, func(ctx context.Context) (pacedAttempt, error) {
			result, err := callback(ctx, id)
			if err != nil || !result.Confirmed {
				return pacedAttempt{state: pacedUncertain}, errPacedDirectOpenUncertain
			}
			opened = result
			return pacedAttempt{state: pacedSucceeded}, nil
		})
		if errors.Is(err, errPacedDirectOpenUncertain) {
			// Keep cancellation observable without exposing callback text.
			if ctxErr := ctx.Err(); ctxErr != nil {
				return directOpenResult{}, errors.Join(errPacedDirectOpenUncertain, ctxErr)
			}
		}
		if err != nil {
			return directOpenResult{}, err
		}
		return opened, nil
	})
}
