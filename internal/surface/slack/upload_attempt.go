package slack

import (
	"context"
	"errors"
	"io"

	"github.com/yousan/hataori/internal/surface"
)

var (
	errUploadAttemptInput      = errors.New("slack: invalid upload attempt")
	errUploadAttemptAllocation = errors.New("slack: upload allocation was not confirmed")
	errUploadAttemptTransfer   = errors.New("slack: upload transfer did not finish")
	errUploadAttemptUncertain  = errors.New("slack: upload completion was not confirmed; reconciliation required")
	errUploadAttemptAborted    = errors.New("slack: upload attempt aborted")
)

// uploadAttemptIdentity contains caller-supplied opaque, nonsecret identities,
// never a path, source bytes, upload URL or provider text.
type uploadAttemptIdentity struct {
	Workspace string
	Target    surface.Conversation
	Attempt   string
	File      string
}

// uploadAttemptRequest describes one preflight-approved outgoing file. Size is
// its preflight length and Limit the per-file byte bound (0: no limit).
type uploadAttemptRequest struct {
	Identity uploadAttemptIdentity
	Path     string
	Size     int64
	Limit    int64
}

// uploadTransfer is the byte-transfer stage supplied by allocation. Write
// carries the source bytes. Close finishes a complete transfer and returns nil
// only after the receiver confirmed every byte: a bare *io.PipeWriter does not
// qualify, a wrapper must wait for the receiver's result. CloseWithError
// discards partial output and releases the transfer's resources. The executor
// calls exactly one of Close and CloseWithError, once.
type uploadTransfer interface {
	io.Writer
	Close() error
	CloseWithError(error) error
}

// uploadAllocation is a confirmed allocation: a nonempty opaque handle and the
// transfer that belongs to it. The handle may be a secret (such as an upload
// URL); the executor only compares it and never logs or returns it.
type uploadAllocation struct {
	Handle   string
	Transfer uploadTransfer
}

// uploadCompletion is normalized evidence from the completion call. Delivery
// requires Confirmed and an echo of this attempt's identity and handle.
type uploadCompletion struct {
	Identity  uploadAttemptIdentity
	Handle    string
	Confirmed bool
}

type uploadAttemptCallbacks struct {
	allocate func(context.Context, uploadAttemptIdentity, int64) (uploadAllocation, error)
	complete func(context.Context, uploadAttemptIdentity, string) (uploadCompletion, error)
}

type uploadAttemptStage uint8

const (
	uploadAttemptAllocate uploadAttemptStage = iota + 1
	uploadAttemptTransfer
	uploadAttemptComplete
)

// uploadAttemptResult reports how one invocation ended. Stopped names the
// stage that ended an undelivered attempt and is zero when Delivered. Uncertain
// means the completion call ran without confirmation: the file may have been
// delivered and must be reconciled, never retried blindly.
type uploadAttemptResult struct {
	Delivered bool
	Uncertain bool
	Stopped   uploadAttemptStage
}

// runUploadAttempt performs one allocation-transfer-completion attempt for one
// file. Each stage runs at most once and in order; nothing is retried. Any
// failure, cancellation or unconfirmed result stops the later stages. Local
// copying, even complete and closed, is never reported as delivery: only a
// confirmed completion for the same identity and handle is. Returned errors
// are this package's sentinels or the context's error, never callback text.
//
// Allocation happens before the source is opened, so a source that changed
// since preflight can leave an allocated but uncompleted upload behind. The
// source is read through the bounded copy and is never changed or removed.
// Callbacks must honor ctx when blocking.
func runUploadAttempt(ctx context.Context, req uploadAttemptRequest, callbacks uploadAttemptCallbacks) (uploadAttemptResult, error) {
	return runUploadAttemptWithOpen(ctx, req, callbacks, openUploadSource)
}

func runUploadAttemptWithOpen(ctx context.Context, req uploadAttemptRequest, callbacks uploadAttemptCallbacks, open func(string) (uploadSource, error)) (uploadAttemptResult, error) {
	id := req.Identity
	if id.Workspace == "" || id.Target.Channel == "" || id.Attempt == "" || id.File == "" || req.Path == "" ||
		req.Size < 0 || req.Limit < 0 || (req.Limit > 0 && req.Size > req.Limit) ||
		callbacks.allocate == nil || callbacks.complete == nil || open == nil {
		return uploadAttemptResult{Stopped: uploadAttemptAllocate}, errUploadAttemptInput
	}
	stop := func(stage uploadAttemptStage, err error) (uploadAttemptResult, error) {
		return uploadAttemptResult{Stopped: stage}, err
	}

	if err := ctx.Err(); err != nil {
		return stop(uploadAttemptAllocate, err)
	}
	alloc, err := callbacks.allocate(ctx, id, req.Size)
	transfer := alloc.Transfer
	finished := false
	defer func() {
		// Every path that received a transfer releases it exactly once,
		// discarding partial output unless Close already ran.
		if transfer != nil && !finished {
			_ = transfer.CloseWithError(errUploadAttemptAborted)
		}
	}()
	if err != nil || alloc.Handle == "" || transfer == nil {
		return stop(uploadAttemptAllocate, errUploadAttemptAllocation)
	}
	if err := ctx.Err(); err != nil {
		return stop(uploadAttemptTransfer, err)
	}

	counted := &uploadAttemptCounter{w: transfer}
	if err := copyUploadSourceWithOpen(ctx, counted, req.Path, req.Size, req.Limit, open); err != nil {
		return stop(uploadAttemptTransfer, err)
	}
	if counted.n != req.Size {
		return stop(uploadAttemptTransfer, errUploadAttemptTransfer)
	}
	finished = true
	if err := transfer.Close(); err != nil {
		return stop(uploadAttemptTransfer, errUploadAttemptTransfer)
	}
	if err := ctx.Err(); err != nil {
		return stop(uploadAttemptComplete, err)
	}

	done, err := callbacks.complete(ctx, id, alloc.Handle)
	if err != nil || !done.Confirmed || done.Identity != id || done.Handle != alloc.Handle {
		return uploadAttemptResult{Uncertain: true, Stopped: uploadAttemptComplete}, errUploadAttemptUncertain
	}
	return uploadAttemptResult{Delivered: true}, nil
}

// uploadAttemptCounter counts bytes the transfer accepted, independently of
// the copy's own bound.
type uploadAttemptCounter struct {
	w io.Writer
	n int64
}

func (c *uploadAttemptCounter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	if n > 0 && n <= len(p) {
		c.n += int64(n)
	}
	return n, err
}
