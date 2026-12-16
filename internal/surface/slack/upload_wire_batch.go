package slack

import (
	"context"
	"fmt"
	"slices"
	"sync/atomic"

	"github.com/yousan/hataori/internal/surface"
)

// uploadWireBatchFile is one approved file of a wire batch. File is its opaque
// identity, Path its private source and Size its declared byte length.
// Filename and Title are the explicit public display metadata: they are sent
// exactly as given and are never derived from Path.
type uploadWireBatchFile struct {
	File     string
	Path     string
	Size     int64
	Filename string
	Title    string
}

// uploadWireBatchRequest binds every file to one workspace, target and attempt,
// as uploadBatchRequest does, and adds each file's display metadata.
type uploadWireBatchRequest struct {
	Workspace string
	Target    surface.Conversation
	Attempt   string
	Files     []uploadWireBatchFile
	Limits    surface.Limits
}

// uploadWireBatch holds one single-use wire attempt per approved file. Every
// attempt is built, and so every file's identity, length and display metadata
// validated, before the batch makes its first call.
type uploadWireBatch struct {
	batch    uploadBatchRequest
	attempts map[string]*uploadWireAttempt
	used     atomic.Bool
}

// Format hides source paths, handles and injected callbacks.
func (*uploadWireBatch) Format(s fmt.State, _ rune) {
	fmt.Fprint(s, "slack upload wire batch (redacted)")
}

// newUploadWireBatch runs the whole-batch preflight and then creates a
// separate wire attempt for each file. Any refusal, in any file, returns
// before a callback runs. Errors are policy conditions or errUploadBatchInput.
func newUploadWireBatch(req uploadWireBatchRequest, io uploadWireAttemptIO) (*uploadWireBatch, error) {
	// Keep later edits to the caller's slice from changing approved facts.
	files := slices.Clone(req.Files)
	b := &uploadWireBatch{batch: uploadBatchRequest{
		Workspace: req.Workspace, Target: req.Target, Attempt: req.Attempt,
		Files: make([]uploadBatchFile, len(files)), Limits: req.Limits,
	}}
	for i, file := range files {
		b.batch.Files[i] = uploadBatchFile{File: file.File, Path: file.Path, Size: file.Size}
	}
	if err := preflightUploadBatch(b.batch); err != nil {
		return nil, err
	}
	b.attempts = make(map[string]*uploadWireAttempt, len(files))
	for _, file := range files {
		id := uploadAttemptIdentity{Workspace: req.Workspace, Target: req.Target, Attempt: req.Attempt, File: file.File}
		attempt, err := newUploadWireAttempt(id, file.Filename, file.Title, file.Size, io)
		if err != nil {
			return nil, errUploadBatchInput
		}
		b.attempts[file.File] = attempt
	}
	return b, nil
}

// callbacks routes each executor call to the wire attempt of the file it
// names. That attempt then refuses any other workspace, target, attempt,
// length or handle, and any reuse; a file outside the batch is refused.
func (b *uploadWireBatch) callbacks() uploadAttemptCallbacks {
	return uploadAttemptCallbacks{
		allocate: func(ctx context.Context, id uploadAttemptIdentity, length int64) (uploadAllocation, error) {
			attempt := b.attempts[id.File]
			if attempt == nil {
				return uploadAllocation{}, errUploadAttemptAllocation
			}
			return attempt.allocate(ctx, id, length)
		},
		complete: func(ctx context.Context, id uploadAttemptIdentity, handle string) (uploadCompletion, error) {
			attempt := b.attempts[id.File]
			if attempt == nil {
				return uploadCompletion{}, errUploadAttemptUncertain
			}
			return attempt.complete(ctx, id, handle)
		},
	}
}

// run executes the batch once, in input order, with the batch executor's
// stop-on-first-failure rule. A second run is refused before any call.
func (b *uploadWireBatch) run(ctx context.Context, open func(string) (uploadSource, error)) ([]uploadBatchFileResult, error) {
	if !b.used.CompareAndSwap(false, true) {
		return make([]uploadBatchFileResult, len(b.batch.Files)), errUploadBatchInput
	}
	return runUploadBatchWithOpen(ctx, b.batch, b.callbacks(), open)
}

// runUploadWireBatch validates the entire batch, including every file's
// display metadata, before allocating anything, then runs each file through
// its own wire attempt. Results correspond to input indexes as in
// runUploadBatch: only Result.Delivered is confirmed delivery, and the first
// failed, cancelled or uncertain file stops the rest without a retry. Sources
// are only read. No error carries a path, handle or callback text.
func runUploadWireBatch(ctx context.Context, req uploadWireBatchRequest, io uploadWireAttemptIO) ([]uploadBatchFileResult, error) {
	return runUploadWireBatchWithOpen(ctx, req, io, openUploadSource)
}

func runUploadWireBatchWithOpen(ctx context.Context, req uploadWireBatchRequest, io uploadWireAttemptIO, open func(string) (uploadSource, error)) ([]uploadBatchFileResult, error) {
	b, err := newUploadWireBatch(req, io)
	if err != nil {
		return make([]uploadBatchFileResult, len(req.Files)), err
	}
	return b.run(ctx, open)
}
