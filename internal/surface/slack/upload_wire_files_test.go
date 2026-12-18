package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// These tests drive the real batch entry point, runUploadWireBatch, with its
// default source opener over disposable regular files. The injected transport
// replays the committed captures unchanged for every file (00156 allocation,
// 00157 byte acknowledgement, 00158 completion): each file is its own attempt of
// the one recorded flow, so the file IDs, handles and request bodies are the
// recorded ones. Cases named "synthetic" inject a transport fault or a
// concurrent change to a source; "fixture-derived" cases mutate a capture body.
// Neither is recorded service behavior, and no case reaches a real workspace.

const wireFilesSecret = "synthetic-files-secret-2696"

type wireFilesSource struct {
	id   string
	path string
	// content is what the file holds on disk: the recorded bytes, or what a
	// case wrote to simulate another writer. link, if set, is the target of a
	// symlink placed at path instead of a regular file.
	content []byte
	link    string
	done    uploadWireCapture
	sink    *fakeUploadTransfer
}

type wireFilesReplay struct {
	t        *testing.T
	dir      string // the sources' own directory
	sentinel string // an unrelated file outside the batch
	req      uploadWireBatchRequest
	files    []*wireFilesSource

	recorded                  []byte
	handle                    string
	allocRequest, doneRequest json.RawMessage
	alloc, ack                uploadWireCapture

	calls   []string
	pending int
	// completeFault, if set, replaces the completion response of one file.
	completeFault func(i int) error
	logged        bytes.Buffer
}

func newWireFilesReplay(t *testing.T) *wireFilesReplay {
	t.Helper()
	f := &wireFilesReplay{
		t: t, dir: t.TempDir(), recorded: uploadCaptureContent(t),
		alloc: loadUploadWireCapture(t, uploadWireURLCapture), ack: loadUploadWireCapture(t, uploadWireBytesCapture),
		allocRequest: capturedRequestBody(t, uploadWireURLCapture), doneRequest: capturedRequestBody(t, uploadWireDoneCapture),
	}
	facts, err := decodeUploadAllocation(f.alloc.Status, f.alloc.Body)
	if err != nil {
		t.Fatal("recorded allocation does not decode")
	}
	f.handle = facts.Handle
	var display struct {
		Filename string `json:"filename"`
	}
	if err := json.Unmarshal(f.allocRequest, &display); err != nil || display.Filename == "" {
		t.Fatal("recorded allocation request has no filename")
	}
	f.sentinel = filepath.Join(t.TempDir(), "unrelated-sentinel")
	sentinelContent := []byte("unrelated sentinel " + wireFilesSecret)
	if err := os.WriteFile(f.sentinel, sentinelContent, 0600); err != nil {
		t.Fatal(err)
	}
	f.req = uploadWireBatchRequest{
		Workspace: uploadCaptureIdentity.Workspace, Target: uploadCaptureIdentity.Target, Attempt: uploadCaptureIdentity.Attempt,
		Limits: surface.Limits{MaxFiles: 3, MaxFileBytes: int64(len(f.recorded))},
	}
	for i := range 3 {
		file := &wireFilesSource{
			id:      fmt.Sprintf("file-%d", i+1),
			path:    filepath.Join(f.dir, fmt.Sprintf("private-source-%d.txt", i+1)),
			content: slices.Clone(f.recorded),
			done:    loadUploadWireCapture(t, uploadWireDoneCapture),
		}
		if err := os.WriteFile(file.path, file.content, 0600); err != nil {
			t.Fatal(err)
		}
		file.sink = &fakeUploadTransfer{log: &f.calls}
		file.sink.onClose = func() {
			// The receiver acknowledges, as recorded, the bytes it received.
			if f.ack.Status != 200 || string(f.ack.Body) != fmt.Sprintf("OK - %d", file.sink.got.Len()) {
				file.sink.closeErr = errors.New(wireFilesSecret)
			}
		}
		f.files = append(f.files, file)
		// The display metadata is the recorded one, never the source's name.
		f.req.Files = append(f.req.Files, uploadWireBatchFile{
			File: file.id, Path: file.path, Size: int64(len(file.content)), Filename: display.Filename, Title: display.Filename,
		})
	}
	t.Cleanup(func() {
		if got, err := os.ReadFile(f.sentinel); err != nil || !bytes.Equal(got, sentinelContent) {
			t.Errorf("unrelated sentinel changed: %v", err)
		}
		entries, err := os.ReadDir(f.dir)
		if err != nil || len(entries) != len(f.files) {
			t.Errorf("source directory changed: %d entries, %v", len(entries), err)
		}
		for _, file := range f.files {
			if file.link != "" {
				if target, err := os.Readlink(file.path); err != nil || target != file.link {
					t.Errorf("%s symlink changed: %v", file.id, err)
				}
				continue
			}
			if got, err := os.ReadFile(file.path); err != nil || !bytes.Equal(got, file.content) {
				t.Errorf("%s source bytes changed: %v", file.id, err)
			}
			if st, err := os.Lstat(file.path); err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 {
				t.Errorf("%s source mode changed: %v", file.id, err)
			}
		}
	})
	return f
}

// rewrite changes a source on disk, as another writer would, and records what
// the file must still hold afterwards.
func (f *wireFilesReplay) rewrite(i int, content []byte) {
	f.t.Helper()
	if err := os.WriteFile(f.files[i].path, content, 0600); err != nil {
		f.t.Fatal(err)
	}
	f.files[i].content = content
}

// io answers only the recorded request of the file it expects next, once.
func (f *wireFilesReplay) io() uploadWireAttemptIO {
	current := func() *wireFilesSource {
		if f.pending >= len(f.files) {
			return nil
		}
		return f.files[f.pending]
	}
	return uploadWireAttemptIO{
		allocate: func(_ context.Context, request []byte) (int, []byte, error) {
			file := current()
			if file == nil || !sameJSON(request, f.allocRequest) || slices.Contains(f.calls, "allocate:"+file.id) {
				return 0, nil, errors.New(wireFilesSecret)
			}
			f.calls = append(f.calls, "allocate:"+file.id)
			return f.alloc.Status, f.alloc.Body, nil
		},
		transfer: func(_ context.Context, id uploadAttemptIdentity, handle string, length int64) (uploadTransfer, error) {
			file := current()
			want := uploadAttemptIdentity{Workspace: f.req.Workspace, Target: f.req.Target, Attempt: f.req.Attempt}
			if file != nil {
				want.File = file.id
			}
			if file == nil || id != want || handle != f.handle || length != int64(len(f.recorded)) {
				return nil, errors.New(wireFilesSecret)
			}
			f.calls = append(f.calls, "transfer:"+file.id)
			return file.sink, nil
		},
		complete: func(_ context.Context, request []byte) (int, []byte, error) {
			file := current()
			if file == nil || !sameJSON(request, f.doneRequest) || slices.Contains(f.calls, "complete:"+file.id) {
				return 0, nil, errors.New(wireFilesSecret)
			}
			f.calls = append(f.calls, "complete:"+file.id)
			i := f.pending
			f.pending++
			if f.completeFault != nil {
				if err := f.completeFault(i); err != nil {
					return 0, nil, err
				}
			}
			return file.done.Status, file.done.Body, nil
		},
	}
}

// run calls the real entry point while capturing the standard logger, so a
// path or handle written to a log would show as well.
func (f *wireFilesReplay) run(ctx context.Context) ([]uploadBatchFileResult, error) {
	prev := log.Writer()
	log.SetOutput(&f.logged)
	defer log.SetOutput(prev)
	return runUploadWireBatch(ctx, f.req, f.io())
}

func (f *wireFilesReplay) flow(files ...int) []string {
	var calls []string
	for _, i := range files {
		id := f.files[i].id
		calls = append(calls, "allocate:"+id, "transfer:"+id, "write", "close", "complete:"+id)
	}
	return calls
}

// checkRedaction fails if an error, a result or the log names a source path,
// a source or sentinel name, the upload handle or recorded response text.
func (f *wireFilesReplay) checkRedaction(values ...any) {
	f.t.Helper()
	secrets := append(uploadWireSecrets(f.t), wireFilesSecret, f.handle, f.dir, f.sentinel, "private-source-", "unrelated-sentinel")
	texts := []string{f.logged.String()}
	for _, value := range values {
		for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
			texts = append(texts, fmt.Sprintf(format, value))
		}
	}
	for _, text := range texts {
		for _, secret := range secrets {
			if strings.Contains(text, secret) {
				f.t.Fatal("returned error, result or log disclosed a source path, handle or response text")
			}
		}
	}
}

// TestUploadWireFilesDeliversRealSources fails if the real entry point sends
// other bytes than the files hold, changes a source, or reports a file as
// delivered before its recorded completion confirmed it.
func TestUploadWireFilesDeliversRealSources(t *testing.T) {
	f := newWireFilesReplay(t)
	delivered := uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Delivered: true}}
	got, err := f.run(context.Background())
	if err != nil || !reflect.DeepEqual(got, []uploadBatchFileResult{delivered, delivered, delivered}) {
		t.Fatalf("batch = %+v, %v; want three delivered files", got, err)
	}
	if want := f.flow(0, 1, 2); !slices.Equal(f.calls, want) {
		t.Fatalf("calls = %v, want %v", f.calls, want)
	}
	for _, file := range f.files {
		if !bytes.Equal(file.sink.got.Bytes(), f.recorded) || file.sink.closes != 1 || file.sink.aborts != 0 {
			t.Fatalf("%s transfer: %d bytes, close %d, abort %d", file.id, file.sink.got.Len(), file.sink.closes, file.sink.aborts)
		}
	}
	f.checkRedaction(got)
}

// TestUploadWireFilesRefusalBeforeAnyCall fails if a batch refused by
// preflight or cancelled before it starts allocates, transfers or completes any
// file, or reports anything as attempted. The over-limit file is the last one,
// so a missing whole-batch preflight would deliver the earlier files first.
func TestUploadWireFilesRefusalBeforeAnyCall(t *testing.T) {
	for _, tt := range []struct {
		name      string
		change    func(*wireFilesReplay, context.CancelFunc)
		condition uploadRefusal
		err       error
	}{
		{"synthetic: final file over the byte limit", func(f *wireFilesReplay, _ context.CancelFunc) {
			f.rewrite(2, append(slices.Clone(f.recorded), '+'))
			f.req.Files[2].Size = int64(len(f.files[2].content))
		}, uploadFileTooLarge, nil},
		{"too many files", func(f *wireFilesReplay, _ context.CancelFunc) { f.req.Limits.MaxFiles = 2 }, uploadTooManyFiles, nil},
		{"final file of unknown size", func(f *wireFilesReplay, _ context.CancelFunc) { f.req.Files[2].Size = -1 }, uploadUnknownSize, nil},
		{"cancelled before start", func(_ *wireFilesReplay, cancel context.CancelFunc) { cancel() }, 0, context.Canceled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newWireFilesReplay(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			tt.change(f, cancel)
			got, err := f.run(ctx)
			if tt.condition != 0 {
				var limitErr *uploadLimitError
				if !errors.As(err, &limitErr) || limitErr.Condition != tt.condition {
					t.Fatalf("error %v, want policy condition %d", err, tt.condition)
				}
			} else if !errors.Is(err, tt.err) {
				t.Fatalf("error %v, want %v", err, tt.err)
			}
			if len(f.calls) != 0 || f.pending != 0 {
				t.Fatalf("refused batch began work: calls=%v", f.calls)
			}
			if !reflect.DeepEqual(got, make([]uploadBatchFileResult, len(f.files))) {
				t.Fatalf("refused batch results: %+v", got)
			}
			for _, file := range f.files {
				if file.sink.got.Len() != 0 || file.sink.closes+file.sink.aborts != 0 {
					t.Fatalf("%s was transferred", file.id)
				}
			}
			f.checkRedaction(err, got)
		})
	}
}

// TestUploadWireFilesStopAtFirstFailure fails if a source that is a symlink,
// shorter or longer than approved, a cancellation or an unconfirmed completion
// in the second file lets its bytes through as delivered, changes a source or
// the sentinel, or lets the third file start.
func TestUploadWireFilesStopAtFirstFailure(t *testing.T) {
	delivered := uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Delivered: true}}
	stopped := func(stage uploadAttemptStage) uploadBatchFileResult {
		return uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Stopped: stage, Uncertain: stage == uploadAttemptComplete}}
	}
	grow := func(f *wireFilesReplay) {
		f.files[1].sink.write = func(p []byte) (int, error) {
			// Another writer appends while the approved bytes are in flight.
			f.rewrite(1, append(slices.Clone(f.recorded), '+'))
			return f.files[1].sink.got.Write(p)
		}
	}
	for _, tt := range []struct {
		name   string
		change func(*wireFilesReplay, context.CancelFunc)
		want   uploadBatchFileResult
		err    error
		calls  []string // after the first file's flow
		sent   bool     // whether the second file's bytes reached its transfer
	}{
		{"synthetic: symlink to the sentinel", func(f *wireFilesReplay, _ context.CancelFunc) {
			if err := os.Remove(f.files[1].path); err != nil {
				f.t.Fatal(err)
			}
			if err := os.Symlink(f.sentinel, f.files[1].path); err != nil {
				f.t.Fatal(err)
			}
			f.files[1].link = f.sentinel
		}, stopped(uploadAttemptTransfer), errUploadSourceOpen, []string{"allocate:file-2", "transfer:file-2", "abort"}, false},
		{"synthetic: source shorter than approved", func(f *wireFilesReplay, _ context.CancelFunc) {
			f.rewrite(1, f.recorded[:len(f.recorded)-1])
		}, stopped(uploadAttemptTransfer), errUploadSourceChanged, []string{"allocate:file-2", "transfer:file-2", "abort"}, false},
		{"synthetic: source grown before open", func(f *wireFilesReplay, _ context.CancelFunc) {
			f.rewrite(1, append(slices.Clone(f.recorded), '+'))
		}, stopped(uploadAttemptTransfer), errUploadSourceChanged, []string{"allocate:file-2", "transfer:file-2", "abort"}, false},
		{"synthetic: source grows past the byte limit during transfer", func(f *wireFilesReplay, _ context.CancelFunc) {
			grow(f)
		}, stopped(uploadAttemptTransfer), errUploadSourceLimit, []string{"allocate:file-2", "transfer:file-2", "write", "abort"}, true},
		{"synthetic: source grows during transfer without a byte limit", func(f *wireFilesReplay, _ context.CancelFunc) {
			f.req.Limits.MaxFileBytes = 0
			grow(f)
		}, stopped(uploadAttemptTransfer), errUploadSourceChanged, []string{"allocate:file-2", "transfer:file-2", "write", "abort"}, true},
		{"synthetic: cancelled during transfer", func(f *wireFilesReplay, cancel context.CancelFunc) {
			f.files[1].sink.write = func(p []byte) (int, error) { cancel(); return f.files[1].sink.got.Write(p) }
		}, stopped(uploadAttemptTransfer), context.Canceled, []string{"allocate:file-2", "transfer:file-2", "write", "abort"}, true},
		{"synthetic: completion lost", func(f *wireFilesReplay, _ context.CancelFunc) {
			f.completeFault = func(i int) error {
				if i == 1 {
					return errors.New(wireFilesSecret)
				}
				return nil
			}
		}, stopped(uploadAttemptComplete), errUploadAttemptUncertain, []string{"allocate:file-2", "transfer:file-2", "write", "close", "complete:file-2"}, true},
		{"fixture-derived: completion ok false", func(f *wireFilesReplay, _ context.CancelFunc) {
			f.files[1].done.Body = mutateUploadWireBody(f.t, f.files[1].done.Body, func(d map[string]any) { d["ok"] = false })
		}, stopped(uploadAttemptComplete), errUploadAttemptUncertain, []string{"allocate:file-2", "transfer:file-2", "write", "close", "complete:file-2"}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newWireFilesReplay(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			tt.change(f, cancel)
			got, err := f.run(ctx)
			if !errors.Is(err, tt.err) || !reflect.DeepEqual(got, []uploadBatchFileResult{delivered, tt.want, {}}) {
				t.Fatalf("batch = %+v, %v; want delivered, %+v, not attempted; %v", got, err, tt.want, tt.err)
			}
			if want := append(f.flow(0), tt.calls...); !slices.Equal(f.calls, want) {
				t.Fatalf("calls = %v, want %v", f.calls, want)
			}
			if !bytes.Equal(f.files[0].sink.got.Bytes(), f.recorded) {
				t.Fatal("first file's bytes differ from its source")
			}
			second := f.files[1].sink
			if second.closes+second.aborts != 1 {
				t.Fatalf("second transfer released %d times", second.closes+second.aborts)
			}
			if wantSent := map[bool][]byte{true: f.recorded, false: nil}[tt.sent]; !bytes.Equal(second.got.Bytes(), wantSent) {
				t.Fatalf("second transfer received %d bytes", second.got.Len())
			}
			if third := f.files[2].sink; third.got.Len() != 0 || third.closes+third.aborts != 0 || slices.Contains(f.calls, "allocate:file-3") {
				t.Fatal("third file started after the first failure")
			}
			f.checkRedaction(err, got)
		})
	}
}
