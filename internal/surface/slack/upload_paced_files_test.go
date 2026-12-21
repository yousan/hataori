package slack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

// These tests run the paced batch entry point, runPacedUploadWireBatch, over
// wireFilesReplay: disposable regular files read by the default source opener,
// an unrelated sentinel file, and the committed captures replayed unchanged
// for every file (00156 allocation, 00157 byte acknowledgement, 00158
// completion). Admission goes through the shipped workspace pacer on
// synctest's virtual clock. The cooldowns that hold an admission, the
// cancellations and the refused admission are synthetic; no case is service
// evidence of Slack's rate limiting, and no case reaches a real workspace.
// Every test synchronizes with channels and synctest.Wait, never with sleeps.
//
// Removing a guard fails a named test:
//   - admission before each API call (pacedUploadWireIO wrapping allocate and
//     complete): TestPacedUploadFilesSharePacerAndPreserveSources;
//   - cancellation of a held admission (pacer.wait's ctx.Done case):
//     TestPacedUploadFilesCancelWhileCompletionHeld and
//     TestPacedUploadFilesInitialAdmissionStopsEverything, which fail on the
//     virtual time spent and on the completion or allocation that follows;
//   - no call after a refused admission (callPaced returning on wait's error):
//     TestPacedUploadFilesInitialAdmissionStopsEverything;
//   - an unconfirmed completion is not delivered (runUploadAttemptWithOpen's
//     completion check): TestPacedUploadFilesCancelWhileCompletionHeld.

// pacedFilesFlow is wireFilesReplay.flow with each API call's admission
// before it, and none for the byte transfer.
func pacedFilesFlow(f *wireFilesReplay, files ...int) []string {
	var calls []string
	for _, i := range files {
		id := f.files[i].id
		calls = append(calls, "admit "+uploadAllocationMethod, "allocate:"+id, "transfer:"+id, "write", "close",
			"admit "+uploadCompletionMethod, "complete:"+id)
	}
	return calls
}

type pacedFilesResult struct {
	got []uploadBatchFileResult
	err error
}

// startPaced runs the real paced entry point in its own goroutine, with the
// standard logger captured so a path or handle written to a log shows. raw
// counts the API callbacks the pacer let through.
func (f *wireFilesReplay) startPaced(ctx context.Context, admission pacedAdmission, raw map[string]int) <-chan pacedFilesResult {
	done := make(chan pacedFilesResult, 1)
	go func() {
		prev := log.Writer()
		log.SetOutput(&f.logged)
		defer log.SetOutput(prev)
		got, err := runPacedUploadWireBatch(ctx, admission, f.req, countUploadWireIO(f.io(), raw, nil))
		done <- pacedFilesResult{got, err}
	}()
	return done
}

// openSourceHandles counts this process's open descriptors on the batch's
// source files. ok is false where the platform does not list them
// (/proc/self/fd is Linux only).
func (f *wireFilesReplay) openSourceHandles() (n int, ok bool) {
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		return 0, false
	}
	dir, err := filepath.EvalSymlinks(f.dir)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, entry := range entries {
		target, err := os.Readlink(filepath.Join("/proc/self/fd", entry.Name()))
		if err == nil && (filepath.Dir(target) == dir || filepath.Dir(target) == f.dir) {
			n++
		}
	}
	return n, true
}

func (f *wireFilesReplay) checkSourceHandlesReleased(when string) {
	f.t.Helper()
	if n, ok := f.openSourceHandles(); !ok {
		f.t.Logf("open source handles not listed on this platform (%s)", when)
	} else if n != 0 {
		f.t.Fatalf("%d source handles still open %s", n, when)
	}
}

// checkPacedError fails unless err is exactly the bounded package condition.
func checkPacedError(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) || err.Error() != want.Error() {
		t.Fatalf("error %v, want exactly %v", err, want)
	}
}

// TestPacedUploadFilesSharePacerAndPreserveSources fails if an allocation or
// completion of a real-file batch skips the shared workspace pacer, if the
// byte transfer is paced, if other bytes than the files hold reach a
// transfer, or if a source, the source directory or the sentinel changes
// (checked by newWireFilesReplay's cleanup). Another call's confirmed
// completion cooldown delays every completion and nothing else; a post that
// just used the target channel's interval delays no upload call.
func TestPacedUploadFilesSharePacerAndPreserveSources(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWireFilesReplay(t)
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
			if n, ok := f.openSourceHandles(); ok && n != 0 {
				t.Errorf("%d source handles open during %s", n, stage)
			}
		})
		prev := log.Writer()
		log.SetOutput(&f.logged)
		got, err := runPacedUploadWireBatch(t.Context(), admission, f.req, io)
		log.SetOutput(prev)

		delivered := uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Delivered: true}}
		if err != nil || !reflect.DeepEqual(got, []uploadBatchFileResult{delivered, delivered, delivered}) {
			t.Fatalf("batch = %+v, %v; want every file delivered", got, err)
		}
		if want := pacedFilesFlow(f, 0, 1, 2); !slices.Equal(f.calls, want) {
			t.Fatalf("calls = %v, want %v", f.calls, want)
		}
		if want := map[string]int{"allocate": 3, "complete": 3}; !reflect.DeepEqual(raw, want) {
			t.Fatalf("raw API calls = %v, want %v", raw, want)
		}
		if want := map[string]int{uploadAllocationMethod: 3, uploadCompletionMethod: 3}; !reflect.DeepEqual(admission.counts, want) {
			t.Fatalf("admissions = %v, want %v", admission.counts, want)
		}
		want := []string{"allocate@0s", "complete@5s", "allocate@5s", "complete@5s", "allocate@5s", "complete@5s"}
		if !slices.Equal(at, want) {
			t.Fatalf("API call times = %v, want %v", at, want)
		}
		for _, file := range f.files {
			if !bytes.Equal(file.sink.got.Bytes(), f.recorded) || file.sink.closes != 1 || file.sink.aborts != 0 {
				t.Fatalf("%s transfer: %d bytes, close %d, abort %d", file.id, file.sink.got.Len(), file.sink.closes, file.sink.aborts)
			}
		}
		if len(admission.cooldowns) != 0 {
			t.Fatalf("cooldowns = %v, want none", admission.cooldowns)
		}
		f.checkSourceHandlesReleased("after the batch")
		f.checkRedaction(got)
	})
}

// TestPacedUploadFilesCancelWhileCompletionHeld holds the second file's
// completion admission on the shared pacer after its bytes were transferred,
// then cancels. It fails if the cancellation waits out the cooldown, if a
// completion request or the third file's allocation follows, if the
// transferred file is reported as delivered, or if its source or transfer is
// still open.
func TestPacedUploadFilesCancelWhileCompletionHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWireFilesReplay(t)
		p := newPacer(time.Second)
		admission := newUploadPacedAdmission(t, &f.calls)
		admission.next = p
		held := make(chan struct{})
		admission.refuse = func(method string, n int) error {
			if method == uploadCompletionMethod && n == 2 {
				// Synthetic: another call's confirmed completion cooldown
				// arrives just before this admission.
				p.retryAfter(uploadCompletionMethod, time.Minute)
				close(held)
			}
			return nil
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		raw := map[string]int{}
		start := time.Now()
		done := f.startPaced(ctx, admission, raw)

		synctest.Wait()
		select {
		case r := <-done:
			t.Fatalf("batch ended before its completion admission was held: %+v, %v; calls %v", r.got, r.err, f.calls)
		default:
		}
		select {
		case <-held:
		default:
			t.Fatal("batch is blocked, but not on the second completion admission")
		}
		heldCalls := append(pacedFilesFlow(f, 0), "admit "+uploadAllocationMethod, "allocate:file-2", "transfer:file-2", "write", "close",
			"admit "+uploadCompletionMethod)
		if !slices.Equal(f.calls, heldCalls) {
			t.Fatalf("calls while held = %v, want %v", f.calls, heldCalls)
		}
		if second := f.files[1].sink; !bytes.Equal(second.got.Bytes(), f.recorded) || second.closes != 1 || second.aborts != 0 {
			t.Fatalf("second transfer before cancel: %d bytes, close %d, abort %d", second.got.Len(), second.closes, second.aborts)
		}
		f.checkSourceHandlesReleased("while completion admission is held")

		cancel()
		r := <-done
		if elapsed := time.Since(start); elapsed != 0 {
			t.Fatalf("cancellation took %s of virtual time; want the held admission to end at once", elapsed)
		}
		delivered := uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Delivered: true}}
		unconfirmed := uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Stopped: uploadAttemptComplete, Uncertain: true}}
		if !reflect.DeepEqual(r.got, []uploadBatchFileResult{delivered, unconfirmed, {}}) {
			t.Fatalf("batch = %+v; want delivered, unconfirmed, not attempted", r.got)
		}
		checkPacedError(t, r.err, errUploadAttemptUncertain)
		if !slices.Equal(f.calls, heldCalls) {
			t.Fatalf("calls after cancel = %v, want %v", f.calls, heldCalls)
		}
		if want := map[string]int{"allocate": 2, "complete": 1}; !reflect.DeepEqual(raw, want) {
			t.Fatalf("raw API calls = %v, want %v", raw, want)
		}
		if !bytes.Equal(f.files[0].sink.got.Bytes(), f.recorded) {
			t.Fatal("first file's bytes differ from its source")
		}
		if second := f.files[1].sink; second.closes+second.aborts != 1 {
			t.Fatalf("second transfer released %d times", second.closes+second.aborts)
		}
		if third := f.files[2].sink; third.got.Len() != 0 || third.closes+third.aborts != 0 {
			t.Fatal("third file started after the cancellation")
		}
		if len(admission.cooldowns) != 0 {
			t.Fatalf("cooldowns published by the batch = %v, want none", admission.cooldowns)
		}
		f.checkSourceHandlesReleased("after the batch")
		f.checkRedaction(r.err, r.got)
	})
}

// TestPacedUploadFilesInitialAdmissionStopsEverything fails if a refused or
// cancelled first allocation admission lets any API call, source read or
// transfer happen, or if a cancelled one waits out its cooldown.
func TestPacedUploadFilesInitialAdmissionStopsEverything(t *testing.T) {
	for _, tt := range []struct {
		name  string
		setup func(*pacer, *uploadPacedAdmission)
		// hold, if set, is called once the batch is blocked on its admission.
		hold func(context.CancelFunc)
	}{
		{"synthetic: first allocation admission refused", func(_ *pacer, a *uploadPacedAdmission) {
			a.refuse = func(string, int) error { return errors.New(wireFilesSecret) }
		}, nil},
		{"synthetic: cancelled while the first allocation admission is held", func(p *pacer, _ *uploadPacedAdmission) {
			p.retryAfter(uploadAllocationMethod, time.Minute)
		}, func(cancel context.CancelFunc) { cancel() }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newWireFilesReplay(t)
				p := newPacer(time.Second)
				admission := newUploadPacedAdmission(t, &f.calls)
				admission.next = p
				tt.setup(p, admission)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				raw := map[string]int{}
				start := time.Now()
				done := f.startPaced(ctx, admission, raw)
				if tt.hold != nil {
					synctest.Wait()
					select {
					case r := <-done:
						t.Fatalf("batch ended while its admission was held: %+v, %v", r.got, r.err)
					default:
					}
					tt.hold(cancel)
				}
				r := <-done
				if elapsed := time.Since(start); elapsed != 0 {
					t.Fatalf("batch took %s of virtual time; want it stopped at once", elapsed)
				}
				stopped := uploadBatchFileResult{Attempted: true, Result: uploadAttemptResult{Stopped: uploadAttemptAllocate}}
				if !reflect.DeepEqual(r.got, []uploadBatchFileResult{stopped, {}, {}}) {
					t.Fatalf("batch = %+v; want first file stopped at allocation, others not attempted", r.got)
				}
				checkPacedError(t, r.err, errUploadAttemptAllocation)
				if want := []string{"admit " + uploadAllocationMethod}; !slices.Equal(f.calls, want) {
					t.Fatalf("calls = %v, want %v", f.calls, want)
				}
				if len(raw) != 0 || f.pending != 0 {
					t.Fatalf("raw API calls = %v, want none", raw)
				}
				for _, file := range f.files {
					if file.sink.got.Len() != 0 || file.sink.closes+file.sink.aborts != 0 {
						t.Fatalf("%s was transferred", file.id)
					}
				}
				if len(admission.cooldowns) != 0 {
					t.Fatalf("cooldowns = %v, want none", admission.cooldowns)
				}
				f.checkSourceHandlesReleased("after the batch")
				f.checkRedaction(r.err, r.got)
			})
		})
	}
}
