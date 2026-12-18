package slack

import (
	"context"
	"errors"
	"slices"

	"github.com/yousan/hataori/internal/surface"
)

var errUploadBatchInput = errors.New("slack: invalid upload batch")

type uploadBatchFile struct {
	File string
	Path string
	Size int64
}

// uploadBatchRequest binds every file to one workspace, target and attempt.
// File identities must be distinct within the batch. Paths remain caller-
// authorized; preflight validates declared facts, not a filesystem snapshot.
type uploadBatchRequest struct {
	Workspace string
	Target    surface.Conversation
	Attempt   string
	Files     []uploadBatchFile
	Limits    surface.Limits
}

// uploadBatchFileResult corresponds to the same input index. Attempted is
// false for every preflight refusal and for files after the first stopped
// attempt. Only Result.Delivered represents confirmed delivery; Uncertain
// retains the single-file executor's reconciliation requirement.
type uploadBatchFileResult struct {
	Attempted bool
	Result    uploadAttemptResult
}

// runUploadBatch validates the entire batch before allocating anything, then
// executes files once in input order. It stops on the first failed, cancelled
// or uncertain attempt, without retrying any stage. Errors contain only bounded
// package conditions or context errors, never paths, handles or callback text.
func runUploadBatch(ctx context.Context, req uploadBatchRequest, callbacks uploadAttemptCallbacks) ([]uploadBatchFileResult, error) {
	return runUploadBatchWithOpen(ctx, req, callbacks, openUploadSource)
}

func runUploadBatchWithOpen(ctx context.Context, req uploadBatchRequest, callbacks uploadAttemptCallbacks, open func(string) (uploadSource, error)) ([]uploadBatchFileResult, error) {
	// Keep callback-side edits to the caller's slice from changing approved facts.
	req.Files = slices.Clone(req.Files)
	results := make([]uploadBatchFileResult, len(req.Files))
	if err := preflightUploadBatch(req); err != nil || len(req.Files) == 0 {
		return results, err
	}
	if callbacks.allocate == nil || callbacks.complete == nil || open == nil {
		return results, errUploadBatchInput
	}
	for i, file := range req.Files {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		attempt := uploadAttemptRequest{
			Identity: uploadAttemptIdentity{
				Workspace: req.Workspace, Target: req.Target, Attempt: req.Attempt, File: file.File,
			},
			Path: file.Path, Size: file.Size, Limit: req.Limits.MaxFileBytes,
		}
		results[i].Attempted = true
		result, err := runUploadAttemptWithOpen(ctx, attempt, callbacks, open)
		results[i].Result = result
		if err != nil {
			return results, err
		}
	}
	return results, nil
}

// preflightUploadBatch checks the whole batch's limits, then its shared and
// per-file identities, without opening a source or calling out. An empty
// batch needs no identity. Errors are policy conditions or errUploadBatchInput.
func preflightUploadBatch(req uploadBatchRequest) error {
	sizes := make([]int64, len(req.Files))
	for i, file := range req.Files {
		sizes[i] = file.Size
	}
	if err := preflightUpload(sizes, req.Limits); err != nil {
		return err
	}
	if len(req.Files) == 0 {
		return nil
	}
	if req.Workspace == "" || req.Target.Channel == "" || req.Attempt == "" {
		return errUploadBatchInput
	}
	seen := make(map[string]bool, len(req.Files))
	for _, file := range req.Files {
		if file.File == "" || file.Path == "" || seen[file.File] {
			return errUploadBatchInput
		}
		seen[file.File] = true
	}
	return nil
}
