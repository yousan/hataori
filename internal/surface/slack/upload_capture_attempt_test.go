package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

// These tests replay the recorded external-upload flow (bot capture
// 00156 allocation, 00157 byte acknowledgement, 00158 completion) through the
// real runUploadAttempt and runUploadBatch executors. The response decoders are
// the production ones. Everything else here is test-local scaffolding: the
// flow correlates captured responses with one pending attempt, and the transfer
// is a disposable sink standing in for the byte receiver. It is not a transport
// implementation, not SDK validation and not evidence about the real service.
//
// Cases named "fixture-derived" change a real capture body or the scaffolding's
// retained correlation; they are not recorded service behavior.

// uploadCaptureSecretMarker is a synthetic secret placed in fixture-derived
// upload URLs and in scaffolding error text. It must never reach returned
// errors or formatted results.
const uploadCaptureSecretMarker = "synthetic-secret-marker-2573"

// uploadCaptureIdentity is the recorded flow's target (00158 request) with
// opaque test attempt and file identities.
var uploadCaptureIdentity = uploadAttemptIdentity{
	Workspace: "T0000000058",
	Target:    surface.Conversation{Channel: "C0000000004", Thread: "1000000002.464549"},
	Attempt:   "attempt-capture-1",
	File:      "name-5",
}

// uploadCaptureContent returns the recorded uploaded bytes (00157 request) after
// checking that they match the length the allocation request declared (00156).
func uploadCaptureContent(t *testing.T) []byte {
	t.Helper()
	read := func(path string, v any) {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatalf("%s: unreadable capture", path)
		}
	}
	var alloc struct {
		Request struct {
			Body struct {
				Length int64 `json:"length"`
			} `json:"body"`
		} `json:"request"`
	}
	var sent struct {
		Request struct {
			Content string `json:"content"`
		} `json:"request"`
	}
	read(uploadWireURLCapture, &alloc)
	read(uploadWireBytesCapture, &sent)
	if sent.Request.Content == "" || int64(len(sent.Request.Content)) != alloc.Request.Body.Length {
		t.Fatal("recorded upload bytes do not match the recorded allocation length")
	}
	return []byte(sent.Request.Content)
}

// newUploadCaptureSource writes the recorded bytes to disposable files and
// checks at cleanup that every one is unchanged.
func newUploadCaptureSource(t *testing.T, content []byte, n int) []string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for i := range n {
		path := filepath.Join(dir, fmt.Sprintf("source-%d", i+1))
		if err := os.WriteFile(path, content, 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	t.Cleanup(func() {
		for _, path := range paths {
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, content) {
				t.Errorf("source bytes changed: %v", err)
			}
			if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0600 {
				t.Errorf("source permissions changed: %v", err)
			}
		}
		if entries, err := os.ReadDir(dir); err != nil || len(entries) != n {
			t.Errorf("source directory changed: %v", err)
		}
	})
	return paths
}

// uploadCaptureFlow is the test-local correlation of one recorded flow. Its
// callbacks decode the committed responses with the production decoders and
// retain the pending identity and allocated file ID between stages.
type uploadCaptureFlow struct {
	t *testing.T

	alloc, ack, done uploadWireCapture
	lostCompletion   bool                                              // completion ran, its response never arrived
	changePending    func(uploadAttemptIdentity) uploadAttemptIdentity // fixture-derived correlation drift
	changeHandle     string                                            // fixture-derived echoed handle

	calls     []string
	lengths   []int64
	pending   *uploadAttemptIdentity
	fileID    string
	handle    string
	completed []string // handles passed to completion
	transfers []*uploadCaptureTransfer
}

func newUploadCaptureFlow(t *testing.T) *uploadCaptureFlow {
	return &uploadCaptureFlow{
		t:     t,
		alloc: loadUploadWireCapture(t, uploadWireURLCapture),
		ack:   loadUploadWireCapture(t, uploadWireBytesCapture),
		done:  loadUploadWireCapture(t, uploadWireDoneCapture),
	}
}

func (f *uploadCaptureFlow) callbacks() uploadAttemptCallbacks {
	return uploadAttemptCallbacks{allocate: f.allocate, complete: f.complete}
}

func (f *uploadCaptureFlow) allocate(_ context.Context, id uploadAttemptIdentity, length int64) (uploadAllocation, error) {
	f.calls = append(f.calls, "allocate")
	f.lengths = append(f.lengths, length)
	facts, err := decodeUploadAllocation(f.alloc.Status, f.alloc.Body)
	if err != nil {
		return uploadAllocation{}, fmt.Errorf("allocation refused (%s): %w", uploadCaptureSecretMarker, err)
	}
	pending := id
	f.pending, f.fileID, f.handle = &pending, facts.FileID, facts.Handle
	transfer := &uploadCaptureTransfer{flow: f, limit: length}
	f.transfers = append(f.transfers, transfer)
	return uploadAllocation{Handle: facts.Handle, Transfer: transfer}, nil
}

func (f *uploadCaptureFlow) complete(_ context.Context, _ uploadAttemptIdentity, handle string) (uploadCompletion, error) {
	f.calls = append(f.calls, "complete")
	f.completed = append(f.completed, handle)
	if f.pending == nil {
		return uploadCompletion{}, errors.New("completion without a pending allocation")
	}
	if f.lostCompletion {
		return uploadCompletion{}, fmt.Errorf("completion response lost for %s", f.handle)
	}
	if _, err := decodeUploadCompletion(f.done.Status, f.done.Body, f.fileID); err != nil {
		return uploadCompletion{}, fmt.Errorf("completion refused for %s (%s): %w", f.handle, uploadCaptureSecretMarker, err)
	}
	// The scaffolding echoes what it retained; comparing it with this attempt
	// is the executor's job.
	echo, echoHandle := *f.pending, f.handle
	if f.changePending != nil {
		echo = f.changePending(echo)
	}
	if f.changeHandle != "" {
		echoHandle = f.changeHandle
	}
	return uploadCompletion{Identity: echo, Handle: echoHandle, Confirmed: true}, nil
}

// uploadCaptureTransfer is a disposable sink bounded by the allocated length.
// Close succeeds only when the recorded receiver acknowledgement confirms
// every byte the sink accepted.
type uploadCaptureTransfer struct {
	flow   *uploadCaptureFlow
	limit  int64
	got    bytes.Buffer
	closes int
	aborts int
}

func (s *uploadCaptureTransfer) released() int { return s.closes + s.aborts }

func (s *uploadCaptureTransfer) Write(p []byte) (int, error) {
	if s.released() > 0 {
		s.flow.t.Error("write after the transfer was released")
		return 0, errors.New("transfer released")
	}
	room := s.limit - int64(s.got.Len())
	if int64(len(p)) > room {
		s.got.Write(p[:room])
		return int(room), fmt.Errorf("transfer exceeds the allocated length (%s)", uploadCaptureSecretMarker)
	}
	return s.got.Write(p)
}

func (s *uploadCaptureTransfer) Close() error {
	s.closes++
	s.flow.calls = append(s.flow.calls, "transfer")
	ack := s.flow.ack
	if ack.Status != 200 {
		return fmt.Errorf("receiver status %d for %s: %s", ack.Status, s.flow.handle, ack.Body)
	}
	if string(ack.Body) != fmt.Sprintf("OK - %d", s.got.Len()) {
		return fmt.Errorf("receiver acknowledged %q for %s", ack.Body, s.flow.handle)
	}
	return nil
}

func (s *uploadCaptureTransfer) CloseWithError(error) error {
	s.aborts++
	return nil
}

// checkUploadCaptureRelease requires every allocated transfer to have been
// released exactly once.
func checkUploadCaptureRelease(t *testing.T, f *uploadCaptureFlow) {
	t.Helper()
	for i, s := range f.transfers {
		if s.released() != 1 {
			t.Errorf("transfer %d released %d times (close %d, abort %d)", i, s.released(), s.closes, s.aborts)
		}
	}
}

// checkUploadCaptureText requires text to hold no upload URL, recorded
// response content or synthetic secret.
func checkUploadCaptureText(t *testing.T, what, text string) {
	t.Helper()
	secrets := append(uploadWireSecrets(t), uploadCaptureSecretMarker, "https://", "upload_url")
	for _, s := range secrets {
		if strings.Contains(text, s) {
			t.Errorf("%s includes a handle, recorded content or a secret marker", what)
		}
	}
}

func TestUploadCaptureAttemptRecordedFlow(t *testing.T) {
	content := uploadCaptureContent(t)
	paths := newUploadCaptureSource(t, content, 1)
	size := int64(len(content))

	t.Run("attempt", func(t *testing.T) {
		f := newUploadCaptureFlow(t)
		req := uploadAttemptRequest{Identity: uploadCaptureIdentity, Path: paths[0], Size: size}
		got, err := runUploadAttempt(context.Background(), req, f.callbacks())
		if err != nil || got != (uploadAttemptResult{Delivered: true}) {
			t.Fatalf("recorded flow = %+v, %v; want delivered", got, err)
		}
		checkRecordedUploadFlow(t, f, content)
	})

	t.Run("batch", func(t *testing.T) {
		f := newUploadCaptureFlow(t)
		req := uploadBatchRequest{
			Workspace: uploadCaptureIdentity.Workspace, Target: uploadCaptureIdentity.Target, Attempt: uploadCaptureIdentity.Attempt,
			Files:  []uploadBatchFile{{File: uploadCaptureIdentity.File, Path: paths[0], Size: size}},
			Limits: surface.Limits{MaxFiles: 1, MaxFileBytes: size},
		}
		got, err := runUploadBatch(context.Background(), req, f.callbacks())
		want := []uploadBatchFileResult{{Attempted: true, Result: uploadAttemptResult{Delivered: true}}}
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("recorded batch = %+v, %v; want one delivered file", got, err)
		}
		checkRecordedUploadFlow(t, f, content)
	})
}

func checkRecordedUploadFlow(t *testing.T, f *uploadCaptureFlow, content []byte) {
	t.Helper()
	if want := []string{"allocate", "transfer", "complete"}; !slices.Equal(f.calls, want) {
		t.Fatalf("stages = %v, want %v", f.calls, want)
	}
	if !slices.Equal(f.lengths, []int64{int64(len(content))}) {
		t.Fatalf("allocation lengths = %v, want the recorded %d", f.lengths, len(content))
	}
	if f.pending == nil || *f.pending != uploadCaptureIdentity || f.fileID != uploadWireFileID {
		t.Fatalf("retained pending identity or allocated file ID differs from the recorded flow")
	}
	if !slices.Equal(f.completed, []string{uploadWireHandle}) {
		t.Fatal("completion did not receive the recorded allocation handle once")
	}
	s := f.transfers[0]
	if !bytes.Equal(s.got.Bytes(), content) || s.closes != 1 || s.aborts != 0 {
		t.Fatalf("transfer = %d bytes, close %d, abort %d; want the recorded bytes and one close", s.got.Len(), s.closes, s.aborts)
	}
}

func TestUploadCaptureAttemptNeverDeliversUnconfirmed(t *testing.T) {
	content := uploadCaptureContent(t)
	size := int64(len(content))
	synthetic := "https://files.example.invalid/upload/" + uploadCaptureSecretMarker
	other := func(change func(*uploadAttemptIdentity)) func(uploadAttemptIdentity) uploadAttemptIdentity {
		return func(id uploadAttemptIdentity) uploadAttemptIdentity {
			change(&id)
			return id
		}
	}
	doneFiles := func(fn func(files []any) []any) func(*uploadCaptureFlow) {
		return func(f *uploadCaptureFlow) {
			f.done.Body = mutateUploadWireBody(f.t, f.done.Body, func(d map[string]any) {
				d["files"] = fn(uploadWireCapturedFiles(f.t, d))
			})
		}
	}
	setFileID := func(id any) func(files []any) []any {
		return func(files []any) []any {
			file := files[0].(map[string]any)
			if id == nil {
				delete(file, "id")
			} else {
				file["id"] = id
			}
			return files
		}
	}
	var (
		allocOnly = []string{"allocate"}
		noDone    = []string{"allocate", "transfer"}
		all       = []string{"allocate", "transfer", "complete"}
	)
	cases := []struct {
		name      string
		size      int64 // 0: the recorded length
		change    func(*uploadCaptureFlow)
		stopped   uploadAttemptStage
		uncertain bool
		err       error
		calls     []string
	}{
		{
			name: "fixture-derived: allocation refused with ok false",
			change: func(f *uploadCaptureFlow) {
				f.alloc.Body = mutateUploadWireBody(f.t, f.alloc.Body, func(d map[string]any) { d["ok"] = false })
			},
			stopped: uploadAttemptAllocate, err: errUploadAttemptAllocation, calls: allocOnly,
		},
		{
			name: "allocation only: source length differs from the allocation", size: size - 1,
			stopped: uploadAttemptTransfer, err: errUploadSourceChanged, calls: allocOnly,
		},
		{
			name:    "allocation only: recorded allocation response replayed as completion",
			change:  func(f *uploadCaptureFlow) { f.done = loadUploadWireCapture(f.t, uploadWireURLCapture) },
			stopped: uploadAttemptComplete, uncertain: true, err: errUploadAttemptUncertain, calls: all,
		},
		{
			name:    "byte copy only: recorded byte acknowledgement replayed as completion",
			change:  func(f *uploadCaptureFlow) { f.done = loadUploadWireCapture(f.t, uploadWireBytesCapture) },
			stopped: uploadAttemptComplete, uncertain: true, err: errUploadAttemptUncertain, calls: all,
		},
		{
			name:    "fixture-derived: failed transfer close, receiver HTTP 500",
			change:  func(f *uploadCaptureFlow) { f.ack.Status = 500 },
			stopped: uploadAttemptTransfer, err: errUploadAttemptTransfer, calls: noDone,
		},
		{
			name:    "fixture-derived: failed transfer close, acknowledgement for fewer bytes",
			change:  func(f *uploadCaptureFlow) { f.ack.Body = []byte(fmt.Sprintf("OK - %d", size-1)) },
			stopped: uploadAttemptTransfer, err: errUploadAttemptTransfer, calls: noDone,
		},
		{
			name:    "fixture-derived: completion file ID missing",
			change:  doneFiles(setFileID(nil)),
			stopped: uploadAttemptComplete, uncertain: true, err: errUploadAttemptUncertain, calls: all,
		},
		{
			name:    "fixture-derived: completion file ID wrong",
			change:  doneFiles(setFileID("F0000000099")),
			stopped: uploadAttemptComplete, uncertain: true, err: errUploadAttemptUncertain, calls: all,
		},
		{
			name:    "fixture-derived: completion file ID duplicated",
			change:  doneFiles(func(files []any) []any { return append(files, files[0]) }),
			stopped: uploadAttemptComplete, uncertain: true, err: errUploadAttemptUncertain, calls: all,
		},
		{
			name: "fixture-derived: completion ok false",
			change: func(f *uploadCaptureFlow) {
				f.done.Body = mutateUploadWireBody(f.t, f.done.Body, func(d map[string]any) { d["ok"] = false })
			},
			stopped: uploadAttemptComplete, uncertain: true, err: errUploadAttemptUncertain, calls: all,
		},
		{
			name: "fixture-derived: pending attempt changed before completion",
			change: func(f *uploadCaptureFlow) {
				f.changePending = other(func(id *uploadAttemptIdentity) { id.Attempt = "attempt-capture-2" })
			},
			stopped: uploadAttemptComplete, uncertain: true, err: errUploadAttemptUncertain, calls: all,
		},
		{
			name: "fixture-derived: pending target channel changed before completion",
			change: func(f *uploadCaptureFlow) {
				f.changePending = other(func(id *uploadAttemptIdentity) { id.Target.Channel = "C0000000005" })
			},
			stopped: uploadAttemptComplete, uncertain: true, err: errUploadAttemptUncertain, calls: all,
		},
		{
			name: "fixture-derived: pending target thread changed before completion",
			change: func(f *uploadCaptureFlow) {
				f.changePending = other(func(id *uploadAttemptIdentity) { id.Target.Thread = "" })
			},
			stopped: uploadAttemptComplete, uncertain: true, err: errUploadAttemptUncertain, calls: all,
		},
		{
			name:    "fixture-derived: completion echoes another allocation handle",
			change:  func(f *uploadCaptureFlow) { f.changeHandle = uploadWireHandle },
			stopped: uploadAttemptComplete, uncertain: true, err: errUploadAttemptUncertain, calls: all,
		},
		{
			name:    "lost completion response",
			change:  func(f *uploadCaptureFlow) { f.lostCompletion = true },
			stopped: uploadAttemptComplete, uncertain: true, err: errUploadAttemptUncertain, calls: all,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			paths := newUploadCaptureSource(t, content, 1)
			f := newUploadCaptureFlow(t)
			// Fixture-derived: a URL-shaped synthetic secret replaces the
			// recorded (already redacted) upload_url, so a leak is visible.
			f.alloc.Body = mutateUploadWireBody(f.t, f.alloc.Body, func(d map[string]any) { d["upload_url"] = synthetic })
			if tc.change != nil {
				tc.change(f)
			}
			req := uploadAttemptRequest{Identity: uploadCaptureIdentity, Path: paths[0], Size: size}
			if tc.size != 0 {
				req.Size = tc.size
			}
			got, err := runUploadAttempt(context.Background(), req, f.callbacks())
			want := uploadAttemptResult{Uncertain: tc.uncertain, Stopped: tc.stopped}
			if got != want || !errors.Is(err, tc.err) {
				t.Fatalf("result = %+v, %v; want %+v, %v", got, err, want, tc.err)
			}
			if !slices.Equal(f.calls, tc.calls) {
				t.Fatalf("stages = %v, want %v", f.calls, tc.calls)
			}
			if len(f.completed) > 1 || slices.Contains(f.calls[1:], "allocate") {
				t.Fatal("a stage was retried")
			}
			checkUploadCaptureRelease(t, f)
			checkUploadCaptureText(t, "error", err.Error())
			checkUploadCaptureText(t, "result", fmt.Sprintf("%v %+v %#v", got, got, got))
		})
	}
}

func TestUploadCaptureBatchPreflightAllocatesNothing(t *testing.T) {
	content := uploadCaptureContent(t)
	size := int64(len(content))
	for _, tc := range []struct {
		name   string
		files  int
		limits surface.Limits
		want   uploadRefusal
	}{
		{"over count", 2, surface.Limits{MaxFiles: 1, MaxFileBytes: size}, uploadTooManyFiles},
		{"over bytes", 1, surface.Limits{MaxFiles: 1, MaxFileBytes: size - 1}, uploadFileTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			paths := newUploadCaptureSource(t, content, tc.files)
			f := newUploadCaptureFlow(t)
			req := uploadBatchRequest{
				Workspace: uploadCaptureIdentity.Workspace, Target: uploadCaptureIdentity.Target,
				Attempt: uploadCaptureIdentity.Attempt, Limits: tc.limits,
			}
			for i, path := range paths {
				req.Files = append(req.Files, uploadBatchFile{File: fmt.Sprintf("name-%d", i+5), Path: path, Size: size})
			}
			got, err := runUploadBatch(context.Background(), req, f.callbacks())
			var limitErr *uploadLimitError
			if !errors.As(err, &limitErr) || limitErr.Condition != tc.want {
				t.Fatalf("err = %v, want preflight refusal %d", err, tc.want)
			}
			if len(f.calls) != 0 || len(f.transfers) != 0 {
				t.Fatalf("stages = %v, want no allocation", f.calls)
			}
			if !slices.Equal(got, make([]uploadBatchFileResult, tc.files)) {
				t.Fatalf("results = %+v, want nothing attempted", got)
			}
			checkUploadCaptureText(t, "error", err.Error())
			checkUploadCaptureText(t, "results", fmt.Sprintf("%v %+v %#v", got, got, got))
		})
	}
}

func TestUploadCaptureBatchStopsAfterUncertainCompletion(t *testing.T) {
	content := uploadCaptureContent(t)
	size := int64(len(content))
	paths := newUploadCaptureSource(t, content, 2)
	f := newUploadCaptureFlow(t)
	f.lostCompletion = true
	req := uploadBatchRequest{
		Workspace: uploadCaptureIdentity.Workspace, Target: uploadCaptureIdentity.Target, Attempt: uploadCaptureIdentity.Attempt,
		Files: []uploadBatchFile{
			{File: "name-5", Path: paths[0], Size: size},
			{File: "name-6", Path: paths[1], Size: size},
		},
		Limits: surface.Limits{MaxFiles: 2, MaxFileBytes: size},
	}
	got, err := runUploadBatch(context.Background(), req, f.callbacks())
	want := []uploadBatchFileResult{
		{Attempted: true, Result: uploadAttemptResult{Uncertain: true, Stopped: uploadAttemptComplete}},
		{},
	}
	if !errors.Is(err, errUploadAttemptUncertain) || !slices.Equal(got, want) {
		t.Fatalf("batch = %+v, %v; want first uncertain, second not attempted", got, err)
	}
	if want := []string{"allocate", "transfer", "complete"}; !slices.Equal(f.calls, want) {
		t.Fatalf("stages = %v, want %v and no retry", f.calls, want)
	}
	checkUploadCaptureRelease(t, f)
	checkUploadCaptureText(t, "error", err.Error())
	checkUploadCaptureText(t, "results", fmt.Sprintf("%v %+v %#v", got, got, got))
}
