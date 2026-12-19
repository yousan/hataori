package reviewauthor

import (
	"context"
	"errors"

	"github.com/yousan/hataori/internal/forge"
)

var ErrChanged = errors.New("author source or PR changed during reconciliation; no routing receipt issued")
var ErrReady = errors.New("author label disagrees on a ready PR; return it to draft before reconciling")
var ErrRemote = errors.New("author label operation failed or has an unknown outcome; inspect the exact head before retrying")

// Labels exposes only one fixed label, not arbitrary forge writes. Implementors
// must add/delete just that label, preserving every unrelated label.
type Labels interface {
	Pull(context.Context, string, int) (Pull, error)
	ClaudeLabel(context.Context, string, int, bool) error
}

type Request struct {
	Repository string
	Pull       int
	Head       string
}

// Sync reconciles a draft's author label from owner-selected recorded metadata.
// A ready PR can only be observed when its label already agrees. The owner
// serializes this with readiness/re-request and retains the returned head.
// No label is an atomic or lasting head binding: callers must reject stale
// receipts, including a head/source change immediately after this observation.
func Sync(ctx context.Context, request Request, source func(context.Context) (Source, error), checkout func(context.Context, Source) (Checkout, error), remote Labels) (Receipt, error) {
	if _, err := forge.ParseRepo(request.Repository); err != nil || request.Pull <= 0 || !fullSHA.MatchString(request.Head) {
		return Receipt{}, ErrBinding
	}
	observe := func() (Source, Receipt, Pull, error) {
		s, err := source(ctx)
		if err != nil {
			return Source{}, Receipt{}, Pull{}, ErrSource
		}
		c, err := checkout(ctx, s)
		if err != nil {
			return Source{}, Receipt{}, Pull{}, ErrBinding
		}
		p, err := remote.Pull(ctx, request.Repository, request.Pull)
		if err != nil {
			return Source{}, Receipt{}, Pull{}, ErrRemote
		}
		r, err := Bind(s, c, p, request.Repository, request.Pull, request.Head)
		return s, r, p, err
	}
	before, receipt, p, err := observe()
	if err != nil {
		return Receipt{}, err
	}
	if p.HasClaudeLabel() != receipt.ClaudeLabel {
		if !p.Draft {
			return Receipt{}, ErrReady
		}
		// Fresh source/head/label observation immediately precedes the one
		// possible mutation. Unknown writes are never automatically repeated.
		fresh, r, current, err := observe()
		if err != nil || fresh != before || r != receipt || !current.Draft {
			return Receipt{}, ErrChanged
		}
		if current.HasClaudeLabel() != receipt.ClaudeLabel {
			if err := remote.ClaudeLabel(ctx, request.Repository, request.Pull, receipt.ClaudeLabel); err != nil {
				return Receipt{}, ErrRemote
			}
		}
	}
	after, r, now, err := observe()
	if err != nil || after != before || r != receipt || now.Draft != p.Draft || now.HasClaudeLabel() != receipt.ClaudeLabel {
		return Receipt{}, ErrChanged
	}
	return receipt, nil
}
