package slack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Only the HTTP responses and requests below are recordings. Callback faults,
// correlation mismatches and mutations of capture bodies are synthetic. The
// transfer is a disposable sink; the scrubbed handle is never dereferenced.
const wireAttemptSecret = "synthetic-callback-secret-2588"

type wireAttemptReplay struct {
	t                 *testing.T
	alloc, done, ack  uploadWireCapture
	allocationRequest json.RawMessage
	completionRequest json.RawMessage
	content           []byte
	calls             []string
	sink              *fakeUploadTransfer
	allocationError   bool
	transferError     bool
	completionError   bool
	onAllocation      func()
	onTransfer        func()
	onCompletion      func()
}

func newWireAttemptReplay(t *testing.T) *wireAttemptReplay {
	t.Helper()
	f := &wireAttemptReplay{t: t, alloc: loadUploadWireCapture(t, uploadWireURLCapture),
		done: loadUploadWireCapture(t, uploadWireDoneCapture), ack: loadUploadWireCapture(t, uploadWireBytesCapture)}
	for _, item := range []struct {
		path string
		body *json.RawMessage
	}{{uploadWireURLCapture, &f.allocationRequest}, {uploadWireDoneCapture, &f.completionRequest}} {
		b, err := os.ReadFile(item.path)
		if err != nil {
			t.Fatal(err)
		}
		var c struct {
			Request struct {
				Body json.RawMessage `json:"body"`
			} `json:"request"`
		}
		if err := json.Unmarshal(b, &c); err != nil {
			t.Fatal(err)
		}
		*item.body = c.Request.Body
	}
	f.content = uploadCaptureContent(t)
	f.sink = &fakeUploadTransfer{log: &f.calls}
	f.sink.onClose = func() {
		if f.ack.Status != 200 || string(f.ack.Body) != fmt.Sprintf("OK - %d", f.sink.got.Len()) {
			f.sink.closeErr = errors.New(wireAttemptSecret)
		}
	}
	return f
}

// compare checks the full object (including unexpected fields), before logging
// or invoking any callback side effect. It returns no request text in errors.
func (f *wireAttemptReplay) compare(got, want []byte) error {
	var a, b any
	if json.Unmarshal(got, &a) != nil || json.Unmarshal(want, &b) != nil || !reflect.DeepEqual(a, b) {
		return errors.New(wireAttemptSecret)
	}
	return nil
}

func (f *wireAttemptReplay) io() uploadWireAttemptIO {
	return uploadWireAttemptIO{
		allocate: func(_ context.Context, request []byte) (int, []byte, error) {
			if err := f.compare(request, f.allocationRequest); err != nil {
				return 0, nil, err
			}
			f.calls = append(f.calls, "allocate")
			if f.onAllocation != nil {
				f.onAllocation()
			}
			if f.allocationError {
				return 0, nil, errors.New(wireAttemptSecret)
			}
			return f.alloc.Status, f.alloc.Body, nil
		},
		transfer: func(_ context.Context, id uploadAttemptIdentity, handle string, length int64) (uploadTransfer, error) {
			facts, err := decodeUploadAllocation(f.alloc.Status, f.alloc.Body)
			if err != nil || id != uploadCaptureIdentity || handle != facts.Handle || length != int64(len(f.content)) {
				return nil, errors.New(wireAttemptSecret)
			}
			f.calls = append(f.calls, "transfer")
			if f.onTransfer != nil {
				f.onTransfer()
			}
			if f.transferError {
				return f.sink, errors.New(wireAttemptSecret)
			}
			return f.sink, nil
		},
		complete: func(_ context.Context, request []byte) (int, []byte, error) {
			if err := f.compare(request, f.completionRequest); err != nil {
				return 0, nil, err
			}
			f.calls = append(f.calls, "complete")
			if f.onCompletion != nil {
				f.onCompletion()
			}
			if f.completionError {
				return 0, nil, errors.New(wireAttemptSecret)
			}
			return f.done.Status, f.done.Body, nil
		},
	}
}

func (f *wireAttemptReplay) attempt() *uploadWireAttempt {
	f.t.Helper()
	a, err := newUploadWireAttempt(uploadCaptureIdentity, "name-5", "name-5", int64(len(f.content)), f.io())
	if err != nil {
		f.t.Fatal(err)
	}
	return a
}

func checkWireAttemptRedaction(t *testing.T, value any) {
	t.Helper()
	for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
		text := fmt.Sprintf(format, value)
		for _, secret := range append(uploadWireSecrets(t), wireAttemptSecret) {
			if strings.Contains(text, secret) {
				t.Fatal("formatted adapter state or error disclosed callback data")
			}
		}
	}
}

func TestUploadWireAttemptRecordedFlow(t *testing.T) {
	for _, root := range []bool{true, false} {
		t.Run(fmt.Sprintf("root=%t", root), func(t *testing.T) {
			f := newWireAttemptReplay(t)
			a := f.attempt()
			if !root {
				// Synthetic normalized target: omit the optional root.
				a.identity.Target.Thread = ""
				f.completionRequest = mutateUploadWireBody(t, f.completionRequest, func(d map[string]any) { delete(d, "thread_ts") })
				base := a.io.transfer
				a.io.transfer = func(ctx context.Context, id uploadAttemptIdentity, handle string, length int64) (uploadTransfer, error) {
					if id != a.identity {
						return nil, errors.New(wireAttemptSecret)
					}
					id.Target.Thread = uploadCaptureIdentity.Target.Thread
					return base(ctx, id, handle, length)
				}
			}
			path := newUploadCaptureSource(t, f.content, 1)[0]
			got, err := runUploadAttempt(context.Background(), uploadAttemptRequest{Identity: a.identity, Path: path, Size: a.length}, a.callbacks())
			if err != nil || !got.Delivered || got.Uncertain {
				t.Fatalf("recorded flow = %+v, %v", got, err)
			}
			if !slices.Equal(f.calls, []string{"allocate", "transfer", "write", "close", "complete"}) ||
				!bytes.Equal(f.sink.got.Bytes(), f.content) || f.sink.closes != 1 || f.sink.aborts != 0 {
				t.Fatalf("unexpected transfer or order: %v", f.calls)
			}
			checkWireAttemptRedaction(t, a)
			checkWireAttemptRedaction(t, *a)
		})
	}
}

func TestUploadWireAttemptInputBeforeSideEffects(t *testing.T) {
	for _, field := range []string{"workspace", "attempt", "file", "channel", "root", "filename", "title", "negative", "huge", "allocate callback", "transfer callback", "complete callback"} {
		t.Run(field, func(t *testing.T) {
			f := newWireAttemptReplay(t)
			id, filename, title, length, callbacks := uploadCaptureIdentity, "name-5", "name-5", int64(len(f.content)), f.io()
			switch field {
			case "workspace":
				id.Workspace = ""
			case "attempt":
				id.Attempt = ""
			case "file":
				id.File = ""
			case "channel":
				id.Target.Channel = ""
			case "root":
				id.Target.Thread = string([]byte{0xff})
			case "filename":
				filename = ""
			case "title":
				title = ""
			case "negative":
				length = -1
			case "huge":
				length = uploadRequestMaxLength + 1
			case "allocate callback":
				callbacks.allocate = nil
			case "transfer callback":
				callbacks.transfer = nil
			case "complete callback":
				callbacks.complete = nil
			}
			if a, err := newUploadWireAttempt(id, filename, title, length, callbacks); a != nil || err != errUploadAttemptInput || len(f.calls) != 0 {
				t.Fatal("invalid construction did not fail before side effects")
			}
		})
	}
	for _, field := range []string{"workspace", "attempt", "file", "channel", "root", "length", "filename", "title"} {
		t.Run("request mismatch/"+field, func(t *testing.T) {
			f := newWireAttemptReplay(t)
			a := f.attempt()
			id, length := uploadCaptureIdentity, a.length
			switch field {
			case "workspace":
				id.Workspace += "other"
			case "attempt":
				id.Attempt += "other"
			case "file":
				id.File += "other"
			case "channel":
				id.Target.Channel += "other"
			case "root":
				id.Target.Thread = ""
			case "length":
				length++
			case "filename":
				a.request, _ = encodeUploadAllocationRequest("other", length)
			case "title":
				a.title = "other"
			}
			if field == "title" {
				path := newUploadCaptureSource(t, f.content, 1)[0]
				got, err := runUploadAttempt(context.Background(), uploadAttemptRequest{Identity: id, Path: path, Size: length}, a.callbacks())
				if got.Delivered || err == nil || slices.Contains(f.calls, "complete") {
					t.Fatal("completion request mismatch was not detected before side effects")
				}
			} else {
				alloc, err := a.allocate(context.Background(), id, length)
				if err == nil || alloc.Transfer != nil || len(f.calls) != 0 {
					t.Fatal("allocation request mismatch was not detected before side effects")
				}
			}
		})
	}
}

func TestUploadWireAttemptFailures(t *testing.T) {
	for _, fault := range []string{"allocation HTTP", "allocation API", "allocation malformed", "allocation lost", "allocation cancellation", "transfer creation", "transfer cancellation", "transfer write", "transfer close", "short ack", "completion HTTP", "completion API", "completion missing ID", "completion duplicate ID", "completion wrong ID", "completion lost", "completion cancellation", "cancel before", "cancel after close"} {
		t.Run("synthetic/"+fault, func(t *testing.T) {
			f := newWireAttemptReplay(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch fault {
			case "allocation HTTP":
				f.alloc.Status = 500
			case "allocation API":
				f.alloc.Body = mutateUploadWireBody(t, f.alloc.Body, func(d map[string]any) { d["ok"] = false })
			case "allocation malformed":
				f.alloc.Body = mutateUploadWireBody(t, f.alloc.Body, func(d map[string]any) { delete(d, "file_id") })
			case "allocation lost":
				f.allocationError = true
			case "allocation cancellation":
				f.onAllocation = cancel
			case "transfer creation":
				f.transferError = true
			case "transfer cancellation":
				f.onTransfer = cancel
			case "transfer write":
				f.sink.write = func([]byte) (int, error) { return 0, errors.New(wireAttemptSecret) }
			case "transfer close":
				f.sink.closeErr = errors.New(wireAttemptSecret)
			case "short ack":
				f.ack.Body = []byte("OK - 25")
			case "completion HTTP":
				f.done.Status = 500
			case "completion API":
				f.done.Body = mutateUploadWireBody(t, f.done.Body, func(d map[string]any) { d["ok"] = false })
			case "completion missing ID", "completion duplicate ID", "completion wrong ID":
				f.done.Body = mutateUploadWireBody(t, f.done.Body, func(d map[string]any) {
					files := uploadWireCapturedFiles(t, d)
					switch fault {
					case "completion missing ID":
						delete(files[0].(map[string]any), "id")
					case "completion duplicate ID":
						d["files"] = append(files, files[0])
					case "completion wrong ID":
						files[0].(map[string]any)["id"] = "F0000000099"
					}
				})
			case "completion lost":
				f.completionError = true
			case "completion cancellation":
				f.onCompletion = cancel
			case "cancel before":
				cancel()
			case "cancel after close":
				base := f.sink.onClose
				f.sink.onClose = func() { base(); cancel() }
			}
			a := f.attempt()
			// Synthetic secret handle proves redaction beyond the scrubbed capture.
			f.alloc.Body = mutateUploadWireBody(t, f.alloc.Body, func(d map[string]any) { d["upload_url"] = wireAttemptSecret })
			path := newUploadCaptureSource(t, f.content, 1)[0]
			got, err := runUploadAttempt(ctx, uploadAttemptRequest{Identity: a.identity, Path: path, Size: a.length}, a.callbacks())
			if err == nil || got.Delivered {
				t.Fatal("unconfirmed attempt delivered")
			}
			if !strings.HasPrefix(fault, "completion") && slices.Contains(f.calls, "complete") {
				t.Fatal("failed transfer or allocation invoked completion")
			}
			if slices.Contains(f.calls, "transfer") && f.sink.closes+f.sink.aborts != 1 {
				t.Fatalf("transfer released %d times", f.sink.closes+f.sink.aborts)
			}
			if !slices.Contains(f.calls, "transfer") && f.sink.closes+f.sink.aborts != 0 {
				t.Fatal("unallocated transfer released")
			}
			before := len(f.calls)
			// Reusing a consumed adapter never retries either external API.
			_, _ = a.allocate(ctx, a.identity, a.length)
			_, _ = a.complete(context.Background(), a.identity, a.handle)
			if len(f.calls) != before {
				t.Fatal("failed attempt retried")
			}
			checkWireAttemptRedaction(t, err)
			checkWireAttemptRedaction(t, got)
			checkWireAttemptRedaction(t, a)
			checkWireAttemptRedaction(t, *a)
		})
	}
}

func TestUploadWireAttemptBindingAndCloseBeforeCompletion(t *testing.T) {
	for _, fault := range []string{"workspace", "attempt", "file", "channel", "root", "handle", "before write", "before close", "during close", "failed close", "incomplete close", "aborted", "after completion"} {
		t.Run("synthetic/"+fault, func(t *testing.T) {
			f := newWireAttemptReplay(t)
			a := f.attempt()
			ctx := context.Background()
			allocation, err := a.allocate(ctx, a.identity, a.length)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_, _ = allocation.Transfer.Write(nil)
				_ = allocation.Transfer.CloseWithError(errors.New(wireAttemptSecret))
			})
			id, handle := a.identity, allocation.Handle
			check := func() {
				t.Helper()
				before := len(f.calls)
				done, err := a.complete(ctx, id, handle)
				if err == nil || done.Confirmed || len(f.calls) != before {
					t.Fatal("uncorrelated or premature completion reached API")
				}
				checkWireAttemptRedaction(t, err)
			}
			if fault == "before write" {
				check()
			} else {
				content := f.content
				if fault == "incomplete close" {
					content = content[:len(content)-1]
				}
				if _, err := allocation.Transfer.Write(content); err != nil {
					t.Fatal(err)
				}
				if fault == "before close" {
					check()
				} else {
					if fault == "during close" {
						f.sink.onClose = check
					}
					if fault == "failed close" {
						f.sink.closeErr = errors.New(wireAttemptSecret)
					}
					if fault == "aborted" {
						_ = allocation.Transfer.CloseWithError(errors.New(wireAttemptSecret))
					} else {
						_ = allocation.Transfer.Close()
					}
					switch fault {
					case "workspace":
						id.Workspace += "other"
					case "attempt":
						id.Attempt += "other"
					case "file":
						id.File += "other"
					case "channel":
						id.Target.Channel += "other"
					case "root":
						id.Target.Thread = ""
					case "handle":
						handle += "other"
					case "after completion":
						if done, err := a.complete(ctx, id, handle); err != nil || !done.Confirmed {
							t.Fatal("valid completion failed")
						}
					}
					if fault != "during close" {
						check()
					}
				}
			}
			checkWireAttemptRedaction(t, allocation.Transfer)
			_ = allocation.Transfer.CloseWithError(nil)
			_ = allocation.Transfer.Close()
			if f.sink.closes+f.sink.aborts != 1 {
				t.Fatal("owned transfer not released exactly once")
			}
		})
	}
}
