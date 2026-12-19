package slack

import (
	"context"
	"errors"
	"strings"
)

var (
	errConnectionIdentityCallbacks = errors.New("slack: connection identity: callbacks required")
	errConnectionIdentityHelloRead = errors.New("slack: connection identity: hello not read")
)

// connectionIdentityGate verifies one attempt's auth.test response before
// reading and binding one hello, then announces readiness once with only those
// verified observations. expectedApp is supplied independently by the caller;
// auth.test supplies no app identity. No observations survive this invocation.
//
// Callbacks own credentials, transport and closing the connection, and must
// honor ctx during their work. This helper opens no connection, dispatches no
// inbound message or ACK, and grants no inbound authority or app-token proof.
func connectionIdentityGate(ctx context.Context, settings Settings, expectedApp string,
	authenticate func(context.Context) authTestResponse,
	readHello func(context.Context) ([]byte, error),
	ready func(context.Context, authIdentity, socketHelloFacts),
) error {
	if strings.TrimSpace(settings.TeamID) == "" || strings.TrimSpace(settings.BotID) == "" {
		return errAuthIdentityConfig
	}
	if strings.TrimSpace(expectedApp) == "" {
		return errSocketHelloExpectationMissing
	}
	if authenticate == nil || readHello == nil || ready == nil {
		return errConnectionIdentityCallbacks
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	resp := authenticate(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	identity, err := verifyAuthIdentity(settings, resp)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil {
		// Preserve only fixed categories and standard cancellation causes,
		// not response details or arbitrary callback error wrappers.
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
			if errors.Is(err, cause) {
				return errors.Join(errAuthIdentityRejected, cause)
			}
		}
		return errAuthIdentityRejected
	}
	hello, err := readHello(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil {
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
			if errors.Is(err, cause) {
				return errors.Join(errConnectionIdentityHelloRead, cause)
			}
		}
		return errConnectionIdentityHelloRead
	}
	facts, err := bindSocketHelloApp(expectedApp, hello)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil {
		return err
	}
	ready(ctx, identity, facts)
	return nil
}
