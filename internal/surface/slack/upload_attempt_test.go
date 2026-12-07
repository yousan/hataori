package slack

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
)

type fakeUploadTransfer struct {
	log      *[]string
	got      bytes.Buffer
	write    func([]byte) (int, error)
	closeErr error
	onClose  func()
	closes   int
	aborts   int
}

func (f *fakeUploadTransfer) Write(p []byte) (int, error) {
	*f.log = append(*f.log, "write")
	if f.write != nil {
		return f.write(p)
	}
	return f.got.Write(p)
}

func (f *fakeUploadTransfer) Close() error {
	*f.log = append(*f.log, "close")
	f.closes++
	if f.onClose != nil {
		f.onClose()
	}
	return f.closeErr
}

func (f *fakeUploadTransfer) CloseWithError(error) error {
	*f.log = append(*f.log, "abort")
	f.aborts++
	return nil
}

// Fresh local fixtures and injected callbacks; no service payloads or
// captured protocol: the executor sees only normalized callback results.
func TestUploadAttempt(t *testing.T) {
	const handle = "opaque-handle-https://upload.invalid/secret"
	privateErr := errors.New("private provider diagnostic")
	id := uploadAttemptIdentity{
		Workspace: "W1",
		Target:    surface.Conversation{Channel: "C1", Thread: "1.2"},
		Attempt:   "attempt-1",
		File:      "file-1",
	}
	other := func(change func(*uploadAttemptIdentity)) uploadAttemptIdentity {
		changed := id
		change(&changed)
		return changed
	}
	confirmed := uploadCompletion{Identity: id, Handle: handle, Confirmed: true}
	for _, tt := range []struct {
		name, content string
		size, limit   int64
		fault         string
		completion    uploadCompletion
		wantLog       string
		want          error
		wantResult    uploadAttemptResult
	}{
		{"delivered", "data", 4, 4, "", confirmed, "allocate write close complete", nil, uploadAttemptResult{Delivered: true}},
		{"delivered empty", "", 0, 0, "", confirmed, "allocate close complete", nil, uploadAttemptResult{Delivered: true}},
		{"invalid identity", "data", 4, 4, "no workspace", confirmed, "", errUploadAttemptInput, uploadAttemptResult{Stopped: uploadAttemptAllocate}},
		{"over limit before allocation", "data!", 5, 4, "", confirmed, "", errUploadAttemptInput, uploadAttemptResult{Stopped: uploadAttemptAllocate}},
		{"negative size", "data", -1, 4, "", confirmed, "", errUploadAttemptInput, uploadAttemptResult{Stopped: uploadAttemptAllocate}},
		{"cancel before allocation", "data", 4, 4, "cancel before", confirmed, "", context.Canceled, uploadAttemptResult{Stopped: uploadAttemptAllocate}},
		{"allocation fails", "data", 4, 4, "allocate error", confirmed, "allocate", errUploadAttemptAllocation, uploadAttemptResult{Stopped: uploadAttemptAllocate}},
		{"allocation fails with transfer", "data", 4, 4, "allocate error transfer", confirmed, "allocate abort", errUploadAttemptAllocation, uploadAttemptResult{Stopped: uploadAttemptAllocate}},
		{"allocation without handle", "data", 4, 4, "no handle", confirmed, "allocate abort", errUploadAttemptAllocation, uploadAttemptResult{Stopped: uploadAttemptAllocate}},
		{"allocation without transfer", "data", 4, 4, "no transfer", confirmed, "allocate", errUploadAttemptAllocation, uploadAttemptResult{Stopped: uploadAttemptAllocate}},
		{"cancel after allocation", "data", 4, 4, "cancel allocate", confirmed, "allocate abort", context.Canceled, uploadAttemptResult{Stopped: uploadAttemptTransfer}},
		{"source cannot open", "data", 4, 4, "open", confirmed, "allocate abort", errUploadSourceOpen, uploadAttemptResult{Stopped: uploadAttemptTransfer}},
		{"source grew", "data", 4, 8, "grow", confirmed, "allocate write abort", errUploadSourceChanged, uploadAttemptResult{Stopped: uploadAttemptTransfer}},
		{"source shrank", "data", 4, 4, "shrink", confirmed, "allocate write abort", errUploadSourceChanged, uploadAttemptResult{Stopped: uploadAttemptTransfer}},
		{"source changed before open", "data!", 4, 8, "", confirmed, "allocate abort", errUploadSourceChanged, uploadAttemptResult{Stopped: uploadAttemptTransfer}},
		{"source close fails", "data", 4, 4, "source close", confirmed, "allocate write abort", errUploadSourceClose, uploadAttemptResult{Stopped: uploadAttemptTransfer}},
		{"transfer write fails", "data", 4, 4, "write", confirmed, "allocate write abort", errUploadSourceWrite, uploadAttemptResult{Stopped: uploadAttemptTransfer}},
		{"transfer short write", "data", 4, 4, "short write", confirmed, "allocate write abort", errUploadSourceWrite, uploadAttemptResult{Stopped: uploadAttemptTransfer}},
		{"cancel during transfer", "data", 4, 4, "cancel write", confirmed, "allocate write abort", context.Canceled, uploadAttemptResult{Stopped: uploadAttemptTransfer}},
		{"transfer not confirmed", "data", 4, 4, "close", confirmed, "allocate write close", errUploadAttemptTransfer, uploadAttemptResult{Stopped: uploadAttemptTransfer}},
		{"cancel after transfer", "data", 4, 4, "cancel close", confirmed, "allocate write close", context.Canceled, uploadAttemptResult{Stopped: uploadAttemptComplete}},
		{"completion lost", "data", 4, 4, "complete error", confirmed, "allocate write close complete", errUploadAttemptUncertain, uploadAttemptResult{Uncertain: true, Stopped: uploadAttemptComplete}},
		{"completion cancelled", "data", 4, 4, "cancel complete", confirmed, "allocate write close complete", errUploadAttemptUncertain, uploadAttemptResult{Uncertain: true, Stopped: uploadAttemptComplete}},
		{"completion unconfirmed", "data", 4, 4, "", uploadCompletion{Identity: id, Handle: handle}, "allocate write close complete", errUploadAttemptUncertain, uploadAttemptResult{Uncertain: true, Stopped: uploadAttemptComplete}},
		{"completion empty", "data", 4, 4, "", uploadCompletion{}, "allocate write close complete", errUploadAttemptUncertain, uploadAttemptResult{Uncertain: true, Stopped: uploadAttemptComplete}},
		{"completion wrong handle", "data", 4, 4, "", uploadCompletion{Identity: id, Handle: "other", Confirmed: true}, "allocate write close complete", errUploadAttemptUncertain, uploadAttemptResult{Uncertain: true, Stopped: uploadAttemptComplete}},
		{"completion wrong attempt", "data", 4, 4, "", uploadCompletion{Identity: other(func(i *uploadAttemptIdentity) { i.Attempt = "attempt-2" }), Handle: handle, Confirmed: true}, "allocate write close complete", errUploadAttemptUncertain, uploadAttemptResult{Uncertain: true, Stopped: uploadAttemptComplete}},
		{"completion wrong file", "data", 4, 4, "", uploadCompletion{Identity: other(func(i *uploadAttemptIdentity) { i.File = "file-2" }), Handle: handle, Confirmed: true}, "allocate write close complete", errUploadAttemptUncertain, uploadAttemptResult{Uncertain: true, Stopped: uploadAttemptComplete}},
		{"completion wrong channel", "data", 4, 4, "", uploadCompletion{Identity: other(func(i *uploadAttemptIdentity) { i.Target.Channel = "C2" }), Handle: handle, Confirmed: true}, "allocate write close complete", errUploadAttemptUncertain, uploadAttemptResult{Uncertain: true, Stopped: uploadAttemptComplete}},
		{"completion wrong thread", "data", 4, 4, "", uploadCompletion{Identity: other(func(i *uploadAttemptIdentity) { i.Target.Thread = "" }), Handle: handle, Confirmed: true}, "allocate write close complete", errUploadAttemptUncertain, uploadAttemptResult{Uncertain: true, Stopped: uploadAttemptComplete}},
		{"completion wrong workspace", "data", 4, 4, "", uploadCompletion{Identity: other(func(i *uploadAttemptIdentity) { i.Workspace = "W2" }), Handle: handle, Confirmed: true}, "allocate write close complete", errUploadAttemptUncertain, uploadAttemptResult{Uncertain: true, Stopped: uploadAttemptComplete}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "source.bin")
			original := []byte(tt.content)
			if err := os.WriteFile(path, original, 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tt.fault == "cancel before" {
				cancel()
			}
			var log []string
			transfer := &fakeUploadTransfer{log: &log}
			switch tt.fault {
			case "write":
				transfer.write = func([]byte) (int, error) { return 0, privateErr }
			case "short write":
				transfer.write = func(p []byte) (int, error) { return len(p) - 1, nil }
			case "cancel write":
				transfer.write = func(p []byte) (int, error) { cancel(); return transfer.got.Write(p) }
			case "close":
				transfer.closeErr = privateErr
			case "cancel close":
				transfer.onClose = cancel
			}

			var tracked *trackedUploadSource
			open := func(p string) (uploadSource, error) {
				if tt.fault == "open" {
					return nil, privateErr
				}
				raw, err := openUploadSource(p)
				if err != nil {
					return nil, err
				}
				tracked = &trackedUploadSource{File: raw.(*os.File)}
				if tt.fault == "source close" {
					tracked.closeErr = privateErr
				}
				tracked.stat = func() (os.FileInfo, error) {
					st, err := tracked.File.Stat()
					switch tt.fault {
					case "grow":
						original = append(original, '!')
					case "shrink":
						original = original[:2]
					default:
						return st, err
					}
					if err := os.WriteFile(path, original, 0600); err != nil {
						t.Fatal(err)
					}
					return st, err
				}
				return tracked, nil
			}

			req := uploadAttemptRequest{Identity: id, Path: path, Size: tt.size, Limit: tt.limit}
			if tt.fault == "no workspace" {
				req.Identity.Workspace = ""
			}
			callbacks := uploadAttemptCallbacks{
				allocate: func(_ context.Context, got uploadAttemptIdentity, size int64) (uploadAllocation, error) {
					log = append(log, "allocate")
					if got != id || size != tt.size {
						t.Errorf("allocation for %+v size %d", got, size)
					}
					switch tt.fault {
					case "allocate error":
						return uploadAllocation{}, privateErr
					case "allocate error transfer":
						return uploadAllocation{Handle: handle, Transfer: transfer}, privateErr
					case "no handle":
						return uploadAllocation{Transfer: transfer}, nil
					case "no transfer":
						return uploadAllocation{Handle: handle}, nil
					case "cancel allocate":
						cancel()
					}
					return uploadAllocation{Handle: handle, Transfer: transfer}, nil
				},
				complete: func(_ context.Context, got uploadAttemptIdentity, gotHandle string) (uploadCompletion, error) {
					log = append(log, "complete")
					if got != id || gotHandle != handle {
						t.Errorf("completion for %+v handle %q", got, gotHandle)
					}
					switch tt.fault {
					case "complete error":
						// A result lost after the call: a confirmation with an error is still uncertain.
						return confirmed, privateErr
					case "cancel complete":
						cancel()
						return confirmed, context.Canceled
					}
					return tt.completion, nil
				},
			}

			result, err := runUploadAttemptWithOpen(ctx, req, callbacks, open)
			if !errors.Is(err, tt.want) {
				t.Errorf("error %v, want %v", err, tt.want)
			}
			if result != tt.wantResult {
				t.Errorf("result %+v, want %+v", result, tt.wantResult)
			}
			if got := strings.Join(log, " "); got != tt.wantLog {
				t.Errorf("stages %q, want %q", got, tt.wantLog)
			}
			if err != nil {
				for _, secret := range []string{handle, path, privateErr.Error()} {
					if strings.Contains(err.Error(), secret) {
						t.Fatalf("error leaked %q: %v", secret, err)
					}
				}
			}

			// Each stage at most once, and every received transfer released once.
			for _, stage := range []string{"allocate", "close", "abort", "complete"} {
				if n := strings.Count(" "+strings.Join(log, " ")+" ", " "+stage+" "); n > 1 {
					t.Fatalf("%s ran %d times", stage, n)
				}
			}
			received := strings.Contains(tt.wantLog, "allocate") && tt.fault != "allocate error" && tt.fault != "no transfer"
			if released := transfer.closes + transfer.aborts; received && released != 1 || !received && released != 0 {
				t.Fatalf("transfer closed %d, aborted %d", transfer.closes, transfer.aborts)
			}
			if transfer.closes == 1 && transfer.got.String() != tt.content {
				t.Fatalf("closed after incomplete transfer %q", transfer.got.String())
			}
			if int64(transfer.got.Len()) > max(tt.size, 0) {
				t.Fatalf("transferred beyond preflight size: %d", transfer.got.Len())
			}
			if tracked != nil {
				if tracked.closes != 1 {
					t.Fatalf("source closed %d times", tracked.closes)
				}
			} else if strings.Contains(tt.wantLog, "write") || strings.Contains(tt.wantLog, "close") {
				t.Fatal("transfer ran without the bounded source reader")
			}

			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, original) {
				t.Fatalf("source changed: %q, %v", got, err)
			}
			if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0600 {
				t.Fatalf("source permissions changed: %v", err)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || entries[0].Name() != "source.bin" {
				t.Fatalf("source directory changed: %v", err)
			}
		})
	}
}
