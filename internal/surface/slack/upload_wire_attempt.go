package slack

import (
	"context"
	"fmt"
	"sync"
	"unicode/utf8"
)

// uploadWireAttemptIO supplies transport operations, not an HTTP implementation.
// API callbacks receive encoded argument objects. transfer receives the opaque
// allocation handle verbatim and must honor the uploadTransfer Close contract.
// Every callback must honor ctx. Callback errors and payloads are never retained.
type uploadWireAttemptIO struct {
	allocate func(context.Context, []byte) (int, []byte, error)
	transfer func(context.Context, uploadAttemptIdentity, string, int64) (uploadTransfer, error)
	complete func(context.Context, []byte) (int, []byte, error)
}

type uploadWireAttemptPhase uint8

const (
	uploadWireUnused uploadWireAttemptPhase = iota
	uploadWireAllocating
	uploadWireTransferring
	uploadWireClosing
	uploadWireTransferred
	uploadWireFinished
)

// uploadWireAttempt binds a single allocation and completion to one executor
// invocation. It is single-use even when a response is lost. Its mutex protects
// correlation and phase transitions; injected callbacks run without it held.
type uploadWireAttempt struct {
	*uploadWireAttemptState
}

type uploadWireAttemptState struct {
	mu       sync.Mutex
	ctx      context.Context
	identity uploadAttemptIdentity
	length   int64
	title    string
	request  []byte
	io       uploadWireAttemptIO
	phase    uploadWireAttemptPhase
	fileID   string
	handle   string
}

// Format also hides injected callback implementations and request/response text.
func (uploadWireAttempt) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "slack upload wire attempt (redacted)")
}

// newUploadWireAttempt has no source path: the caller supplies the public
// display filename and title explicitly. Validation precedes every side effect.
func newUploadWireAttempt(id uploadAttemptIdentity, filename, title string, length int64, callbacks uploadWireAttemptIO) (*uploadWireAttempt, error) {
	for _, value := range []string{id.Workspace, id.Attempt, id.File} {
		if value == "" || !utf8.ValidString(value) {
			return nil, errUploadAttemptInput
		}
	}
	request, err := encodeUploadAllocationRequest(filename, length)
	if err != nil {
		return nil, errUploadAttemptInput
	}
	// Validate the completion inputs before allocating. The actual provider
	// file ID is validated and encoded only after allocation succeeds.
	if _, err := encodeUploadCompletionRequest(id.Target, id.File, title); err != nil ||
		callbacks.allocate == nil || callbacks.transfer == nil || callbacks.complete == nil {
		return nil, errUploadAttemptInput
	}
	return &uploadWireAttempt{&uploadWireAttemptState{identity: id, length: length, title: title, request: request, io: callbacks}}, nil
}

func (a *uploadWireAttempt) callbacks() uploadAttemptCallbacks {
	return uploadAttemptCallbacks{allocate: a.allocate, complete: a.complete}
}

func (a *uploadWireAttempt) allocate(ctx context.Context, id uploadAttemptIdentity, length int64) (uploadAllocation, error) {
	a.mu.Lock()
	if id != a.identity || length != a.length || a.phase != uploadWireUnused || ctx.Err() != nil {
		a.mu.Unlock()
		return uploadAllocation{}, errUploadAttemptAllocation
	}
	a.phase = uploadWireAllocating
	a.mu.Unlock()
	// A failed allocation consumes this adapter too; it never retries.
	failed := true
	defer func() {
		if failed {
			a.mu.Lock()
			a.phase = uploadWireFinished
			a.mu.Unlock()
		}
	}()
	status, body, err := a.io.allocate(ctx, append([]byte(nil), a.request...))
	if err != nil || ctx.Err() != nil {
		return uploadAllocation{}, errUploadAttemptAllocation
	}
	facts, err := decodeUploadAllocation(status, body)
	if err != nil {
		return uploadAllocation{}, errUploadAttemptAllocation
	}
	// Check encodability of the decoded ID before creating a transfer.
	if _, err := encodeUploadCompletionRequest(id.Target, facts.FileID, a.title); err != nil || ctx.Err() != nil {
		return uploadAllocation{}, errUploadAttemptAllocation
	}
	transfer, err := a.io.transfer(ctx, id, facts.Handle, length)
	if err != nil || transfer == nil || ctx.Err() != nil {
		if transfer != nil {
			_ = transfer.CloseWithError(errUploadAttemptAborted)
		}
		return uploadAllocation{}, errUploadAttemptAllocation
	}
	a.mu.Lock()
	a.fileID, a.handle, a.phase, a.ctx = facts.FileID, facts.Handle, uploadWireTransferring, ctx
	a.mu.Unlock()
	failed = false
	return uploadAllocation{Handle: facts.Handle, Transfer: &uploadWireTransfer{&uploadWireTransferState{attempt: a, sink: transfer}}}, nil
}

func (a *uploadWireAttempt) complete(ctx context.Context, id uploadAttemptIdentity, handle string) (uploadCompletion, error) {
	a.mu.Lock()
	if id != a.identity || handle != a.handle || a.phase != uploadWireTransferred {
		a.mu.Unlock()
		return uploadCompletion{}, errUploadAttemptUncertain
	}
	// Consume pending completion before calling out, including lost responses.
	a.phase = uploadWireFinished
	if ctx.Err() != nil || a.ctx.Err() != nil {
		a.mu.Unlock()
		return uploadCompletion{}, errUploadAttemptUncertain
	}
	fileID := a.fileID
	a.mu.Unlock()
	request, err := encodeUploadCompletionRequest(id.Target, fileID, a.title)
	if err != nil {
		return uploadCompletion{}, errUploadAttemptUncertain
	}
	status, body, err := a.io.complete(ctx, request)
	if err != nil || ctx.Err() != nil || a.ctx.Err() != nil {
		return uploadCompletion{}, errUploadAttemptUncertain
	}
	if _, err := decodeUploadCompletion(status, body, fileID); err != nil || ctx.Err() != nil || a.ctx.Err() != nil {
		return uploadCompletion{}, errUploadAttemptUncertain
	}
	return uploadCompletion{Identity: id, Handle: handle, Confirmed: true}, nil
}

// uploadWireTransfer releases the attempt-owned sink once and admits completion
// only after exactly the allocated bytes were accepted and Close succeeded.
type uploadWireTransfer struct {
	*uploadWireTransferState
}

type uploadWireTransferState struct {
	mu       sync.Mutex
	attempt  *uploadWireAttempt
	sink     uploadTransfer
	written  int64
	released bool
	failed   bool
}

func (uploadWireTransfer) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "slack upload wire transfer (redacted)")
}

func (t *uploadWireTransfer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.released || t.failed || int64(len(p)) > t.attempt.length-t.written {
		t.failed = true
		return 0, errUploadAttemptTransfer
	}
	n, err := t.sink.Write(p)
	if n < 0 || n > len(p) {
		t.failed = true
		return 0, errUploadAttemptTransfer
	}
	t.written += int64(n)
	if err != nil || n != len(p) {
		t.failed = true
		return n, errUploadAttemptTransfer
	}
	return n, nil
}

func (t *uploadWireTransfer) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.released {
		return errUploadAttemptTransfer
	}
	t.released = true
	a := t.attempt
	a.mu.Lock()
	a.phase = uploadWireClosing
	a.mu.Unlock()
	var err error
	if t.failed || t.written != a.length {
		_ = t.sink.CloseWithError(errUploadAttemptAborted)
		err = errUploadAttemptTransfer
	} else {
		err = t.sink.Close()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err != nil {
		a.phase = uploadWireFinished
		return errUploadAttemptTransfer
	}
	// Retain cancellation of the allocating execution even if a caller later
	// supplies a fresh context to the completion callback.
	if a.ctx.Err() != nil {
		a.phase = uploadWireFinished
	} else {
		a.phase = uploadWireTransferred
	}
	return nil
}

func (t *uploadWireTransfer) CloseWithError(error) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.released {
		return errUploadAttemptTransfer
	}
	t.released = true
	t.attempt.mu.Lock()
	t.attempt.phase = uploadWireFinished
	t.attempt.mu.Unlock()
	if err := t.sink.CloseWithError(errUploadAttemptAborted); err != nil {
		return errUploadAttemptTransfer
	}
	return nil
}
