package slack

import (
	"bytes"
	"context"
	"encoding/json"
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

// The recorded single-file flow (bot capture 00156 allocation, 00157 byte
// acknowledgement, 00158 completion) is the baseline for every file below.
// The batch inputs are labelled normalized inputs: file 1 is the recorded
// file; files 2 and 3 are fixture-derived copies of the captured requests and
// responses with their own display name, length, file ID and upload handle,
// so a call that reaches the wrong file's state shows. They are not recorded
// service behavior. Callback faults are synthetic.
const wireBatchSecret = "synthetic-batch-secret-2629"

type wireBatchFile struct {
	file     uploadBatchFile
	filename string
	title    string
	content  []byte
	fileID   string
	handle   string

	allocRequest, doneRequest json.RawMessage
	alloc, ack, done          uploadWireCapture
	sink                      *fakeUploadTransfer
}

type wireBatchReplay struct {
	t     *testing.T
	req   uploadWireBatchRequest
	files []*wireBatchFile
	calls []string
	// pending is the index of the file the replay expects next. It moves on
	// only after that file's completion request was answered.
	pending int
	// fault, if set, changes the replay for one file and stage.
	fault func(i int, stage string) error
}

func capturedRequestBody(t *testing.T, path string) json.RawMessage {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Request struct {
			Body json.RawMessage `json:"body"`
		} `json:"request"`
	}
	if err := json.Unmarshal(b, &c); err != nil || len(c.Request.Body) == 0 {
		t.Fatalf("%s: unreadable capture request", path)
	}
	return c.Request.Body
}

func newWireBatchReplay(t *testing.T) *wireBatchReplay {
	t.Helper()
	recorded := uploadCaptureContent(t)
	alloc, ack, done := loadUploadWireCapture(t, uploadWireURLCapture), loadUploadWireCapture(t, uploadWireBytesCapture), loadUploadWireCapture(t, uploadWireDoneCapture)
	allocRequest, doneRequest := capturedRequestBody(t, uploadWireURLCapture), capturedRequestBody(t, uploadWireDoneCapture)
	dir := t.TempDir()
	f := &wireBatchReplay{t: t, req: uploadWireBatchRequest{
		Workspace: uploadCaptureIdentity.Workspace, Target: uploadCaptureIdentity.Target, Attempt: uploadCaptureIdentity.Attempt,
	}}
	for i := range 3 {
		file := &wireBatchFile{
			filename: fmt.Sprintf("name-%d", i+5), title: fmt.Sprintf("name-%d", i+5),
			content: recorded, fileID: uploadWireFileID, handle: uploadWireHandle,
			allocRequest: allocRequest, doneRequest: doneRequest, alloc: alloc, ack: ack, done: done,
		}
		if i > 0 {
			// Fixture-derived: same shapes, this file's own facts.
			file.content = append(slices.Clone(recorded), bytes.Repeat([]byte{'+'}, i)...)
			file.fileID = fmt.Sprintf("F00000000%d", 70+i)
			file.handle = fmt.Sprintf("redacted-credential-%d", i+1)
			n := len(file.content)
			file.allocRequest = mutateUploadWireBody(t, allocRequest, func(d map[string]any) {
				d["filename"], d["length"] = file.filename, n
			})
			file.alloc.Body = mutateUploadWireBody(t, alloc.Body, func(d map[string]any) {
				d["file_id"], d["upload_url"] = file.fileID, file.handle
			})
			file.ack.Body = []byte(fmt.Sprintf("OK - %d", n))
			file.doneRequest = mutateUploadWireBody(t, doneRequest, func(d map[string]any) {
				d["files"] = []any{map[string]any{"id": file.fileID, "title": file.title}}
			})
			file.done.Body = mutateUploadWireBody(t, done.Body, func(d map[string]any) {
				uploadWireCapturedFiles(t, d)[0].(map[string]any)["id"] = file.fileID
			})
		}
		// The source's base name is not its display name: a public filename
		// may only come from the explicit metadata.
		path := filepath.Join(dir, fmt.Sprintf("private-source-%d.txt", i+1))
		if err := os.WriteFile(path, file.content, 0600); err != nil {
			t.Fatal(err)
		}
		file.file = uploadBatchFile{File: fmt.Sprintf("file-%d", i+1), Path: path, Size: int64(len(file.content))}
		file.sink = &fakeUploadTransfer{log: &f.calls}
		file.sink.onClose = func() {
			if file.ack.Status != 200 || string(file.ack.Body) != fmt.Sprintf("OK - %d", file.sink.got.Len()) {
				file.sink.closeErr = errors.New(wireBatchSecret)
			}
		}
		f.files = append(f.files, file)
		f.req.Files = append(f.req.Files, uploadWireBatchFile{
			File: file.file.File, Path: path, Size: file.file.Size, Filename: file.filename, Title: file.title,
		})
	}
	f.req.Limits = surface.Limits{MaxFiles: 3, MaxFileBytes: f.req.Files[2].Size}
	t.Cleanup(func() {
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != len(f.files) {
			t.Errorf("source directory changed: %v", err)
		}
		for _, file := range f.files {
			got, err := os.ReadFile(file.file.Path)
			if err != nil || !bytes.Equal(got, file.content) {
				t.Errorf("%s source bytes changed: %v", file.file.File, err)
			}
			if st, err := os.Stat(file.file.Path); err != nil || st.Mode().Perm() != 0600 {
				t.Errorf("%s source permissions changed: %v", file.file.File, err)
			}
		}
	})
	return f
}

func (f *wireBatchReplay) identity(i int) uploadAttemptIdentity {
	return uploadAttemptIdentity{Workspace: f.req.Workspace, Target: f.req.Target, Attempt: f.req.Attempt, File: f.files[i].file.File}
}

func sameJSON(got, want []byte) bool {
	var a, b any
	return json.Unmarshal(got, &a) == nil && json.Unmarshal(want, &b) == nil && reflect.DeepEqual(a, b)
}

// io answers only the exact request of the file it expects next. A request
// shaped for another file, or a repeated call, fails without being logged.
func (f *wireBatchReplay) io() uploadWireAttemptIO {
	current := func() *wireBatchFile {
		if f.pending >= len(f.files) {
			return nil
		}
		return f.files[f.pending]
	}
	faulted := func(i int, stage string) error {
		if f.fault != nil {
			return f.fault(i, stage)
		}
		return nil
	}
	return uploadWireAttemptIO{
		allocate: func(_ context.Context, request []byte) (int, []byte, error) {
			file := current()
			if file == nil || !sameJSON(request, file.allocRequest) || slices.Contains(f.calls, "allocate:"+file.file.File) {
				return 0, nil, errors.New(wireBatchSecret)
			}
			f.calls = append(f.calls, "allocate:"+file.file.File)
			if err := faulted(f.pending, "allocate"); err != nil {
				return 0, nil, err
			}
			return file.alloc.Status, file.alloc.Body, nil
		},
		transfer: func(_ context.Context, id uploadAttemptIdentity, handle string, length int64) (uploadTransfer, error) {
			file := current()
			if file == nil || id != f.identity(f.pending) || handle != file.handle || length != file.file.Size {
				return nil, errors.New(wireBatchSecret)
			}
			f.calls = append(f.calls, "transfer:"+file.file.File)
			if err := faulted(f.pending, "transfer"); err != nil {
				return file.sink, err
			}
			return file.sink, nil
		},
		complete: func(_ context.Context, request []byte) (int, []byte, error) {
			file := current()
			if file == nil || !sameJSON(request, file.doneRequest) || slices.Contains(f.calls, "complete:"+file.file.File) {
				return 0, nil, errors.New(wireBatchSecret)
			}
			f.calls = append(f.calls, "complete:"+file.file.File)
			i := f.pending
			f.pending++
			if err := faulted(i, "complete"); err != nil {
				return 0, nil, err
			}
			return file.done.Status, file.done.Body, nil
		},
	}
}

func (f *wireBatchReplay) run(ctx context.Context) ([]uploadBatchFileResult, error) {
	return runUploadWireBatch(ctx, f.req, f.io())
}

func (f *wireBatchReplay) flow(files ...int) []string {
	var calls []string
	for _, i := range files {
		name := f.files[i].file.File
		calls = append(calls, "allocate:"+name, "transfer:"+name, "write", "close", "complete:"+name)
	}
	return calls
}

func checkWireBatchRedaction(t *testing.T, values ...any) {
	t.Helper()
	secrets := append(uploadWireSecrets(t), wireBatchSecret, "redacted-credential-", "private-source-")
	for _, value := range values {
		for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
			text := fmt.Sprintf(format, value)
			for _, secret := range secrets {
				if strings.Contains(text, secret) {
					t.Fatal("formatted batch state, result or error disclosed private data")
				}
			}
		}
	}
}

// TestUploadWireBatchBindsEachFileToItsOwnAttempt fails if files share wire
// state or a call reaches another file's attempt: each file must send its own
// display name, length, upload handle, file ID and title, once, in order.
func TestUploadWireBatchBindsEachFileToItsOwnAttempt(t *testing.T) {
	for _, root := range []bool{true, false} {
		t.Run(fmt.Sprintf("root=%t", root), func(t *testing.T) {
			f := newWireBatchReplay(t)
			if !root {
				// Normalized channel target: the optional root is omitted.
				f.req.Target.Thread = ""
				for _, file := range f.files {
					file.doneRequest = mutateUploadWireBody(t, file.doneRequest, func(d map[string]any) { delete(d, "thread_ts") })
				}
			}
			got, err := f.run(context.Background())
			delivered := uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Delivered: true}}
			if err != nil || !reflect.DeepEqual(got, []uploadBatchFileResult{delivered, delivered, delivered}) {
				t.Fatalf("batch = %+v, %v; want three delivered files", got, err)
			}
			if want := f.flow(0, 1, 2); !slices.Equal(f.calls, want) {
				t.Fatalf("calls = %v, want %v", f.calls, want)
			}
			for _, file := range f.files {
				if !bytes.Equal(file.sink.got.Bytes(), file.content) || file.sink.closes != 1 || file.sink.aborts != 0 {
					t.Fatalf("%s transfer: %d bytes, close %d, abort %d", file.file.File, file.sink.got.Len(), file.sink.closes, file.sink.aborts)
				}
			}
			checkWireBatchRedaction(t, got)
		})
	}
}

// TestUploadWireBatchPreflightBeforeAnyCall fails if any check of the whole
// batch, including a later file's display metadata, runs after the first call.
func TestUploadWireBatchPreflightBeforeAnyCall(t *testing.T) {
	for _, tt := range []struct {
		name      string
		change    func(*uploadWireBatchRequest, *uploadWireAttemptIO)
		condition uploadRefusal
	}{
		{"count", func(r *uploadWireBatchRequest, _ *uploadWireAttemptIO) { r.Limits.MaxFiles = 2 }, uploadTooManyFiles},
		{"negative file limit", func(r *uploadWireBatchRequest, _ *uploadWireAttemptIO) { r.Limits.MaxFiles = -1 }, uploadInvalidLimits},
		{"final bytes", func(r *uploadWireBatchRequest, _ *uploadWireAttemptIO) { r.Limits.MaxFileBytes-- }, uploadFileTooLarge},
		{"final unknown size", func(r *uploadWireBatchRequest, _ *uploadWireAttemptIO) { r.Files[2].Size = -1 }, uploadUnknownSize},
		{"final unencodable length", func(r *uploadWireBatchRequest, _ *uploadWireAttemptIO) {
			r.Limits.MaxFileBytes, r.Files[2].Size = 0, uploadRequestMaxLength+1
		}, 0},
		{"workspace", func(r *uploadWireBatchRequest, _ *uploadWireAttemptIO) { r.Workspace = "" }, 0},
		{"workspace encoding", func(r *uploadWireBatchRequest, _ *uploadWireAttemptIO) { r.Workspace = string([]byte{0xff}) }, 0},
		{"channel", func(r *uploadWireBatchRequest, _ *uploadWireAttemptIO) { r.Target.Channel = "" }, 0},
		{"root encoding", func(r *uploadWireBatchRequest, _ *uploadWireAttemptIO) { r.Target.Thread = string([]byte{0xff}) }, 0},
		{"attempt", func(r *uploadWireBatchRequest, _ *uploadWireAttemptIO) { r.Attempt = "" }, 0},
		{"final identity", func(r *uploadWireBatchRequest, _ *uploadWireAttemptIO) { r.Files[2].File = "" }, 0},
		{"final identity encoding", func(r *uploadWireBatchRequest, _ *uploadWireAttemptIO) { r.Files[2].File = string([]byte{0xff}) }, 0},
		{"final duplicate identity", func(r *uploadWireBatchRequest, _ *uploadWireAttemptIO) { r.Files[2].File = r.Files[0].File }, 0},
		{"final path", func(r *uploadWireBatchRequest, _ *uploadWireAttemptIO) { r.Files[2].Path = "" }, 0},
		// A path is never a fallback for a missing public filename.
		{"final filename missing", func(r *uploadWireBatchRequest, _ *uploadWireAttemptIO) { r.Files[2].Filename = "" }, 0},
		{"final filename encoding", func(r *uploadWireBatchRequest, _ *uploadWireAttemptIO) { r.Files[2].Filename = string([]byte{0xff}) }, 0},
		{"final title missing", func(r *uploadWireBatchRequest, _ *uploadWireAttemptIO) { r.Files[2].Title = "" }, 0},
		{"final title encoding", func(r *uploadWireBatchRequest, _ *uploadWireAttemptIO) { r.Files[2].Title = string([]byte{0xff}) }, 0},
		{"allocate callback", func(_ *uploadWireBatchRequest, io *uploadWireAttemptIO) { io.allocate = nil }, 0},
		{"transfer callback", func(_ *uploadWireBatchRequest, io *uploadWireAttemptIO) { io.transfer = nil }, 0},
		{"complete callback", func(_ *uploadWireBatchRequest, io *uploadWireAttemptIO) { io.complete = nil }, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newWireBatchReplay(t)
			io := f.io()
			tt.change(&f.req, &io)
			opens := 0
			got, err := runUploadWireBatchWithOpen(context.Background(), f.req, io, func(path string) (uploadSource, error) {
				opens++
				return openUploadSource(path)
			})
			if tt.condition == 0 {
				if err != errUploadBatchInput {
					t.Fatalf("error %v, want invalid batch", err)
				}
			} else {
				var limitErr *uploadLimitError
				if !errors.As(err, &limitErr) || limitErr.Condition != tt.condition {
					t.Fatalf("error %v, want policy condition %d", err, tt.condition)
				}
			}
			if len(f.calls) != 0 || opens != 0 {
				t.Fatalf("refused batch began work: calls=%v opens=%d", f.calls, opens)
			}
			if !reflect.DeepEqual(got, make([]uploadBatchFileResult, len(f.req.Files))) {
				t.Fatalf("refused batch results: %+v", got)
			}
			checkWireBatchRedaction(t, err, got)
		})
	}
	// An empty batch needs neither identity nor transport.
	if got, err := runUploadWireBatch(context.Background(), uploadWireBatchRequest{}, uploadWireAttemptIO{}); err != nil || len(got) != 0 {
		t.Fatalf("empty batch: %+v, %v", got, err)
	}
}

// TestUploadWireBatchStopsAtUnconfirmedMiddleFile fails if a failed or
// uncertain second file is retried, lets the third file start, reaches
// completion before an exact transfer close, or is reported as delivered.
func TestUploadWireBatchStopsAtUnconfirmedMiddleFile(t *testing.T) {
	delivered := uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Delivered: true}}
	stopped := func(stage uploadAttemptStage) uploadBatchFileResult {
		return uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Stopped: stage, Uncertain: stage == uploadAttemptComplete}}
	}
	for _, tt := range []struct {
		name   string
		change func(*wireBatchReplay, context.CancelFunc)
		want   uploadBatchFileResult
		err    error
		calls  []string // after the first file's flow
	}{
		{"synthetic: allocation lost", func(f *wireBatchReplay, _ context.CancelFunc) {
			f.fault = func(i int, stage string) error {
				if i == 1 && stage == "allocate" {
					return errors.New(wireBatchSecret)
				}
				return nil
			}
		}, stopped(uploadAttemptAllocate), errUploadAttemptAllocation, []string{"allocate:file-2"}},
		{"fixture-derived: allocation ok false", func(f *wireBatchReplay, _ context.CancelFunc) {
			f.files[1].alloc.Body = mutateUploadWireBody(f.t, f.files[1].alloc.Body, func(d map[string]any) { d["ok"] = false })
		}, stopped(uploadAttemptAllocate), errUploadAttemptAllocation, []string{"allocate:file-2"}},
		{"synthetic: transfer creation", func(f *wireBatchReplay, _ context.CancelFunc) {
			f.fault = func(i int, stage string) error {
				if i == 1 && stage == "transfer" {
					return errors.New(wireBatchSecret)
				}
				return nil
			}
		}, stopped(uploadAttemptAllocate), errUploadAttemptAllocation, []string{"allocate:file-2", "transfer:file-2", "abort"}},
		{"synthetic: source shorter than approved", func(f *wireBatchReplay, _ context.CancelFunc) {
			f.files[1].content = f.files[1].content[:len(f.files[1].content)-1]
			if err := os.WriteFile(f.files[1].file.Path, f.files[1].content, 0600); err != nil {
				f.t.Fatal(err)
			}
		}, stopped(uploadAttemptTransfer), errUploadSourceChanged, []string{"allocate:file-2", "transfer:file-2", "abort"}},
		{"synthetic: transfer write", func(f *wireBatchReplay, _ context.CancelFunc) {
			f.files[1].sink.write = func([]byte) (int, error) { return 0, errors.New(wireBatchSecret) }
		}, stopped(uploadAttemptTransfer), errUploadSourceWrite, []string{"allocate:file-2", "transfer:file-2", "write", "abort"}},
		{"fixture-derived: transfer close, receiver HTTP 500", func(f *wireBatchReplay, _ context.CancelFunc) {
			f.files[1].ack.Status = 500
		}, stopped(uploadAttemptTransfer), errUploadAttemptTransfer, []string{"allocate:file-2", "transfer:file-2", "write", "close"}},
		{"fixture-derived: transfer close, short acknowledgement", func(f *wireBatchReplay, _ context.CancelFunc) {
			f.files[1].ack.Body = []byte(fmt.Sprintf("OK - %d", len(f.files[1].content)-1))
		}, stopped(uploadAttemptTransfer), errUploadAttemptTransfer, []string{"allocate:file-2", "transfer:file-2", "write", "close"}},
		{"synthetic: cancel during transfer", func(f *wireBatchReplay, cancel context.CancelFunc) {
			f.files[1].sink.write = func(p []byte) (int, error) { cancel(); return f.files[1].sink.got.Write(p) }
		}, stopped(uploadAttemptTransfer), context.Canceled, []string{"allocate:file-2", "transfer:file-2", "write", "abort"}},
		{"synthetic: cancel after close", func(f *wireBatchReplay, cancel context.CancelFunc) {
			base := f.files[1].sink.onClose
			f.files[1].sink.onClose = func() { base(); cancel() }
		}, uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Stopped: uploadAttemptComplete}}, context.Canceled, []string{"allocate:file-2", "transfer:file-2", "write", "close"}},
		{"synthetic: completion lost", func(f *wireBatchReplay, _ context.CancelFunc) {
			f.fault = func(i int, stage string) error {
				if i == 1 && stage == "complete" {
					return errors.New(wireBatchSecret)
				}
				return nil
			}
		}, stopped(uploadAttemptComplete), errUploadAttemptUncertain, []string{"allocate:file-2", "transfer:file-2", "write", "close", "complete:file-2"}},
		{"fixture-derived: completion names the first file's ID", func(f *wireBatchReplay, _ context.CancelFunc) {
			f.files[1].done = f.files[0].done
		}, stopped(uploadAttemptComplete), errUploadAttemptUncertain, []string{"allocate:file-2", "transfer:file-2", "write", "close", "complete:file-2"}},
		{"fixture-derived: completion ok false", func(f *wireBatchReplay, _ context.CancelFunc) {
			f.files[1].done.Body = mutateUploadWireBody(f.t, f.files[1].done.Body, func(d map[string]any) { d["ok"] = false })
		}, stopped(uploadAttemptComplete), errUploadAttemptUncertain, []string{"allocate:file-2", "transfer:file-2", "write", "close", "complete:file-2"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newWireBatchReplay(t)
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
			if sink := f.files[1].sink; slices.Contains(f.calls, "transfer:file-2") && sink.closes+sink.aborts != 1 {
				t.Fatalf("second transfer released %d times", sink.closes+sink.aborts)
			}
			if sink := f.files[2].sink; sink.closes+sink.aborts != 0 || sink.got.Len() != 0 {
				t.Fatal("third file was transferred")
			}
			checkWireBatchRedaction(t, err, got)
		})
	}
}

// TestUploadWireBatchRefusesCrossFileCalls drives the batch's callbacks
// directly, as a faulty executor would: one file's identity, length or handle
// never reaches another file's wire state, and every state is single-use.
func TestUploadWireBatchRefusesCrossFileCalls(t *testing.T) {
	for _, tt := range []string{"allocate with another file's length", "allocate an unknown file", "complete with another file's handle", "complete an unallocated file", "complete before close", "complete after a short close", "complete again", "allocate again", "run again"} {
		t.Run("synthetic/"+tt, func(t *testing.T) {
			f := newWireBatchReplay(t)
			b, err := newUploadWireBatch(f.req, f.io())
			if err != nil {
				t.Fatal(err)
			}
			cb := b.callbacks()
			ctx := context.Background()
			id0, id1 := f.identity(0), f.identity(1)
			size0, size1 := f.files[0].file.Size, f.files[1].file.Size
			transfer := func(alloc uploadAllocation, content []byte) {
				t.Helper()
				if _, err := alloc.Transfer.Write(content); err != nil {
					t.Fatal(err)
				}
				if err := alloc.Transfer.Close(); err != nil {
					t.Fatal(err)
				}
			}
			refusedAllocate := func(id uploadAttemptIdentity, length int64) {
				t.Helper()
				before := len(f.calls)
				if alloc, err := cb.allocate(ctx, id, length); err == nil || alloc.Transfer != nil || len(f.calls) != before {
					t.Fatal("uncorrelated allocation reached the API")
				}
				checkWireBatchRedaction(t, err)
			}
			refusedComplete := func(id uploadAttemptIdentity, handle string) {
				t.Helper()
				before := len(f.calls)
				if done, err := cb.complete(ctx, id, handle); err == nil || done.Confirmed || len(f.calls) != before {
					t.Fatal("uncorrelated or premature completion reached the API")
				}
				checkWireBatchRedaction(t, err)
			}
			switch tt {
			case "allocate with another file's length":
				refusedAllocate(id0, size1)
			case "allocate an unknown file":
				other := id0
				other.File = "file-4"
				refusedAllocate(other, size0)
			case "complete with another file's handle", "complete an unallocated file":
				alloc0, err := cb.allocate(ctx, id0, size0)
				if err != nil {
					t.Fatal(err)
				}
				transfer(alloc0, f.files[0].content)
				if tt == "complete an unallocated file" {
					refusedComplete(id1, alloc0.Handle)
					break
				}
				f.pending = 1 // the replay serves file 2's allocation now
				alloc1, err := cb.allocate(ctx, id1, size1)
				if err != nil {
					t.Fatal(err)
				}
				transfer(alloc1, f.files[1].content)
				refusedComplete(id0, alloc1.Handle)
				refusedComplete(id1, alloc0.Handle)
			case "complete before close", "complete after a short close":
				alloc0, err := cb.allocate(ctx, id0, size0)
				if err != nil {
					t.Fatal(err)
				}
				if tt == "complete before close" {
					if _, err := alloc0.Transfer.Write(f.files[0].content); err != nil {
						t.Fatal(err)
					}
					refusedComplete(id0, alloc0.Handle)
					_ = alloc0.Transfer.CloseWithError(errors.New(wireBatchSecret))
				} else {
					if _, err := alloc0.Transfer.Write(f.files[0].content[1:]); err != nil {
						t.Fatal(err)
					}
					if err := alloc0.Transfer.Close(); err == nil {
						t.Fatal("short transfer closed")
					}
				}
				refusedComplete(id0, alloc0.Handle)
			case "complete again", "allocate again":
				alloc0, err := cb.allocate(ctx, id0, size0)
				if err != nil {
					t.Fatal(err)
				}
				transfer(alloc0, f.files[0].content)
				if done, err := cb.complete(ctx, id0, alloc0.Handle); err != nil || !done.Confirmed {
					t.Fatalf("valid completion failed: %v", err)
				}
				f.pending = 0 // the replay would answer file 1 again
				if tt == "complete again" {
					refusedComplete(id0, alloc0.Handle)
				} else {
					refusedAllocate(id0, size0)
				}
			case "run again":
				if _, err := b.run(ctx, openUploadSource); err != nil {
					t.Fatal(err)
				}
				f.pending = 0
				before := len(f.calls)
				got, err := b.run(ctx, openUploadSource)
				if err != errUploadBatchInput || len(f.calls) != before || !reflect.DeepEqual(got, make([]uploadBatchFileResult, len(f.files))) {
					t.Fatalf("second run = %+v, %v; want refusal before any call", got, err)
				}
			}
			checkWireBatchRedaction(t, b, *b.attempts["file-1"])
		})
	}
}
