package supervisor

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/control"
)

// AttachmentDeliveryTarget names one confined conversation, including its
// daemon session and its own-conversation or wake key. A replacement conversation
// must have a different key even if the agent reuses its conversation ID.
type AttachmentDeliveryTarget struct {
	Scope        string
	Thread       control.ThreadID
	Session      int64
	Conversation string
}

// AttachmentDeliveryState contains trusted, normalized caller facts. ReadOnly
// means that the selected adapter/session's attachment reading capability has
// been verified to expose files without allowing writes. It is not inferred
// from general confinement support or a successful launch.
type AttachmentDeliveryState struct {
	Target   AttachmentDeliveryTarget
	ReadOnly bool
}

// ResolvedAttachmentDelivery is an already resolved file bound to its authorized
// destination. Authorized and Verified attest upstream admission and resolved
// file verification respectively; this helper does neither. The file must still
// be private from the agent, including directory/tool visibility, at entry.
type ResolvedAttachmentDelivery struct {
	Target     AttachmentDeliveryTarget
	File       control.InputFile
	Authorized bool
	Verified   bool
}

// AttachmentDeliveryCallbacks are trusted daemon callbacks, never session input.
// Current must observe the live target and its verified read-only capability.
// Mark returns nil only after the outside-text mark is durable for exactly the
// supplied target; refusals and uncertain writes return an error. A successful
// mark is never cleared, including when later checks or publishing fail.
// Publish is the first operation allowed to expose a path, bytes or descriptor
// to the agent. It must bind exposure atomically to the supplied target (or hold
// the caller's target lock across this entire call), refusing a concurrent target
// change. At that same first-exposure commit it must retain or revalidate the
// verified read-only capability and refuse cancellation that precedes the commit.
// A lock must protect capability changes as well as target changes. Snapshot
// checks here alone cannot close those integration races.
type AttachmentDeliveryCallbacks struct {
	Current func(context.Context) (AttachmentDeliveryState, error)
	Mark    func(context.Context, AttachmentDeliveryTarget) error
	Publish func(context.Context, AttachmentDeliveryTarget, control.InputFile) error
}

var (
	ErrAttachmentDeliveryFacts = errors.New("attachment delivery: incomplete or mismatched facts")
	ErrAttachmentDeliveryMark  = errors.New("attachment delivery: durable marking refused or failed")
)

// DeliverResolvedAttachment sequences a single unwired delivery boundary. It
// returns only an error, never a file or delivery receipt. Callback errors before
// publication are deliberately sanitized so they cannot return file locations
// or content. Publish's error is returned unchanged, without claiming delivery,
// retrying or undoing the mark. A nil result means only Publish returned nil.
//
// This does not fetch, admit, persist marks, verify real adapter confinement or
// wire live delivery. Callers retain those obligations and must not automatically
// retry an uncertain publish; cross-call idempotency is outside this helper.
func DeliverResolvedAttachment(ctx context.Context, target AttachmentDeliveryTarget, resolved ResolvedAttachmentDelivery, cb AttachmentDeliveryCallbacks) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(target.Scope) == "" || target.Thread <= 0 || target.Session <= 0 ||
		strings.TrimSpace(target.Conversation) == "" || resolved.Target != target ||
		!resolved.Authorized || !resolved.Verified || resolved.File.Reason != "" ||
		resolved.File.Name == "" || !utf8.ValidString(resolved.File.Name) ||
		!utf8.ValidString(resolved.File.Path) || strings.ContainsRune(resolved.File.Path, 0) ||
		!filepath.IsAbs(resolved.File.Path) || filepath.Clean(resolved.File.Path) != resolved.File.Path ||
		cb.Current == nil || cb.Mark == nil || cb.Publish == nil {
		return ErrAttachmentDeliveryFacts
	}
	check := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		state, err := cb.Current(ctx)
		if canceled := ctx.Err(); canceled != nil {
			return canceled
		}
		if err != nil || state.Target != target || !state.ReadOnly {
			return ErrAttachmentDeliveryFacts
		}
		return nil
	}
	if err := check(); err != nil {
		return err
	}
	err := cb.Mark(ctx, target)
	if canceled := ctx.Err(); canceled != nil {
		return canceled
	}
	if err != nil {
		return ErrAttachmentDeliveryMark
	}
	if err := check(); err != nil {
		return err
	}
	return cb.Publish(ctx, target, resolved.File)
}
