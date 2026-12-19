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
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/surface"
)

// These tests run two upload batches at the same time through the real entry
// point, runUploadWireBatch, with its default source opener over disposable
// regular files. Both batches talk to one fake Slack transport that keeps a
// ledger per allocated upload, and a schedule of barriers fixes the order in
// which the two batches' allocations, byte transfers and completions
// interleave, so every run is the same run.
//
// Batch A's first file replays the committed captures unchanged (00156
// allocation, 00157 byte acknowledgement, 00158 completion). Every other file's
// allocation, acknowledgement and completion is "fixture-derived": the same
// recorded bodies with only the identities changed (file ID, upload URL,
// filename, length, target). Faults named "synthetic" are injected; none is
// recorded service behavior, and no case reaches a real workspace.
//
// Both batches use the same opaque file identities (file-1, file-2), so only
// their workspace-target-attempt binding keeps them apart.

const concBatchSecret = "synthetic-concurrent-secret-2880"

// concBatchStallTimeout bounds every wait on the schedule. It is reached only
// when the code under test makes a call the schedule did not plan.
const concBatchStallTimeout = 10 * time.Second

type concBatchFile struct {
	key       string // "A1": batch and position, the only name failures print
	batch     *concBatch
	id        uploadAttemptIdentity
	path      string
	content   []byte
	filename  string
	fileID    string
	handle    string
	allocReq  json.RawMessage
	allocBody []byte
	ack       uploadWireCapture
	doneReq   json.RawMessage
	doneBody  []byte
}

type concBatch struct {
	name  string // "A" or "B"
	dir   string
	req   uploadWireBatchRequest
	files []*concBatchFile
	// calls counts this batch's transport calls per stage, so the schedule
	// label of a call does not depend on what the call claims to be.
	calls map[string]int
}

// concBatchUpload is the transport's record of one allocated upload.
type concBatchUpload struct {
	allocations int
	transfers   int
	got         bytes.Buffer
	closes      int
	aborts      int
	completions []concBatchCompletion
}

// concBatchCompletion is one completion request the transport received for an
// upload: the batch whose transport sent it and the request itself.
type concBatchCompletion struct {
	batch   string
	request []byte
}

type concBatchRun struct {
	t        *testing.T
	batches  []*concBatch
	sentinel string
	sched    *concBatchSchedule

	mu         sync.Mutex
	byHandle   map[string]*concBatchFile
	byFileID   map[string]*concBatchFile
	ledger     map[string]*concBatchUpload // by file key
	violations []string
	// answer, if set, changes the completion answer of one file. It runs
	// while that file holds its schedule turn.
	answer func(f *concBatchFile, body []byte) ([]byte, error)
	// onComplete, if set, runs when a file's completion call arrives.
	onComplete func(f *concBatchFile)
	cancel     map[string]context.CancelFunc
	logged     bytes.Buffer
}

func newConcBatchRun(t *testing.T, steps []string) *concBatchRun {
	t.Helper()
	recorded := uploadCaptureContent(t)
	alloc, ack, done := loadUploadWireCapture(t, uploadWireURLCapture), loadUploadWireCapture(t, uploadWireBytesCapture), loadUploadWireCapture(t, uploadWireDoneCapture)
	allocReq, doneReq := capturedRequestBody(t, uploadWireURLCapture), capturedRequestBody(t, uploadWireDoneCapture)
	r := &concBatchRun{
		t: t, sched: newConcBatchSchedule(steps),
		byHandle: map[string]*concBatchFile{}, byFileID: map[string]*concBatchFile{},
		ledger: map[string]*concBatchUpload{}, cancel: map[string]context.CancelFunc{},
	}
	r.sentinel = filepath.Join(t.TempDir(), "unrelated-sentinel")
	sentinelContent := []byte("unrelated sentinel " + concBatchSecret)
	if err := os.WriteFile(r.sentinel, sentinelContent, 0600); err != nil {
		t.Fatal(err)
	}
	targets := map[string]surface.Conversation{
		// A: the recorded target. B: fixture-derived, another channel and thread.
		"A": uploadCaptureIdentity.Target,
		"B": {Channel: "C0000000099", Thread: "1000000003.000001"},
	}
	suffix := map[string]string{"A1": "", "A2": "a", "B1": "bb", "B2": "bbb"}
	for _, name := range []string{"A", "B"} {
		b := &concBatch{name: name, dir: t.TempDir(), calls: map[string]int{}}
		b.req = uploadWireBatchRequest{
			Workspace: uploadCaptureIdentity.Workspace, Target: targets[name],
			Attempt: "attempt-concurrent-" + strings.ToLower(name),
		}
		for i := range 2 {
			key := fmt.Sprintf("%s%d", name, i+1)
			f := &concBatchFile{
				key: key, batch: b,
				id: uploadAttemptIdentity{
					Workspace: b.req.Workspace, Target: b.req.Target, Attempt: b.req.Attempt, File: fmt.Sprintf("file-%d", i+1),
				},
				path:    filepath.Join(b.dir, fmt.Sprintf("private-source-%d.txt", i+1)),
				content: append(slices.Clone(recorded), suffix[key]...),
				// A1 keeps every recorded value; the others are fixture-derived.
				filename: "name-5", fileID: uploadWireFileID, handle: uploadWireHandle,
				allocReq: allocReq, allocBody: alloc.Body, ack: ack, doneReq: doneReq, doneBody: done.Body,
			}
			if key != "A1" {
				n := len(f.content)
				f.filename = "name-" + strings.ToLower(key)
				f.fileID = "F0000000" + key + "0"
				f.handle = uploadWireHandle + "-" + strings.ToLower(key)
				f.allocReq = mutateUploadWireBody(t, allocReq, func(d map[string]any) { d["filename"], d["length"] = f.filename, n })
				f.allocBody = mutateUploadWireBody(t, alloc.Body, func(d map[string]any) { d["file_id"], d["upload_url"] = f.fileID, f.handle })
				f.ack.Body = []byte(fmt.Sprintf("OK - %d", n))
				f.doneReq = mutateUploadWireBody(t, doneReq, func(d map[string]any) {
					d["channel_id"], d["thread_ts"] = b.req.Target.Channel, b.req.Target.Thread
					d["files"] = []any{map[string]any{"id": f.fileID, "title": f.filename}}
				})
				f.doneBody = mutateUploadWireBody(t, done.Body, func(d map[string]any) {
					uploadWireCapturedFiles(t, d)[0].(map[string]any)["id"] = f.fileID
				})
			}
			if err := os.WriteFile(f.path, f.content, 0600); err != nil {
				t.Fatal(err)
			}
			r.byHandle[f.handle], r.byFileID[f.fileID], r.ledger[key] = f, f, &concBatchUpload{}
			b.files = append(b.files, f)
			// The display metadata is explicit, never the source's name.
			b.req.Files = append(b.req.Files, uploadWireBatchFile{
				File: f.id.File, Path: f.path, Size: int64(len(f.content)), Filename: f.filename, Title: f.filename,
			})
		}
		b.req.Limits = surface.Limits{MaxFiles: 2, MaxFileBytes: int64(len(recorded) + len(suffix["B2"]))}
		r.batches = append(r.batches, b)
	}
	t.Cleanup(func() {
		if got, err := os.ReadFile(r.sentinel); err != nil || !bytes.Equal(got, sentinelContent) {
			t.Errorf("unrelated sentinel changed: %v", err != nil)
		}
		for _, b := range r.batches {
			if entries, err := os.ReadDir(b.dir); err != nil || len(entries) != len(b.files) {
				t.Errorf("batch %s source directory changed", b.name)
			}
			for _, f := range b.files {
				if got, err := os.ReadFile(f.path); err != nil || !bytes.Equal(got, f.content) {
					t.Errorf("%s source bytes changed", f.key)
				}
				if st, err := os.Lstat(f.path); err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 {
					t.Errorf("%s source mode changed", f.key)
				}
			}
		}
	})
	return r
}

func (r *concBatchRun) violate(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.violations = append(r.violations, fmt.Sprintf(format, args...))
}

// turn runs fn while the batch holds the named schedule step. A call the
// schedule does not plan, or a stall, fails without running fn.
func (r *concBatchRun) turn(label string, fn func()) bool {
	if !r.sched.wait(label) {
		return false
	}
	defer r.sched.advance()
	fn()
	return true
}

// label names a batch's next call of a stage by its position in the batch.
func (b *concBatch) label(stage string) (string, int) {
	b.calls[stage]++
	return fmt.Sprintf("%s%d.%s", b.name, b.calls[stage], stage), b.calls[stage] - 1
}

// io is batch b's view of the shared transport. Each answer is decided by the
// upload a request names (its handle or file ID), never by which batch asks;
// a request that names another batch's upload is recorded as a violation.
func (r *concBatchRun) io(b *concBatch) uploadWireAttemptIO {
	var mu sync.Mutex // the executor calls one batch's transport serially
	label := func(stage string) (string, int) {
		mu.Lock()
		defer mu.Unlock()
		return b.label(stage)
	}
	return uploadWireAttemptIO{
		allocate: func(_ context.Context, request []byte) (status int, body []byte, err error) {
			l, i := label("allocate")
			err = errors.New(concBatchSecret)
			r.turn(l, func() {
				if i >= len(b.files) {
					r.violate("%s: allocation beyond the batch", l)
					return
				}
				f := b.files[i]
				if !sameJSON(request, f.allocReq) {
					r.violate("%s: allocation request is not %s's", l, f.key)
					return
				}
				r.mu.Lock()
				r.ledger[f.key].allocations++
				r.mu.Unlock()
				status, body, err = 200, slices.Clone(f.allocBody), nil
			})
			return status, body, err
		},
		transfer: func(_ context.Context, id uploadAttemptIdentity, handle string, length int64) (sink uploadTransfer, err error) {
			l, _ := label("transfer")
			err = errors.New(concBatchSecret)
			r.turn(l, func() {
				r.mu.Lock()
				f := r.byHandle[handle]
				r.mu.Unlock()
				switch {
				case f == nil:
					r.violate("%s: transfer to an unknown handle", l)
				case f.batch != b:
					r.violate("%s: batch %s transferred to %s's handle", l, b.name, f.key)
				case id != f.id || length != int64(len(f.content)):
					r.violate("%s: transfer to %s's handle with another identity or length", l, f.key)
				default:
					r.mu.Lock()
					r.ledger[f.key].transfers++
					r.mu.Unlock()
					sink, err = &concBatchSink{run: r, file: f}, nil
				}
			})
			return sink, err
		},
		complete: func(_ context.Context, request []byte) (status int, body []byte, err error) {
			l, _ := label("complete")
			err = errors.New(concBatchSecret)
			var f *concBatchFile
			if !r.turn(l, func() {
				var wire uploadCompletionRequestWire
				if json.Unmarshal(request, &wire) != nil || len(wire.Files) != 1 {
					r.violate("%s: unreadable completion request", l)
					return
				}
				r.mu.Lock()
				f = r.byFileID[wire.Files[0].ID]
				if f != nil {
					up := r.ledger[f.key]
					up.completions = append(up.completions, concBatchCompletion{batch: b.name, request: slices.Clone(request)})
				}
				r.mu.Unlock()
				if f == nil {
					r.violate("%s: completion of an unknown file ID", l)
				} else if r.onComplete != nil {
					r.onComplete(f)
				}
			}) || f == nil {
				return 0, nil, err
			}
			// The completion stays in flight until its answer step, so the
			// other batch's steps run in between.
			r.turn(strings.TrimSuffix(l, ".complete")+".answer", func() {
				body, err = slices.Clone(f.doneBody), nil
				if r.answer != nil {
					body, err = r.answer(f, body)
				}
				if err == nil {
					status = 200
				}
			})
			return status, body, err
		},
	}
}

// concBatchSink is the transport's byte receiver for one allocated upload.
type concBatchSink struct {
	run  *concBatchRun
	file *concBatchFile
}

func (s *concBatchSink) Write(p []byte) (written int, err error) {
	err = errors.New(concBatchSecret)
	s.run.turn(s.file.key+".write", func() {
		s.run.mu.Lock()
		defer s.run.mu.Unlock()
		written, err = s.run.ledger[s.file.key].got.Write(p)
	})
	return written, err
}

func (s *concBatchSink) Close() (err error) {
	err = errors.New(concBatchSecret)
	s.run.turn(s.file.key+".close", func() {
		s.run.mu.Lock()
		defer s.run.mu.Unlock()
		up := s.run.ledger[s.file.key]
		up.closes++
		// The receiver acknowledges, as recorded, the bytes it received.
		if s.file.ack.Status == 200 && string(s.file.ack.Body) == fmt.Sprintf("OK - %d", up.got.Len()) {
			err = nil
		}
	})
	return err
}

func (s *concBatchSink) CloseWithError(error) error {
	s.run.mu.Lock()
	defer s.run.mu.Unlock()
	s.run.ledger[s.file.key].aborts++
	return nil
}

type concBatchOutcome struct {
	results []uploadBatchFileResult
	err     error
}

// start runs both batches at once, each with its own context and its own view
// of the shared transport, and returns when both returned and no helper waits.
func (r *concBatchRun) start() map[string]concBatchOutcome {
	r.t.Helper()
	prev := log.Writer()
	log.SetOutput(&r.logged)
	defer log.SetOutput(prev)
	var wg sync.WaitGroup
	out := make([]concBatchOutcome, len(r.batches))
	for i, b := range r.batches {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r.cancel[b.name] = cancel
		transport := r.io(b)
		wg.Add(1)
		go func() {
			defer wg.Done()
			results, err := runUploadWireBatch(ctx, b.req, transport)
			out[i] = concBatchOutcome{results, err}
		}()
	}
	finished := make(chan struct{})
	go func() { wg.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(3 * concBatchStallTimeout):
		r.sched.stall("batches did not return")
		<-finished
		r.t.Fatal("batches did not return")
	}
	if failure, pos, waiting := r.sched.state(); failure != "" || pos != len(r.sched.steps) || waiting != 0 {
		r.t.Fatalf("schedule: %s; stopped at step %d of %d; %d helpers still waiting", failure, pos, len(r.sched.steps), waiting)
	}
	return map[string]concBatchOutcome{"A": out[0], "B": out[1]}
}

type concBatchState uint8

const (
	concUntouched concBatchState = iota
	concDelivered
	concUncertain
)

// audit compares the ledger with what each file's state requires and returns
// the violations. A message names files and batches by key only.
func (r *concBatchRun) audit(want map[string]concBatchState) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	problems := slices.Clone(r.violations)
	for _, b := range r.batches {
		for _, f := range b.files {
			up := r.ledger[f.key]
			if want[f.key] == concUntouched {
				if up.allocations+up.transfers+up.got.Len()+up.closes+up.aborts+len(up.completions) != 0 {
					problems = append(problems, f.key+": touched after its batch stopped")
				}
				continue
			}
			if up.allocations != 1 || up.transfers != 1 || up.closes != 1 || up.aborts != 0 {
				problems = append(problems, fmt.Sprintf("%s: allocations=%d transfers=%d closes=%d aborts=%d, want one each and no abort",
					f.key, up.allocations, up.transfers, up.closes, up.aborts))
			}
			if !bytes.Equal(up.got.Bytes(), f.content) {
				problems = append(problems, f.key+": received bytes are not its own source's")
			}
			if len(up.completions) != 1 {
				problems = append(problems, fmt.Sprintf("%s: %d completion requests, want exactly one", f.key, len(up.completions)))
				continue
			}
			if c := up.completions[0]; c.batch != b.name || !sameJSON(c.request, f.doneReq) {
				problems = append(problems, fmt.Sprintf("%s: completed by batch %s or for another target, file or title", f.key, c.batch))
			}
		}
	}
	return problems
}

// digest summarizes one batch's ledger without bytes, handles or paths, so
// two runs can be compared and printed.
func (r *concBatchRun) digest(name string) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, b := range r.batches {
		if b.name != name {
			continue
		}
		for _, f := range b.files {
			up := r.ledger[f.key]
			own := len(up.completions) == 1 && up.completions[0].batch == name && sameJSON(up.completions[0].request, f.doneReq)
			out = append(out, fmt.Sprintf("%s alloc=%d transfer=%d own-bytes=%t closes=%d aborts=%d completions=%d own-completion=%t",
				f.key, up.allocations, up.transfers, bytes.Equal(up.got.Bytes(), f.content), up.closes, up.aborts, len(up.completions), own))
		}
	}
	return out
}

func (r *concBatchRun) secrets() []string {
	secrets := append(uploadWireSecrets(r.t), concBatchSecret, r.sentinel, "unrelated-sentinel", "private-source-")
	for _, b := range r.batches {
		secrets = append(secrets, b.dir)
		for _, f := range b.files {
			secrets = append(secrets, f.handle, string(f.content), string(f.allocBody), string(f.doneBody))
		}
	}
	return secrets
}

// checkRedaction fails if a returned error or result, the log, or a test
// message names a source path, file text, an upload handle or response text.
func (r *concBatchRun) checkRedaction(values ...any) {
	r.t.Helper()
	texts := []string{r.logged.String()}
	for _, value := range values {
		for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
			texts = append(texts, fmt.Sprintf(format, value))
		}
	}
	for _, text := range texts {
		for _, secret := range r.secrets() {
			if strings.Contains(text, secret) {
				r.t.Fatal("an error, result, log or test message disclosed a path, file text, handle or response text")
			}
		}
	}
}

// concBatchSteps interleaves both batches: allocation, transfer, bytes,
// close, and a completion in flight while the other batch completes. With
// aStops, batch A stops after its first file and only batch B goes on.
func concBatchSteps(aStops bool) []string {
	steps := []string{
		"A1.allocate", "B1.allocate", "B1.transfer", "A1.transfer", "A1.write", "B1.write",
		"A1.close", "A1.complete", "B1.close", "B1.complete", "B1.answer", "A1.answer",
	}
	if aStops {
		return append(steps, "B2.allocate", "B2.transfer", "B2.write", "B2.close", "B2.complete", "B2.answer")
	}
	return append(steps,
		"B2.allocate", "A2.allocate", "A2.transfer", "B2.transfer", "B2.write", "A2.write",
		"B2.close", "A2.close", "A2.complete", "B2.complete", "A2.answer", "B2.answer")
}

var (
	concDeliveredResult = uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Delivered: true}}
	concUncertainResult = uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Uncertain: true, Stopped: uploadAttemptComplete}}
)

// TestUploadConcurrentBatchesStayIsolated fails if two batches running at the
// same time, interleaved step by step, exchange an allocation, a handle, bytes,
// a target or a completion, or report a file delivered that its own batch's
// completion did not confirm.
func TestUploadConcurrentBatchesStayIsolated(t *testing.T) {
	r := newConcBatchRun(t, concBatchSteps(false))
	got := r.start()
	for _, name := range []string{"A", "B"} {
		if got[name].err != nil || !reflect.DeepEqual(got[name].results, []uploadBatchFileResult{concDeliveredResult, concDeliveredResult}) {
			t.Fatalf("batch %s = %+v, %v; want both files delivered", name, got[name].results, got[name].err != nil)
		}
	}
	want := map[string]concBatchState{"A1": concDelivered, "A2": concDelivered, "B1": concDelivered, "B2": concDelivered}
	if problems := r.audit(want); len(problems) != 0 {
		t.Fatalf("ledger: %v", problems)
	}
	r.checkRedaction(got["A"].err, got["A"].results, got["B"].err, got["B"].results)
}

// TestUploadConcurrentBatchesOneStops fails if a batch whose completion is lost,
// cancelled or answered for another batch's file is retried, reported
// delivered, or goes on to its next file, or if the other batch's outcome
// changes, or if either batch changes a source or an unrelated file.
func TestUploadConcurrentBatchesOneStops(t *testing.T) {
	baseline := newConcBatchRun(t, concBatchSteps(false))
	baseOut := baseline.start()
	for _, tt := range []struct {
		name  string
		setup func(*concBatchRun)
		err   error
	}{
		{"synthetic: batch A's completion response lost", func(r *concBatchRun) {
			r.answer = func(f *concBatchFile, body []byte) ([]byte, error) {
				if f.key == "A1" {
					return nil, errors.New(concBatchSecret)
				}
				return body, nil
			}
		}, errUploadAttemptUncertain},
		{"synthetic: batch A cancelled while its completion is in flight", func(r *concBatchRun) {
			r.onComplete = func(f *concBatchFile) {
				if f.key == "A1" {
					r.cancel["A"]()
				}
			}
		}, errUploadAttemptUncertain},
		// Control: the confirmation is real, but bound to batch B's file.
		{"fixture-derived control: batch A answered with batch B's completion binding", func(r *concBatchRun) {
			r.answer = func(f *concBatchFile, body []byte) ([]byte, error) {
				if f.key == "A1" {
					return slices.Clone(r.batches[1].files[0].doneBody), nil
				}
				return body, nil
			}
		}, errUploadAttemptUncertain},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newConcBatchRun(t, concBatchSteps(true))
			tt.setup(r)
			got := r.start()
			if a := got["A"]; !errors.Is(a.err, tt.err) || !reflect.DeepEqual(a.results, []uploadBatchFileResult{concUncertainResult, {}}) {
				t.Fatalf("batch A = %+v; want first file uncertain, second not attempted", a.results)
			}
			if b := got["B"]; b.err != baseOut["B"].err || !reflect.DeepEqual(b.results, baseOut["B"].results) {
				t.Fatalf("batch B = %+v; want its outcome without the fault, %+v", b.results, baseOut["B"].results)
			}
			want := map[string]concBatchState{"A1": concUncertain, "A2": concUntouched, "B1": concDelivered, "B2": concDelivered}
			if problems := r.audit(want); len(problems) != 0 {
				t.Fatalf("ledger: %v", problems)
			}
			if b, base := r.digest("B"), baseline.digest("B"); !slices.Equal(b, base) {
				t.Fatalf("batch B's ledger changed: %v, want %v", b, base)
			}
			r.checkRedaction(got["A"].err, got["A"].results, got["B"].err, got["B"].results)
		})
	}
}

// TestUploadConcurrentBatchesAuditDetectsExchange is the control for the
// ledger audit: a run whose completions or bytes were exchanged between the
// two batches must fail it, and its messages must stay redacted.
func TestUploadConcurrentBatchesAuditDetectsExchange(t *testing.T) {
	want := map[string]concBatchState{"A1": concDelivered, "A2": concDelivered, "B1": concDelivered, "B2": concDelivered}
	for _, tt := range []struct {
		name     string
		exchange func(a, b *concBatchUpload)
	}{
		{"completion binding", func(a, b *concBatchUpload) { a.completions, b.completions = b.completions, a.completions }},
		{"received bytes", func(a, b *concBatchUpload) {
			ab, bb := slices.Clone(a.got.Bytes()), slices.Clone(b.got.Bytes())
			a.got.Reset()
			b.got.Reset()
			a.got.Write(bb)
			b.got.Write(ab)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newConcBatchRun(t, concBatchSteps(false))
			r.start()
			if problems := r.audit(want); len(problems) != 0 {
				t.Fatalf("clean run fails the audit: %v", problems)
			}
			tt.exchange(r.ledger["A1"], r.ledger["B1"])
			problems := r.audit(want)
			if len(problems) == 0 {
				t.Fatal("audit accepted an exchange between the batches")
			}
			for _, key := range []string{"A1", "B1"} {
				if !slices.ContainsFunc(problems, func(p string) bool { return strings.HasPrefix(p, key+":") }) {
					t.Fatalf("audit did not name %s: %v", key, problems)
				}
			}
			r.checkRedaction(problems)
		})
	}
}

// concBatchSchedule admits one transport step at a time, in its planned order.
type concBatchSchedule struct {
	steps []string

	mu      sync.Mutex
	pos     int
	moved   chan struct{}
	failure string
	waiting int
}

func newConcBatchSchedule(steps []string) *concBatchSchedule {
	return &concBatchSchedule{steps: steps, moved: make(chan struct{})}
}

// wait blocks until label is the current step. It returns false at once for a
// call the remaining schedule does not plan, and after a stall.
func (s *concBatchSchedule) wait(label string) bool {
	timer := time.NewTimer(concBatchStallTimeout)
	defer timer.Stop()
	s.mu.Lock()
	s.waiting++
	defer func() { s.mu.Lock(); s.waiting--; s.mu.Unlock() }()
	for {
		switch {
		case s.failure != "":
			s.mu.Unlock()
			return false
		case !slices.Contains(s.steps[s.pos:], label):
			s.failLocked("unplanned call " + label)
			s.mu.Unlock()
			return false
		case s.steps[s.pos] == label:
			s.mu.Unlock()
			return true
		}
		moved := s.moved
		s.mu.Unlock()
		select {
		case <-moved:
		case <-timer.C:
			s.stall("stalled waiting for " + label)
		}
		s.mu.Lock()
	}
}

func (s *concBatchSchedule) advance() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pos++
	close(s.moved)
	s.moved = make(chan struct{})
}

func (s *concBatchSchedule) stall(reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failLocked(reason)
}

func (s *concBatchSchedule) failLocked(reason string) {
	if s.failure == "" {
		s.failure = reason
	}
	close(s.moved)
	s.moved = make(chan struct{})
}

func (s *concBatchSchedule) state() (failure string, pos, waiting int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failure, s.pos, s.waiting
}
