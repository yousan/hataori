package slack

import (
	"context"
	"errors"
	"fmt"

	"github.com/yousan/hataori/internal/surface"
)

type messageMutationOp uint8

const (
	messageMutationUnknown messageMutationOp = iota
	messageEdit
	messageDelete
)

type messageMutationState uint8

const (
	// The zero value is uncertain, so a result nobody filled in claims nothing.
	messageMutationUncertain messageMutationState = iota
	messageMutationApplied
	messageMutationGone
)

// messageMutationRequest is what one mutation callback receives. Text is the
// replacement for an edit, passed on unchanged; a delete carries none.
type messageMutationRequest struct {
	op   messageMutationOp
	ref  surface.MessageRef
	text string
}

// messageMutationResult is normalized evidence, not a Slack payload. Applied
// confirms this operation took effect on ref; Gone confirms ref no longer
// exists. Anything else, including the zero value, is uncertain.
type messageMutationResult struct {
	op    messageMutationOp
	ref   surface.MessageRef
	state messageMutationState
}

var (
	errMessageMutationInvalid   = errors.New("slack: message mutation needs an edit or delete of one exact message")
	errMessageMutationMismatch  = errors.New("slack: message mutation result is for another operation or message; reconciliation required")
	errMessageMutationUncertain = errors.New("slack: message mutation was not confirmed; reconciliation required")
)

// mutateMessage performs at most one edit or delete of req.ref through
// callback and reports its normalized outcome. It never retries: a failed,
// uncertain or mismatched outcome may have changed the message, so the caller
// must reconcile before another mutation.
//
// A confirmed application returns nil. A message already gone returns nil for
// a delete, which wanted it gone, and an error wrapping surface.ErrGone for an
// edit. A callback error is returned as it is, even with a confirmed result;
// this helper adds no service text to errors and logs nothing.
//
// Invalid input or a context already done performs no callback. The callback
// must return normally and honor ctx when blocking.
func mutateMessage(ctx context.Context, req messageMutationRequest, callback func(context.Context, messageMutationRequest) (messageMutationResult, error)) error {
	if callback == nil || req.ref.Conv.Channel == "" || req.ref.ID == "" {
		return errMessageMutationInvalid
	}
	switch req.op {
	case messageEdit:
	case messageDelete:
		if req.text != "" {
			return errMessageMutationInvalid
		}
	default:
		return errMessageMutationInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	result, err := callback(ctx, req)
	if err != nil {
		return err
	}
	if result.op != req.op || result.ref != req.ref {
		return errMessageMutationMismatch
	}
	switch result.state {
	case messageMutationApplied:
		return nil
	case messageMutationGone:
		if req.op == messageDelete {
			return nil
		}
		return fmt.Errorf("slack: edited message no longer exists: %w", surface.ErrGone)
	default:
		return errMessageMutationUncertain
	}
}
