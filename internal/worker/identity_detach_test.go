package worker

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

type identityDetachFileInfo struct {
	os.FileInfo
	sys any
}

func (i identityDetachFileInfo) Sys() any { return i.sys }

// Injected detach results and observations, so Linux and macOS both run the
// decision that the Darwin cleanup makes.
func TestIdentityDetach(t *testing.T) {
	for _, tc := range []struct {
		name          string
		exits         []int
		missing       bool
		mounted       bool
		foreign       bool
		unrecorded    bool
		parentOwned   bool
		otherRoot     bool
		listed        bool
		infoErr       error
		mountErr      error
		parentErr     error
		unknownDevice bool
		cancelOnWait  bool
		holderErr     error
		slowHolder    bool
		wantOK        bool
		wantVerified  bool
		wantBusyLog   bool
		// The cleanup state a failure reports; empty when cleanup succeeds.
		wantState string
	}{
		{name: "Success", exits: []int{0}, wantOK: true},
		{name: "BusyThenSuccess", exits: []int{16, 0}, wantOK: true, wantBusyLog: true},
		{name: "BusyHolderFailedThenSuccess", exits: []int{16, 0}, holderErr: errors.New("holder listing unavailable"), wantOK: true, wantBusyLog: true},
		{name: "SlowHolderStaysInBackoff", exits: []int{16, 0}, slowHolder: true, wantOK: true, wantBusyLog: true},
		{name: "BusyThenMissing", exits: []int{16, 1}, missing: true, wantOK: true, wantVerified: true},
		{name: "BusyThenSameDevice", exits: []int{16, 1}, wantOK: true, wantVerified: true},
		{name: "StillMounted", exits: []int{16, 1}, mounted: true, wantState: identityOwnedAttached},
		{name: "StillMountedAndImageListed", exits: []int{16, 1}, mounted: true, listed: true, wantState: identityOwnedAttached},
		{name: "ForeignVolumeMounted", exits: []int{16, 1}, foreign: true, wantState: identityStateUnknown},
		{name: "NoBusyParentOnOwnedDevice", exits: []int{1}, mounted: true, parentOwned: true, wantState: identityStateUnknown},
		{name: "OtherRootOnOwnedDevice", exits: []int{16, 1}, otherRoot: true, wantState: identityStateUnknown},
		{name: "OwnedIdentityUnrecorded", exits: []int{16, 1}, mounted: true, unrecorded: true, wantState: identityStateUnknown},
		{name: "MissingButImageListed", exits: []int{16, 1}, missing: true, listed: true, wantState: identityStateUnknown},
		{name: "SameDeviceButImageListed", exits: []int{16, 1}, listed: true, wantState: identityStateUnknown},
		{name: "MissingButInfoFailed", exits: []int{16, 1}, missing: true, infoErr: errors.New("info unavailable"), wantState: identityStateUnknown},
		{name: "MountCheckFailed", exits: []int{16, 1}, mountErr: os.ErrPermission, wantState: identityStateUnknown},
		{name: "ParentCheckFailed", exits: []int{16, 1}, parentErr: os.ErrPermission, wantState: identityStateUnknown},
		{name: "ParentCheckFailedWhileMounted", exits: []int{16, 1}, mounted: true, parentErr: os.ErrPermission, wantState: identityStateUnknown},
		{name: "ParentMissing", exits: []int{16, 1}, parentErr: os.ErrNotExist, wantState: identityStateUnknown},
		{name: "UnknownDevice", exits: []int{16, 1}, unknownDevice: true, wantState: identityStateUnknown},
		{name: "BusyHolderFailedThenMissing", exits: []int{16, 1}, missing: true, holderErr: errors.New("holder listing unavailable"), wantOK: true, wantVerified: true},
		{name: "NoBusyEvenIfMissing", exits: []int{1}, missing: true, wantState: identityStateUnknown},
		{name: "NoBusyStillMounted", exits: []int{1}, mounted: true, wantState: identityOwnedAttached},
		{name: "NoBusyImageListed", exits: []int{1}, listed: true, wantState: identityStateUnknown},
		{name: "NoBusyInfoFailed", exits: []int{1}, infoErr: errors.New("info unavailable"), wantState: identityStateUnknown},
		{name: "CannotStart", exits: []int{-1}, missing: true, wantState: identityStateUnknown},
		{name: "BoundedBusyRetries", exits: []int{16, 16, 16, 16, 16}, mounted: true, wantState: identityOwnedAttached},
		{name: "BusyExhaustedButDetached", exits: []int{16, 16, 16, 16, 16}, missing: true, wantOK: true, wantVerified: true},
		{name: "CancelledBeforeLaterAttempt", exits: []int{16}, missing: true, cancelOnWait: true, wantState: identityStateUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			mount, image := filepath.Join(dir, "volume"), filepath.Join(dir, "identity.sparseimage")
			info, err := os.Stat(dir)
			if err != nil {
				t.Fatal(err)
			}
			infoCtx, cancelInfo := context.WithCancel(context.Background())
			defer cancelInfo()
			ctx, cancel := context.WithCancel(infoCtx)
			defer cancel()
			var attempts, infoCalls, statCalls, holderCalls int
			var started []time.Time
			volume := identityVolume{mount: mount, image: image, device: 2, inode: 2}
			if tc.unrecorded {
				volume.device, volume.inode = 0, 0
			}
			var waits []time.Duration
			var logs []string
			rawInfo := "raw image state\n"
			if tc.listed {
				rawInfo += image + "\n"
			}
			detach := func(runCtx context.Context) identityDetachResult {
				// Match CommandContext: an expired context cannot start a command.
				if err := runCtx.Err(); err != nil {
					return identityDetachResult{-1, "", err}
				}
				if attempts >= len(tc.exits) {
					t.Fatal("extra detach attempt")
				}
				exit := tc.exits[attempts]
				attempts++
				started = append(started, time.Now())
				var err error
				if exit != 0 {
					err = fmt.Errorf("injected exit %d", exit)
				}
				return identityDetachResult{exit, fmt.Sprintf("detach output %d", attempts), err}
			}
			hdiutilInfo := func(runCtx context.Context) (string, error) {
				if err := runCtx.Err(); err != nil {
					return "", err
				}
				infoCalls++
				return rawInfo, tc.infoErr
			}
			holders := func(runCtx context.Context) (string, error) {
				if err := runCtx.Err(); err != nil {
					return "", err
				}
				if attempts == 0 || tc.exits[attempts-1] != 16 {
					t.Fatal("holder listing taken without a busy attempt")
				}
				// Before a retry a listing must end within the backoff, leaving room
				// for the command's wait delay. After the last attempt it has 5s,
				// and runs only once the image state has been read.
				limit := identityHolderTimeout
				if attempts < 5 {
					limit = min(limit, time.Second<<(attempts-1)-identityHolderWaitDelay)
				} else if infoCalls != 1 || statCalls == 0 {
					t.Fatal("last holder listing ran before the image state was read")
				}
				deadline, ok := runCtx.Deadline()
				if !ok || time.Until(deadline) > limit {
					t.Fatalf("holder listing after attempt %d is not bounded by %s: %v %t", attempts, limit, deadline, ok)
				}
				holderCalls++
				if tc.slowHolder {
					<-runCtx.Done()
					return fmt.Sprintf("holder output %d\n", attempts), runCtx.Err()
				}
				return fmt.Sprintf("holder output %d\n", attempts), tc.holderErr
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
					// The fixture's volume root is device 2, inode 2.
					if tc.mounted {
						sys.Dev, sys.Ino = 2, 2
					}
					if tc.foreign {
						sys.Dev, sys.Ino = 3, 2
					}
					if tc.otherRoot {
						sys.Dev, sys.Ino = 2, 3
					}
					if tc.unknownDevice {
						return identityDetachFileInfo{FileInfo: info}, nil
					}
				case dir:
					if tc.parentErr != nil {
						return nil, tc.parentErr
					}
					// A mount path on its parent's device is no mount point.
					if tc.parentOwned {
						sys.Dev = 2
					}
				default:
					t.Fatalf("unexpected stat path: %s", path)
				}
				return identityDetachFileInfo{FileInfo: info, sys: sys}, nil
			}
			wait := func(_ context.Context, delay time.Duration) error {
				waits = append(waits, delay)
				if tc.cancelOnWait {
					cancel()
					return context.Canceled
				}
				return nil
			}
			logf := func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
			err = detachIdentityFilesystem(ctx, infoCtx, volume, detach, hdiutilInfo, holders, stat, wait, logf)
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
			// The wait is only what the listing left of the backoff, and the
			// injected wait does not sleep: so the gap between attempts is the
			// listing alone, which must fit inside the backoff it replaces.
			for i, delay := range waits {
				backoff := time.Second << i
				if delay > backoff || delay < 0 || !tc.slowHolder && delay < backoff-50*time.Millisecond ||
					tc.slowHolder && delay > identityHolderWaitDelay+50*time.Millisecond {
					t.Fatalf("wait %d = %s; backoff %s", i, delay, backoff)
				}
			}
			for i := 1; i < len(started); i++ {
				if gap := started[i].Sub(started[i-1]); gap > time.Second<<(i-1) {
					t.Fatalf("attempt %d started %s after attempt %d; backoff %s", i+1, gap, i, time.Second<<(i-1))
				}
			}
			log := strings.Join(logs, "\n")
			if strings.Contains(log, "volume was verified detached (state: "+identityVerifiedDetached+")") != tc.wantVerified {
				t.Fatalf("unexpected verification log: %s", log)
			}
			if strings.Contains(log, "detached by hdiutil after a busy attempt") != tc.wantBusyLog {
				t.Fatalf("unexpected busy-then-detached log: %s", log)
			}
			if len(logs) > 1 || !tc.wantVerified && !tc.wantBusyLog && len(logs) != 0 {
				t.Fatalf("unexpected cleanup logs: %q", logs)
			}
			if err != nil {
				log = err.Error()
			}
			if (err != nil) != (tc.wantState != "") || err != nil && !strings.HasPrefix(log, "hdiutil detach failed (state: "+tc.wantState+";") {
				t.Fatalf("cleanup state = %q; want %q", log, tc.wantState)
			}
			if tc.unrecorded && !strings.Contains(log, "owned check: attached volume identity not recorded)") {
				t.Fatalf("unrecorded attach identity not reported: %s", log)
			}
			// One listing per busy attempt, except after a last busy attempt
			// whose volume was then verified detached.
			listedAfter := func(i int) bool { return tc.exits[i] == 16 && !(i == 4 && tc.wantOK) }
			listings := 0
			for i := range tc.exits {
				if listedAfter(i) {
					listings++
				}
			}
			if holderCalls != listings {
				t.Fatalf("holder listings = %d; want %d", holderCalls, listings)
			}
			if err != nil || tc.wantVerified || tc.wantBusyLog {
				for i, exit := range tc.exits {
					if !strings.Contains(log, fmt.Sprintf("attempt %d started at +", i+1)) || !strings.Contains(log, fmt.Sprintf("attempt %d: exit %d:", i+1, exit)) || !strings.Contains(log, fmt.Sprintf("detach output %d", i+1)) {
						t.Fatalf("attempt %d missing: %s", i+1, log)
					}
					holderErr := tc.holderErr
					if tc.slowHolder {
						holderErr = context.DeadlineExceeded
					}
					holder := fmt.Sprintf("holders after attempt %d (open files on the mount as this user sees them; error: %v):\nholder output %d\n", i+1, holderErr, i+1)
					if strings.Contains(log, holder) != listedAfter(i) {
						t.Fatalf("holder listing for attempt %d: %s", i+1, log)
					}
					unlisted := fmt.Sprintf("holders after attempt %d: not listed: the volume was verified detached first", i+1)
					if strings.Contains(log, unlisted) != (exit == 16 && !listedAfter(i)) {
						t.Fatalf("missing holder listing for attempt %d not recorded: %s", i+1, log)
					}
				}
			}
			if err != nil || tc.wantVerified {
				if infoCalls != 1 || !strings.Contains(log, rawInfo) {
					t.Fatalf("raw hdiutil info missing: calls=%d: %s", infoCalls, log)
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

func TestIdentityDetachDeadline(t *testing.T) {
	infoCtx, cancelInfo := context.WithCancel(context.Background())
	defer cancelInfo()
	ctx, cancel := context.WithTimeout(infoCtx, time.Second)
	defer cancel()
	calls := 0
	detach := func(context.Context) identityDetachResult {
		calls++
		return identityDetachResult{16, "busy output", errors.New("busy")}
	}
	info := func(context.Context) (string, error) { return "raw state at deadline\n", nil }
	holders := func(context.Context) (string, error) { return "holder at deadline\n", nil }
	// Even a missing mount must not verify a single busy attempt.
	stat := func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	// Keep the backoff timer later than the deadline to avoid a timer race.
	wait := func(ctx context.Context, _ time.Duration) error { return waitIdentityDetach(ctx, 2*time.Second) }
	volume := identityVolume{mount: "mount", image: "image", device: 2, inode: 2}
	err := detachIdentityFilesystem(ctx, infoCtx, volume, detach, info, holders, stat, wait, t.Logf)
	if err == nil || calls != 1 || !strings.Contains(err.Error(), "state: unknown; timeout: context deadline exceeded") ||
		!strings.Contains(err.Error(), "holder at deadline") ||
		!strings.Contains(err.Error(), "attempt 1: exit 16: busy: busy output") || !strings.Contains(err.Error(), "raw state at deadline") {
		t.Fatalf("deadline did not stop retries with diagnostics: calls=%d err=%v", calls, err)
	}
}

func TestIdentityDetachDeadlineInfo(t *testing.T) {
	// An earlier parent deadline makes the reserved detach deadline expire now,
	// while leaving a live context to actually start the diagnostic command.
	parent, cancelParent := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancelParent()
	detachCtx, infoCtx, cancel := identityCleanupContexts(parent)
	defer cancel()
	if !errors.Is(detachCtx.Err(), context.DeadlineExceeded) || infoCtx.Err() != nil {
		t.Fatal("fixture did not isolate detach expiry from the diagnostic budget")
	}
	detach := func(context.Context) identityDetachResult {
		t.Fatal("expired detach context must not start a command")
		return identityDetachResult{}
	}
	rawInfo := "raw state after detach deadline\n"
	info := func(ctx context.Context) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		return rawInfo, nil
	}
	// Even a missing mount must not verify cleanup without an attempt.
	stat := func(string) (os.FileInfo, error) { return nil, os.ErrNotExist }
	wait := func(context.Context, time.Duration) error {
		t.Fatal("expired detach must not retry")
		return nil
	}
	holders := func(context.Context) (string, error) {
		t.Fatal("no attempt must not list holders")
		return "", nil
	}
	volume := identityVolume{mount: "mount", image: "image", device: 2, inode: 2}
	err := detachIdentityFilesystem(detachCtx, infoCtx, volume, detach, info, holders, stat, wait, t.Logf)
	if err == nil || !strings.HasPrefix(err.Error(), "hdiutil detach failed (state: unknown;") || !strings.Contains(err.Error(), rawInfo) || !strings.Contains(err.Error(), context.DeadlineExceeded.Error()) {
		t.Fatalf("missing post-deadline diagnostic: %v", err)
	}
}

func TestIdentityCleanupDeadlineBudget(t *testing.T) {
	started := time.Now()
	detachCtx, infoCtx, cancel := identityCleanupContexts(context.Background())
	defer cancel()
	created := time.Now()
	infoDeadline, _ := infoCtx.Deadline()
	detachDeadline, _ := detachCtx.Deadline()
	if infoDeadline.Before(started.Add(55*time.Second)) || infoDeadline.After(created.Add(55*time.Second)) {
		t.Fatalf("cleanup deadline is outside the existing 55s budget: %s", infoDeadline)
	}
	if reserved := infoDeadline.Sub(detachDeadline); reserved != 5*time.Second {
		t.Fatalf("diagnostic reserve = %s; want 5s", reserved)
	}
}

func TestIdentityDirectoryAbsolute(t *testing.T) {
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
		got, err := identityDirectory(tc.path)
		if err != nil || !filepath.IsAbs(got) || got != want {
			t.Fatalf("canonical directory for %q = %q, %v; want %q", tc.path, got, err, want)
		}
	}
}

func TestIdentityDirectoryLogicalPWD(t *testing.T) {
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
	got, err := identityDirectory("../tmp")
	want := filepath.Join(root, "actual/tmp")
	if err != nil || got != want {
		t.Fatalf("canonical directory under logical PWD = %q, %v; want %q", got, err, want)
	}
}

func TestIdentityHoldersBounded(t *testing.T) {
	// The cap applies while output is read: every write is drained in full,
	// and only the first limit bytes are kept.
	out := &identityCappedOutput{limit: 10}
	for _, chunk := range []string{"0123", "456789ab", "cdef"} {
		if n, err := out.Write([]byte(chunk)); n != len(chunk) || err != nil {
			t.Fatalf("write %q = %d, %v", chunk, n, err)
		}
	}
	if len(out.data) != 10 || out.String() != "0123456789\n[holder listing truncated]" {
		t.Fatalf("capped output = %q (%d bytes kept)", out.String(), len(out.data))
	}
	exact := &identityCappedOutput{limit: 4}
	exact.Write([]byte("abcd"))
	if exact.String() != "abcd" {
		t.Fatalf("output at the limit reported truncated: %q", exact.String())
	}
	// The listing has its own deadline, never later than the limit given.
	got := identityHolders(context.Background(), func(ctx context.Context) (string, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 300*time.Millisecond {
			t.Fatal("holder listing not bounded by its limit")
		}
		return "listing\n", nil
	}, 3, 300*time.Millisecond)
	if got != "holders after attempt 3 (open files on the mount as this user sees them; error: <nil>):\nlisting\n" {
		t.Fatalf("holder record = %q", got)
	}
	// An expired detach deadline leaves the listing unstarted, and says so.
	expired, cancel := context.WithCancel(context.Background())
	cancel()
	got = identityHolders(expired, func(ctx context.Context) (string, error) { return "", ctx.Err() }, 1, time.Second)
	if !strings.Contains(got, "error: context canceled") {
		t.Fatalf("unstarted holder listing not recorded: %s", got)
	}
}
