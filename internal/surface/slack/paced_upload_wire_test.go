package slack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// These tests run runPacedUploadWireBatch over wireBatchReplay: file 1 is the
// recorded flow (bot captures 00156-00158), files 2 and 3 are its labelled
// fixture-derived copies. Every request body is compared with the captured
// one, and every response goes through the shipped decoders. Admission
// refusals, lost results and cancellations are synthetic; each changed
// response body is labelled where it is made. No case is service evidence of
// Slack's rate limiting: the callbacks carry no headers, and none is invented.
//
// Removing a guard fails a named test:
//   - admission before each API call (pacedUploadWireCall's callPaced):
//     TestPacedUploadWireAdmitsEachCapturedCall and
//     TestPacedUploadWireSharesWorkspacePacer;
//   - no call after a refused admission (callPaced returning on wait's error):
//     TestPacedUploadWireRefusedAdmissionCallsNothing;
//   - a single attempt per call (maxAttempts 1, uncertain writes stop):
//     TestPacedUploadWireNeverReplaysUnconfirmedResults.

// uploadPacedAdmission logs each admission into the replay's call log, so its
// order against the callbacks shows. refuse, if set, sees the method and its
// 1-based admission count; next, if set, is the real admission.
type uploadPacedAdmission struct {
	t         *testing.T
	log       *[]string
	counts    map[string]int
	refuse    func(method string, n int) error
	next      pacedAdmission
	cooldowns []string
}

func newUploadPacedAdmission(t *testing.T, log *[]string) *uploadPacedAdmission {
	return &uploadPacedAdmission{t: t, log: log, counts: map[string]int{}}
}

func (a *uploadPacedAdmission) wait(ctx context.Context, channel, method string) error {
	if channel != "" {
		a.t.Errorf("upload admission used a channel key")
	}
	*a.log = append(*a.log, "admit "+method)
	a.counts[method]++
	if a.refuse != nil {
		if err := a.refuse(method, a.counts[method]); err != nil {
			return err
		}
	}
	if a.next != nil {
		return a.next.wait(ctx, channel, method)
	}
	return nil
}

func (a *uploadPacedAdmission) retryAfter(method string, delay time.Duration) {
	a.cooldowns = append(a.cooldowns, fmt.Sprintf("%s %s", method, delay))
	if a.next != nil {
		a.next.retryAfter(method, delay)
	}
}

// countUploadWireIO counts every raw API callback invocation, before the
// replay can refuse a repeated call without logging it.
func countUploadWireIO(io uploadWireAttemptIO, counts map[string]int, at func(string)) uploadWireAttemptIO {
	count := func(stage string, call func(context.Context, []byte) (int, []byte, error)) func(context.Context, []byte) (int, []byte, error) {
		return func(ctx context.Context, request []byte) (int, []byte, error) {
			counts[stage]++
			if at != nil {
				at(stage)
			}
			return call(ctx, request)
		}
	}
	return uploadWireAttemptIO{allocate: count("allocate", io.allocate), transfer: io.transfer, complete: count("complete", io.complete)}
}

// pacedFlow is wireBatchReplay.flow with each API call's admission before it,
// and none for the byte transfer.
func pacedFlow(f *wireBatchReplay, files ...int) []string {
	var calls []string
	for _, i := range files {
		name := f.files[i].file.File
		calls = append(calls, "admit "+uploadAllocationMethod, "allocate:"+name, "transfer:"+name, "write", "close",
			"admit "+uploadCompletionMethod, "complete:"+name)
	}
	return calls
}

func TestPacedUploadWireAdmitsEachCapturedCall(t *testing.T) {
	f := newWireBatchReplay(t)
	admission := newUploadPacedAdmission(t, &f.calls)
	raw := map[string]int{}
	got, err := runPacedUploadWireBatch(context.Background(), admission, f.req, countUploadWireIO(f.io(), raw, nil))
	delivered := uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Delivered: true}}
	if err != nil || !reflect.DeepEqual(got, []uploadBatchFileResult{delivered, delivered, delivered}) {
		t.Fatalf("batch = %+v, %v; want every file delivered", got, err)
	}
	// Each API call is admitted on its own method key immediately before it;
	// the byte transfer is admitted under no method.
	if want := pacedFlow(f, 0, 1, 2); !slices.Equal(f.calls, want) {
		t.Fatalf("calls = %v, want %v", f.calls, want)
	}
	if want := map[string]int{"allocate": 3, "complete": 3}; !reflect.DeepEqual(raw, want) {
		t.Fatalf("raw API calls = %v, want %v", raw, want)
	}
	for _, file := range f.files {
		if !bytes.Equal(file.sink.got.Bytes(), file.content) || file.sink.closes != 1 || file.sink.aborts != 0 {
			t.Fatalf("%s transfer differs from its source", file.file.File)
		}
	}
	if len(admission.cooldowns) != 0 {
		t.Fatalf("cooldowns = %v, want none", admission.cooldowns)
	}
	checkWireBatchRedaction(t, err, got)
}

func TestPacedUploadWireValidatesBeforeAdmission(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*wireBatchReplay, *uploadPacedAdmission, *uploadWireAttemptIO) pacedAdmission
		err    error
	}{
		{"no admission", func(*wireBatchReplay, *uploadPacedAdmission, *uploadWireAttemptIO) pacedAdmission { return nil }, errPacedInvalid},
		{"last file without a title", func(f *wireBatchReplay, a *uploadPacedAdmission, _ *uploadWireAttemptIO) pacedAdmission {
			f.req.Files[2].Title = ""
			return a
		}, errUploadBatchInput},
		{"too many files", func(f *wireBatchReplay, a *uploadPacedAdmission, _ *uploadWireAttemptIO) pacedAdmission {
			f.req.Limits.MaxFiles = 2
			return a
		}, nil},
		{"no completion callback", func(_ *wireBatchReplay, a *uploadPacedAdmission, io *uploadWireAttemptIO) pacedAdmission {
			io.complete = nil
			return a
		}, errUploadBatchInput},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newWireBatchReplay(t)
			io := f.io()
			admission := tt.change(f, newUploadPacedAdmission(t, &f.calls), &io)
			got, err := runPacedUploadWireBatch(context.Background(), admission, f.req, io)
			if err == nil || (tt.err != nil && !errors.Is(err, tt.err)) || !reflect.DeepEqual(got, make([]uploadBatchFileResult, 3)) {
				t.Fatalf("batch = %+v, %v; want refused before any file (%v)", got, err, tt.err)
			}
			if len(f.calls) != 0 {
				t.Fatalf("calls = %v, want no admission or callback", f.calls)
			}
		})
	}
}

func TestPacedUploadWireRefusedAdmissionCallsNothing(t *testing.T) {
	refusedAllocation := uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Stopped: uploadAttemptAllocate}}
	refusedCompletion := uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Stopped: uploadAttemptComplete, Uncertain: true}}
	for _, tt := range []struct {
		name   string
		method string
		cancel bool
		want   uploadBatchFileResult
		err    error
		calls  []string // after the first file's paced flow
		raw    map[string]int
	}{
		{"synthetic: allocation admission refused", uploadAllocationMethod, false, refusedAllocation, errUploadAttemptAllocation,
			[]string{"admit " + uploadAllocationMethod}, map[string]int{"allocate": 1, "complete": 1}},
		{"synthetic: cancelled waiting for allocation", uploadAllocationMethod, true, refusedAllocation, errUploadAttemptAllocation,
			[]string{"admit " + uploadAllocationMethod}, map[string]int{"allocate": 1, "complete": 1}},
		{"synthetic: completion admission refused", uploadCompletionMethod, false, refusedCompletion, errUploadAttemptUncertain,
			[]string{"admit " + uploadAllocationMethod, "allocate:file-2", "transfer:file-2", "write", "close", "admit " + uploadCompletionMethod},
			map[string]int{"allocate": 2, "complete": 1}},
		{"synthetic: cancelled waiting for completion", uploadCompletionMethod, true, refusedCompletion, errUploadAttemptUncertain,
			[]string{"admit " + uploadAllocationMethod, "allocate:file-2", "transfer:file-2", "write", "close", "admit " + uploadCompletionMethod},
			map[string]int{"allocate": 2, "complete": 1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newWireBatchReplay(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			admission := newUploadPacedAdmission(t, &f.calls)
			admission.refuse = func(method string, n int) error {
				if method != tt.method || n != 2 {
					return nil
				}
				if tt.cancel {
					cancel()
					return ctx.Err()
				}
				return errors.New(wireBatchSecret)
			}
			raw := map[string]int{}
			got, err := runPacedUploadWireBatch(ctx, admission, f.req, countUploadWireIO(f.io(), raw, nil))
			delivered := uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Delivered: true}}
			if !errors.Is(err, tt.err) || !reflect.DeepEqual(got, []uploadBatchFileResult{delivered, tt.want, {}}) {
				t.Fatalf("batch = %+v, %v; want delivered, %+v, not attempted; %v", got, err, tt.want, tt.err)
			}
			if want := append(pacedFlow(f, 0), tt.calls...); !slices.Equal(f.calls, want) {
				t.Fatalf("calls = %v, want %v", f.calls, want)
			}
			if !reflect.DeepEqual(raw, tt.raw) {
				t.Fatalf("raw API calls = %v, want %v", raw, tt.raw)
			}
			if sink := f.files[1].sink; slices.Contains(f.calls, "transfer:file-2") && sink.closes+sink.aborts != 1 {
				t.Fatalf("second transfer released %d times", sink.closes+sink.aborts)
			}
			if sink := f.files[2].sink; sink.closes+sink.aborts != 0 || sink.got.Len() != 0 {
				t.Fatal("third file was transferred")
			}
			if len(admission.cooldowns) != 0 {
				t.Fatalf("cooldowns = %v, want none", admission.cooldowns)
			}
			checkWireBatchRedaction(t, err, got)
		})
	}
}

func TestPacedUploadWireNeverReplaysUnconfirmedResults(t *testing.T) {
	allocationStopped := uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Stopped: uploadAttemptAllocate}}
	completionUncertain := uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Stopped: uploadAttemptComplete, Uncertain: true}}
	allocationCalls := []string{"admit " + uploadAllocationMethod, "allocate:file-2"}
	completionCalls := []string{"admit " + uploadAllocationMethod, "allocate:file-2", "transfer:file-2", "write", "close",
		"admit " + uploadCompletionMethod, "complete:file-2"}
	fault := func(stage string) func(*wireBatchReplay) {
		return func(f *wireBatchReplay) {
			f.fault = func(i int, s string) error {
				if i == 1 && s == stage {
					return errors.New(wireBatchSecret)
				}
				return nil
			}
		}
	}
	// Labelled change: an HTTP 429 carrying the captured body with ok false and
	// error "ratelimited". It has no Retry-After, and none may be invented.
	rateLimited := func(c *uploadWireCapture) func(*wireBatchReplay) {
		return func(f *wireBatchReplay) {
			c.Status = http.StatusTooManyRequests
			c.Body = mutateUploadWireBody(f.t, c.Body, func(d map[string]any) { d["ok"], d["error"] = false, "ratelimited" })
		}
	}
	for _, tt := range []struct {
		name   string
		change func(*wireBatchReplay)
		want   uploadBatchFileResult
		err    error
		calls  []string
		raw    map[string]int
	}{
		{"synthetic: allocation lost", fault("allocate"), allocationStopped, errUploadAttemptAllocation,
			allocationCalls, map[string]int{"allocate": 2, "complete": 1}},
		// Labelled change: the captured allocation body cut in half.
		{"fixture-derived: allocation malformed", func(f *wireBatchReplay) {
			f.files[1].alloc.Body = f.files[1].alloc.Body[:len(f.files[1].alloc.Body)/2]
		}, allocationStopped, errUploadAttemptAllocation, allocationCalls, map[string]int{"allocate": 2, "complete": 1}},
		{"fixture-derived: allocation rate limited", func(f *wireBatchReplay) { rateLimited(&f.files[1].alloc)(f) },
			allocationStopped, errUploadAttemptAllocation, allocationCalls, map[string]int{"allocate": 2, "complete": 1}},
		{"synthetic: completion lost", fault("complete"), completionUncertain, errUploadAttemptUncertain,
			completionCalls, map[string]int{"allocate": 2, "complete": 2}},
		// Labelled change: the captured completion body cut in half.
		{"fixture-derived: completion malformed", func(f *wireBatchReplay) {
			f.files[1].done.Body = f.files[1].done.Body[:len(f.files[1].done.Body)/2]
		}, completionUncertain, errUploadAttemptUncertain, completionCalls, map[string]int{"allocate": 2, "complete": 2}},
		{"fixture-derived: completion rate limited", func(f *wireBatchReplay) { rateLimited(&f.files[1].done)(f) },
			completionUncertain, errUploadAttemptUncertain, completionCalls, map[string]int{"allocate": 2, "complete": 2}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newWireBatchReplay(t)
			tt.change(f)
			admission := newUploadPacedAdmission(t, &f.calls)
			raw := map[string]int{}
			got, err := runPacedUploadWireBatch(context.Background(), admission, f.req, countUploadWireIO(f.io(), raw, nil))
			delivered := uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Delivered: true}}
			if !errors.Is(err, tt.err) || !reflect.DeepEqual(got, []uploadBatchFileResult{delivered, tt.want, {}}) {
				t.Fatalf("batch = %+v, %v; want delivered, %+v, not attempted; %v", got, err, tt.want, tt.err)
			}
			// One admission and one call for the unconfirmed write, and
			// nothing for the next file.
			if want := append(pacedFlow(f, 0), tt.calls...); !slices.Equal(f.calls, want) {
				t.Fatalf("calls = %v, want %v", f.calls, want)
			}
			if !reflect.DeepEqual(raw, tt.raw) {
				t.Fatalf("raw API calls = %v, want %v", raw, tt.raw)
			}
			if sink := f.files[2].sink; sink.closes+sink.aborts != 0 || sink.got.Len() != 0 {
				t.Fatal("third file was transferred")
			}
			if len(admission.cooldowns) != 0 {
				t.Fatalf("cooldowns = %v, want none: no Retry-After was supplied", admission.cooldowns)
			}
			checkWireBatchRedaction(t, err, got)
		})
	}
}

// TestPacedUploadWireSharesWorkspacePacer runs the batch on the shipped pacer,
// on synctest's virtual clock. Another call's confirmed completion cooldown
// delays every completion and nothing else; a post that just used the target
// channel's interval delays no upload call.
func TestPacedUploadWireSharesWorkspacePacer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWireBatchReplay(t)
		p := newPacer(time.Second)
		if err := p.wait(t.Context(), f.req.Target.Channel, "chat.postMessage"); err != nil {
			t.Fatal(err)
		}
		p.retryAfter(uploadCompletionMethod, 5*time.Second)
		admission := newUploadPacedAdmission(t, &f.calls)
		admission.next = p

		start := time.Now()
		var at []string
		raw := map[string]int{}
		io := countUploadWireIO(f.io(), raw, func(stage string) {
			at = append(at, fmt.Sprintf("%s@%s", stage, time.Since(start)))
		})
		got, err := runPacedUploadWireBatch(t.Context(), admission, f.req, io)
		delivered := uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Delivered: true}}
		if err != nil || !reflect.DeepEqual(got, []uploadBatchFileResult{delivered, delivered, delivered}) {
			t.Fatalf("batch = %+v, %v; want every file delivered", got, err)
		}
		want := []string{"allocate@0s", "complete@5s", "allocate@5s", "complete@5s", "allocate@5s", "complete@5s"}
		if !slices.Equal(at, want) {
			t.Fatalf("API call times = %v, want %v", at, want)
		}
		if wantCalls := pacedFlow(f, 0, 1, 2); !slices.Equal(f.calls, wantCalls) {
			t.Fatalf("calls = %v, want %v", f.calls, wantCalls)
		}
	})
}
