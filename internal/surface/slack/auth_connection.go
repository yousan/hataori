package slack

import (
	"context"
	"errors"
	"strings"
)

var (
	errAuthConnectionConfig = errors.New("slack: auth connection: callbacks required")
	errAuthConnectionFailed = errors.New("slack: auth connection: connect failed")
)

// authenticateAndConnect authenticates once, verifies the captured response's
// identity, then connects once with only that verified identity. Callbacks own
// all credential access and transport; this helper reads no files and opens no
// connections. It establishes neither webhook app identity nor inbound authority.
// Both callbacks receive ctx and must honor cancellation during their own work.
func authenticateAndConnect(ctx context.Context, settings Settings,
	authenticate func(context.Context) authTestResponse,
	connect func(context.Context, authIdentity) error,
) error {
	if strings.TrimSpace(settings.TeamID) == "" || strings.TrimSpace(settings.BotID) == "" {
		return errAuthIdentityConfig
	}
	if authenticate == nil || connect == nil {
		return errAuthConnectionConfig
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
		return err
	}
	if err := connect(ctx, identity); err != nil {
		// Keep only standard context causes, never arbitrary callback text or
		// wrappers that might carry credentials or response bodies.
		for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
			if errors.Is(err, cause) {
				return errors.Join(errAuthConnectionFailed, cause)
			}
		}
		return errAuthConnectionFailed
	}
	return nil
}
