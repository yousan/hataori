package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type cloneDetachFileInfo struct {
	os.FileInfo
	sys any
}

func (i cloneDetachFileInfo) Sys() any { return i.sys }

func TestCloneCollisionDetach(t *testing.T) {
	for _, tc := range []struct {
		name          string
		exits         []int
		missing       bool
		mounted       bool
		listed        bool
		infoErr       error
		mountErr      error
		parentErr     error
		unknownDevice bool
		cancelOnWait  bool
		wantOK        bool
		wantVerified  bool
	}{
		{name: "Success", exits: []int{0}, wantOK: true},
		{name: "BusyThenSuccess", exits: []int{16, 0}, wantOK: true},
		{name: "BusyThenMissing", exits: []int{16, 1}, missing: true, wantOK: true, wantVerified: true},
		{name: "BusyThenSameDevice", exits: []int{16, 1}, wantOK: true, wantVerified: true},
		{name: "StillMounted", exits: []int{16, 1}, mounted: true},
		{name: "MissingButImageListed", exits: []int{16, 1}, missing: true, listed: true},
		{name: "SameDeviceButImageListed", exits: []int{16, 1}, listed: true},
		{name: "MissingButInfoFailed", exits: []int{16, 1}, missing: true, infoErr: errors.New("info unavailable")},
		{name: "MountCheckFailed", exits: []int{16, 1}, mountErr: os.ErrPermission},
		{name: "ParentCheckFailed", exits: []int{16, 1}, parentErr: os.ErrPermission},
		{name: "ParentMissing", exits: []int{16, 1}, parentErr: os.ErrNotExist},
		{name: "UnknownDevice", exits: []int{16, 1}, unknownDevice: true},
		{name: "NoBusyEvenIfMissing", exits: []int{1}, missing: true},
		{name: "NoBusyInfoFailed", exits: []int{1}, infoErr: errors.New("info unavailable")},
		{name: "CannotStart", exits: []int{-1}, missing: true},
		{name: "BoundedBusyRetries", exits: []int{16, 16, 16, 16, 16}, mounted: true},
		{name: "BusyExhaustedButDetached", exits: []int{16, 16, 16, 16, 16}, missing: true, wantOK: true, wantVerified: true},
		{name: "CancelledBeforeLaterAttempt", exits: []int{16}, missing: true, cancelOnWait: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			mount, image := filepath.Join(dir, "volume"), filepath.Join(dir, "clone.sparseimage")
			info, err := os.Stat(dir)
			if err != nil {
				t.Fatal(err)
			}
			infoCtx, cancelInfo := context.WithCancel(context.Background())
			defer cancelInfo()
			ctx, cancel := context.WithCancel(infoCtx)
			defer cancel()
			var attempts, infoCalls, statCalls int
			var waits []time.Duration
			var logs []string
			rawInfo := "raw image state\n"
			if tc.listed {
				rawInfo += image + "\n"
			}
			run := func(runCtx context.Context, args ...string) ([]byte, int, error) {
				// Match CommandContext: an expired context cannot start a command.
				if err := runCtx.Err(); err != nil {
					return nil, -1, err
				}
				if len(args) == 1 && args[0] == "info" {
					infoCalls++
					return []byte(rawInfo), 0, tc.infoErr
				}
				if len(args) != 2 || args[0] != "detach" || args[1] != mount {
					t.Fatalf("unexpected hdiutil arguments: %q", args)
				}
				if attempts >= len(tc.exits) {
					t.Fatal("extra detach attempt")
				}
				exit := tc.exits[attempts]
				attempts++
				var err error
				if exit != 0 {
					err = fmt.Errorf("injected exit %d", exit)
				}
				return []byte(fmt.Sprintf("detach output %d", attempts)), exit, err
			}
			stat := func(path string) (os.FileInfo, error) {
				statCalls++
				sys := &syscall.Stat_t{Dev: 1}
				switch path {
				case mount:
					if tc.missing {
						return nil, os.ErrNotExist
					}
					if tc.mountErr != nil {
						return nil, tc.mountErr
					}
					if tc.mounted {
						sys.Dev = 2
					}
					if tc.unknownDevice {
						return cloneDetachFileInfo{FileInfo: info}, nil
					}
				case dir:
					if tc.parentErr != nil {
						return nil, tc.parentErr
					}
				default:
					t.Fatalf("unexpected stat path: %s", path)
				}
				return cloneDetachFileInfo{FileInfo: info, sys: sys}, nil
			}
			wait := func(_ context.Context, delay time.Duration) {
				waits = append(waits, delay)
				if tc.cancelOnWait {
					cancel()
				}
			}
			logf := func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
			err = detachCloneCollisionFilesystem(ctx, infoCtx, mount, image, run, stat, wait, logf)
			if (err == nil) != tc.wantOK {
				t.Fatalf("cleanup error = %v; want success = %t", err, tc.wantOK)
			}
			if attempts != len(tc.exits) {
				t.Fatalf("detach attempts = %d; want %d", attempts, len(tc.exits))
			}
			wantWaits := attempts - 1
			if tc.cancelOnWait {
				wantWaits++
			}
			if len(waits) != wantWaits {
				t.Fatalf("waits = %v; want %d waits", waits, wantWaits)
			}
			for i, delay := range waits {
				if delay != time.Second<<i {
					t.Fatalf("wait %d = %s", i, delay)
				}
			}
			log := strings.Join(logs, "\n")
			if strings.Contains(log, "volume was verified detached") != tc.wantVerified {
				t.Fatalf("unexpected verification log: %s", log)
			}
			if err != nil {
				log = err.Error()
			}
			if err != nil || tc.wantVerified {
				if infoCalls != 1 || !strings.Contains(log, rawInfo) {
					t.Fatalf("raw hdiutil info missing: calls=%d: %s", infoCalls, log)
				}
				for i := 1; i <= attempts; i++ {
					if !strings.Contains(log, fmt.Sprintf("attempt %d:", i)) || !strings.Contains(log, fmt.Sprintf("detach output %d", i)) {
						t.Fatalf("attempt %d missing: %s", i, log)
					}
				}
				if tc.infoErr != nil && !strings.Contains(log, tc.infoErr.Error()) {
					t.Fatalf("info error missing: %s", log)
				}
			} else if infoCalls != 0 || statCalls != 0 {
				t.Fatal("successful detach unnecessarily inspected image or mount state")
			}
		})
	}
}

func TestCloneCollisionDirectoryAbsolute(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, name := range []string{"target", "child", "elsewhere/child", "elsewhere/target"} {
		if err := os.MkdirAll(name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, target := range map[string]string{"link": "target", "nested-link": "elsewhere/child"} {
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, target string }{
		{"target", "target"},
		{"child/../target", "target"},
		{"link", "target"},
		{"nested-link/../target", "elsewhere/target"},
		{cwd + "/nested-link/../target", "elsewhere/target"},
	} {
		want, err := filepath.EvalSymlinks(filepath.Join(cwd, tc.target))
		if err != nil {
			t.Fatal(err)
		}
		got, err := cloneCollisionDirectory(tc.path)
		if err != nil || !filepath.IsAbs(got) || got != want {
			t.Fatalf("canonical directory for %q = %q, %v; want %q", tc.path, got, err, want)
		}
	}
}

func TestCloneCollisionDirectoryLogicalPWD(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"actual/child", "actual/tmp"} {
		if err := os.MkdirAll(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "logical")
	if err := os.Symlink(filepath.Join(root, "actual/child"), link); err != nil {
		t.Fatal(err)
	}
	t.Chdir(filepath.Join(root, "actual/child"))
	t.Setenv("PWD", link)
	if cwd, err := os.Getwd(); err != nil || cwd != link {
		t.Fatalf("fixture did not preserve logical PWD: %q: %v", cwd, err)
	}
	got, err := cloneCollisionDirectory("../tmp")
	want := filepath.Join(root, "actual/tmp")
	if err != nil || got != want {
		t.Fatalf("canonical directory under logical PWD = %q, %v; want %q", got, err, want)
	}
}

func TestCloneCollisionCleanupDeadlineBudget(t *testing.T) {
	started := time.Now()
	detachCtx, infoCtx, cancel := cloneCollisionCleanupContexts(context.Background())
	defer cancel()
	created := time.Now()
	infoDeadline, _ := infoCtx.Deadline()
	detachDeadline, _ := detachCtx.Deadline()
	if infoDeadline.Before(started.Add(59*time.Second)) || infoDeadline.After(created.Add(59*time.Second)) {
		t.Fatalf("cleanup deadline is outside the existing 59s command budget: %s", infoDeadline)
	}
	if reserved := infoDeadline.Sub(detachDeadline); reserved != 5*time.Second {
		t.Fatalf("diagnostic reserve = %s; want 5s", reserved)
	}
}

func TestCloneCollisionDetachDeadlineInfo(t *testing.T) {
	// An earlier parent deadline makes the reserved detach deadline expire now,
	// while leaving a live context to actually start the diagnostic command.
	parent, cancelParent := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancelParent()
	detachCtx, infoCtx, cancel := cloneCollisionCleanupContexts(parent)
	defer cancel()
	if !errors.Is(detachCtx.Err(), context.DeadlineExceeded) || infoCtx.Err() != nil {
		t.Fatal("fixture did not isolate detach expiry from the diagnostic budget")
	}
	var calls []string
	rawInfo := "raw state after detach deadline\n"
	run := func(ctx context.Context, args ...string) ([]byte, int, error) {
		calls = append(calls, args[0])
		if err := ctx.Err(); err != nil {
			return nil, -1, err
		}
		if len(args) != 1 || args[0] != "info" {
			t.Fatalf("unexpected live command: %q", args)
		}
		return []byte(rawInfo), 0, nil
	}
	stat := func(string) (os.FileInfo, error) {
		t.Fatal("first failure must not verify detachment")
		return nil, nil
	}
	wait := func(context.Context, time.Duration) { t.Fatal("expired detach must not retry") }
	err := detachCloneCollisionFilesystem(detachCtx, infoCtx, "mount", "image", run, stat, wait, t.Logf)
	if err == nil || !strings.Contains(err.Error(), rawInfo) || !strings.Contains(err.Error(), context.DeadlineExceeded.Error()) {
		t.Fatalf("missing post-deadline diagnostic: %v", err)
	}
	if strings.Join(calls, ",") != "detach,info" {
		t.Fatalf("unexpected commands: %v", calls)
	}
}
