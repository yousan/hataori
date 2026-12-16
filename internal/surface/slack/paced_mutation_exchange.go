package slack

import "context"

// exchangePacedMessageMutation validates the entire request before obtaining
// admission from the workspace's shared pacer, then executes the existing
// exact-message exchange once. Mutations use method pacing only; channel
// intervals are reserved for posts. Keep admission across calls/reconnects.
//
// This seam exposes no retries or normalized no-effect evidence. A wire failure,
// including an alleged rate limit, cannot prove non-application. Every exchange
// error retains the existing reconciliation requirement; a confirmed deletion
// of an already-gone message remains successful. No HTTP/SDK behavior or real
// Slack retry guarantee is established here.
func exchangePacedMessageMutation(ctx context.Context, admission pacedAdmission, req messageMutationRequest, exchange messageMutationExchange) error {
	if admission == nil || exchange == nil {
		return errPacedInvalid
	}
	wire, err := encodeMessageMutationRequest(req)
	if err != nil {
		return err
	}
	_, err = callPaced(ctx, admission, "", wire.method, pacedWrite, 1, func(ctx context.Context) (pacedAttempt, error) {
		if err := exchangeMessageMutation(ctx, req, exchange); err != nil {
			return pacedAttempt{state: pacedUncertain}, err
		}
		return pacedAttempt{state: pacedSucceeded}, nil
	})
	return err
}
