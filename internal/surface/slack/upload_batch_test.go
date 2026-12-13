package slack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// These disposable sources and normalized callbacks do not model service
// output. The batch adds no parser or transport to the single-file executor.
func newUploadBatchFixture(t *testing.T) uploadBatchRequest {
	t.Helper()
	dir := t.TempDir()
	req := uploadBatchRequest{
		Workspace: "workspace", Target: surface.Conversation{Channel: "channel", Thread: "thread"},
		Attempt: "attempt", Limits: surface.Limits{MaxFiles: 3, MaxFileBytes: 6},
	}
	for i := range 3 {
		name := fmt.Sprintf("file-%d", i+1)
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
		req.Files = append(req.Files, uploadBatchFile{File: name, Path: path, Size: int64(len(name))})
	}
	original := slices.Clone(req.Files)
	t.Cleanup(func() {
		for _, file := range original {
			got, err := os.ReadFile(file.Path)
			if err != nil || !bytes.Equal(got, []byte(file.File)) {
				t.Errorf("source bytes changed: %q, %v", got, err)
			}
			if st, err := os.Stat(file.Path); err != nil || st.Mode().Perm() != 0600 {
				t.Errorf("source permissions changed: %v", err)
			}
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != len(original) {
			t.Errorf("source directory changed: %v", err)
		}
		for i, entry := range entries {
			if i >= len(original) || entry.Name() != original[i].File {
				t.Errorf("source names changed: %q", entry.Name())
			}
		}
	})
	return req
}

func TestUploadBatchPreflight(t *testing.T) {
	for _, tt := range []struct {
		name      string
		change    func(*uploadBatchRequest, *uploadAttemptCallbacks)
		condition uploadRefusal
	}{
		{"workspace", func(r *uploadBatchRequest, _ *uploadAttemptCallbacks) { r.Workspace = "" }, 0},
		{"channel", func(r *uploadBatchRequest, _ *uploadAttemptCallbacks) { r.Target.Channel = "" }, 0},
		{"attempt", func(r *uploadBatchRequest, _ *uploadAttemptCallbacks) { r.Attempt = "" }, 0},
		{"final file identity", func(r *uploadBatchRequest, _ *uploadAttemptCallbacks) { r.Files[2].File = "" }, 0},
		{"final duplicate identity", func(r *uploadBatchRequest, _ *uploadAttemptCallbacks) { r.Files[2].File = r.Files[0].File }, 0},
		{"final path", func(r *uploadBatchRequest, _ *uploadAttemptCallbacks) { r.Files[2].Path = "" }, 0},
		{"final unknown size", func(r *uploadBatchRequest, _ *uploadAttemptCallbacks) { r.Files[2].Size = -1 }, uploadUnknownSize},
		{"unknown size without byte limit", func(r *uploadBatchRequest, _ *uploadAttemptCallbacks) {
			r.Files[2].Size, r.Limits.MaxFileBytes = -1, 0
		}, uploadUnknownSize},
		{"final too large", func(r *uploadBatchRequest, _ *uploadAttemptCallbacks) { r.Files[2].Size++ }, uploadFileTooLarge},
		{"too many files", func(r *uploadBatchRequest, _ *uploadAttemptCallbacks) { r.Limits.MaxFiles = 2 }, uploadTooManyFiles},
		{"zero file limit", func(r *uploadBatchRequest, _ *uploadAttemptCallbacks) { r.Limits.MaxFiles = 0 }, uploadTooManyFiles},
		{"negative file limit", func(r *uploadBatchRequest, _ *uploadAttemptCallbacks) { r.Limits.MaxFiles = -1 }, uploadInvalidLimits},
		{"negative byte limit", func(r *uploadBatchRequest, _ *uploadAttemptCallbacks) { r.Limits.MaxFileBytes = -1 }, uploadInvalidLimits},
		{"missing allocate", func(_ *uploadBatchRequest, c *uploadAttemptCallbacks) { c.allocate = nil }, 0},
		{"missing complete", func(_ *uploadBatchRequest, c *uploadAttemptCallbacks) { c.complete = nil }, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := newUploadBatchFixture(t)
			calls := 0
			var log []string
			callbacks := uploadAttemptCallbacks{
				allocate: func(context.Context, uploadAttemptIdentity, int64) (uploadAllocation, error) {
					calls++
					return uploadAllocation{Handle: "handle", Transfer: &fakeUploadTransfer{log: &log}}, nil
				},
				complete: func(_ context.Context, id uploadAttemptIdentity, handle string) (uploadCompletion, error) {
					calls++
					return uploadCompletion{Identity: id, Handle: handle, Confirmed: true}, nil
				},
			}
			tt.change(&req, &callbacks)
			opens := 0
			results, err := runUploadBatchWithOpen(context.Background(), req, callbacks, func(path string) (uploadSource, error) {
				opens++
				return openUploadSource(path)
			})
			if tt.condition == 0 {
				if err != errUploadBatchInput {
					t.Errorf("error %v, want invalid batch", err)
				}
			} else {
				var limitErr *uploadLimitError
				if !errors.As(err, &limitErr) || limitErr.Condition != tt.condition {
					t.Errorf("error %v, want policy condition %d", err, tt.condition)
				}
			}
			if calls != 0 || opens != 0 || len(log) != 0 {
				t.Errorf("refused batch began work: callbacks=%d opens=%d stages=%v", calls, opens, log)
			}
			if !reflect.DeepEqual(results, make([]uploadBatchFileResult, len(req.Files))) {
				t.Errorf("refused batch results: %+v", results)
			}
		})
	}
	// An empty batch needs neither identity nor transport callbacks.
	results, err := runUploadBatch(context.Background(), uploadBatchRequest{}, uploadAttemptCallbacks{})
	if err != nil || len(results) != 0 {
		t.Fatalf("empty batch: %+v, %v", results, err)
	}
}

func TestUploadBatchExecution(t *testing.T) {
	delivered := uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Delivered: true}}
	failed := func(stage uploadAttemptStage) uploadBatchFileResult {
		return uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Stopped: stage}}
	}
	uncertain := failed(uploadAttemptComplete)
	uncertain.Result.Uncertain = true
	const first = "allocate:file-1 write close complete:file-1 "
	const all = first + "allocate:file-2 write close complete:file-2 allocate:file-3 write close complete:file-3"
	for _, tt := range []struct {
		name    string
		fault   string
		wantLog string
		wantErr error
		want    []uploadBatchFileResult
	}{
		{"ordered success at limits", "", all, nil, []uploadBatchFileResult{delivered, delivered, delivered}},
		{"channel target without byte limit", "channel", all, nil, []uploadBatchFileResult{delivered, delivered, delivered}},
		{"callback edits caller files", "edit files", all, nil, []uploadBatchFileResult{delivered, delivered, delivered}},
		{"middle allocation failure", "allocate", first + "allocate:file-2 abort", errUploadAttemptAllocation, []uploadBatchFileResult{delivered, failed(uploadAttemptAllocate), {}}},
		{"middle source changed", "source", first + "allocate:file-2 abort", errUploadSourceChanged, []uploadBatchFileResult{delivered, failed(uploadAttemptTransfer), {}}},
		{"middle write failure", "write", first + "allocate:file-2 write abort", errUploadSourceWrite, []uploadBatchFileResult{delivered, failed(uploadAttemptTransfer), {}}},
		{"copied but close fails", "close", first + "allocate:file-2 write close", errUploadAttemptTransfer, []uploadBatchFileResult{delivered, failed(uploadAttemptTransfer), {}}},
		{"completion lost", "complete", first + "allocate:file-2 write close complete:file-2", errUploadAttemptUncertain, []uploadBatchFileResult{delivered, uncertain, {}}},
		{"completion unconfirmed", "unconfirmed", first + "allocate:file-2 write close complete:file-2", errUploadAttemptUncertain, []uploadBatchFileResult{delivered, uncertain, {}}},
		{"completion wrong handle", "handle", first + "allocate:file-2 write close complete:file-2", errUploadAttemptUncertain, []uploadBatchFileResult{delivered, uncertain, {}}},
		{"completion wrong workspace", "workspace", first + "allocate:file-2 write close complete:file-2", errUploadAttemptUncertain, []uploadBatchFileResult{delivered, uncertain, {}}},
		{"completion wrong channel", "target channel", first + "allocate:file-2 write close complete:file-2", errUploadAttemptUncertain, []uploadBatchFileResult{delivered, uncertain, {}}},
		{"completion wrong thread", "target thread", first + "allocate:file-2 write close complete:file-2", errUploadAttemptUncertain, []uploadBatchFileResult{delivered, uncertain, {}}},
		{"completion wrong attempt", "attempt", first + "allocate:file-2 write close complete:file-2", errUploadAttemptUncertain, []uploadBatchFileResult{delivered, uncertain, {}}},
		{"completion wrong file", "file", first + "allocate:file-2 write close complete:file-2", errUploadAttemptUncertain, []uploadBatchFileResult{delivered, uncertain, {}}},
		{"cancel before batch", "cancel before", "", context.Canceled, []uploadBatchFileResult{{}, {}, {}}},
		{"cancel after confirmed first file", "cancel between", strings.TrimSpace(first), context.Canceled, []uploadBatchFileResult{delivered, {}, {}}},
		{"cancel middle allocation", "cancel allocate", first + "allocate:file-2 abort", context.Canceled, []uploadBatchFileResult{delivered, failed(uploadAttemptTransfer), {}}},
		{"cancel middle write", "cancel write", first + "allocate:file-2 write abort", context.Canceled, []uploadBatchFileResult{delivered, failed(uploadAttemptTransfer), {}}},
		{"cancel after middle copy", "cancel close", first + "allocate:file-2 write close", context.Canceled, []uploadBatchFileResult{delivered, failed(uploadAttemptComplete), {}}},
		{"cancel middle completion", "cancel complete", first + "allocate:file-2 write close complete:file-2", errUploadAttemptUncertain, []uploadBatchFileResult{delivered, uncertain, {}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := newUploadBatchFixture(t)
			if tt.fault == "channel" {
				req.Target.Thread = ""
				req.Limits.MaxFileBytes = 0
			}
			if tt.fault == "source" {
				req.Files[1].Size--
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.fault == "cancel before" {
				cancel()
			}
			const handle = "opaque-private-allocation-handle"
			privateErr := errors.New("private callback diagnostic")
			var log []string
			transfers := make(map[string]*fakeUploadTransfer)
			var sources []*trackedUploadSource
			callbacks := uploadAttemptCallbacks{
				allocate: func(_ context.Context, id uploadAttemptIdentity, size int64) (uploadAllocation, error) {
					log = append(log, "allocate:"+id.File)
					if id.Workspace != req.Workspace || id.Target != req.Target || id.Attempt != req.Attempt {
						t.Errorf("allocation identity: %+v", id)
					}
					if size != 6 && !(tt.fault == "source" && id.File == "file-2" && size == 5) {
						t.Errorf("allocation size: %d", size)
					}
					transfer := &fakeUploadTransfer{log: &log}
					if _, exists := transfers[id.File]; exists {
						t.Fatalf("file allocated twice: %s", id.File)
					}
					transfers[id.File] = transfer
					alloc := uploadAllocation{Handle: handle, Transfer: transfer}
					if tt.fault == "edit files" {
						// Approved facts must survive callback-side alias mutation.
						req.Files[2] = uploadBatchFile{File: "unapproved", Path: "unapproved", Size: -1}
					}
					if id.File == "file-2" {
						switch tt.fault {
						case "allocate":
							return alloc, privateErr
						case "write":
							transfer.write = func([]byte) (int, error) { return 0, privateErr }
						case "close":
							transfer.closeErr = privateErr
						case "cancel allocate":
							cancel()
						case "cancel write":
							transfer.write = func(p []byte) (int, error) { cancel(); return transfer.got.Write(p) }
						case "cancel close":
							transfer.onClose = cancel
						}
					}
					return alloc, nil
				},
				complete: func(_ context.Context, id uploadAttemptIdentity, gotHandle string) (uploadCompletion, error) {
					log = append(log, "complete:"+id.File)
					if gotHandle != handle || transfers[id.File].closes != 1 {
						t.Errorf("completion without finished transfer")
					}
					done := uploadCompletion{Identity: id, Handle: gotHandle, Confirmed: true}
					if tt.fault == "cancel between" && id.File == "file-1" {
						cancel()
					}
					if id.File == "file-2" {
						switch tt.fault {
						case "complete":
							return done, privateErr
						case "unconfirmed":
							done.Confirmed = false
						case "handle":
							done.Handle = "other"
						case "workspace":
							done.Identity.Workspace = "other"
						case "target channel":
							done.Identity.Target.Channel = "other"
						case "target thread":
							done.Identity.Target.Thread = "other"
						case "attempt":
							done.Identity.Attempt = "other"
						case "file":
							done.Identity.File = "other"
						case "cancel complete":
							cancel()
							return done, context.Canceled
						}
					}
					return done, nil
				},
			}
			results, err := runUploadBatchWithOpen(ctx, req, callbacks, func(path string) (uploadSource, error) {
				raw, err := openUploadSource(path)
				if err != nil {
					return nil, err
				}
				tracked := &trackedUploadSource{File: raw.(*os.File)}
				sources = append(sources, tracked)
				return tracked, nil
			})
			if !errors.Is(err, tt.wantErr) || !reflect.DeepEqual(results, tt.want) {
				t.Errorf("results %+v, error %v; want %+v, %v", results, err, tt.want, tt.wantErr)
			}
			if got := strings.Join(log, " "); got != tt.wantLog {
				t.Errorf("stages %q, want %q", got, tt.wantLog)
			}
			for file, transfer := range transfers {
				if transfer.closes+transfer.aborts != 1 {
					t.Errorf("%s transfer release: closes=%d aborts=%d", file, transfer.closes, transfer.aborts)
				}
				if transfer.closes == 1 && transfer.got.String() != file {
					t.Errorf("%s transfer bytes: %q", file, transfer.got.String())
				}
			}
			for _, source := range sources {
				if source.closes != 1 {
					t.Errorf("source released %d times", source.closes)
				}
			}
			if err != nil {
				for _, secret := range []string{handle, privateErr.Error(), req.Files[0].Path} {
					if strings.Contains(err.Error(), secret) {
						t.Errorf("error disclosed private data: %v", err)
					}
				}
			}
		})
	}
}
