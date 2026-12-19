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

// The listing recorded by a hosted macOS run after a busy detach unmounted the
// volume but left the sparse image attached; only the runner's TMPDIR is a placeholder.
const (
	cloneDetachCapture      = "testdata/hdiutil-info-unmounted-image-darwin.txt"
	cloneDetachCapturedDir  = "@TMPDIR@/TestCaseInsensitiveMirrorClone586728150/001"
	cloneDetachCapturedDisk = "/dev/disk7"
)

func cloneDetachListing(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(cloneDetachCapture)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), cloneDetachCapturedDir+"/clone.sparseimage") {
		t.Fatal("capture lost the owned image path")
	}
	return string(data)
}

func TestCloneCollisionOwnedDevice(t *testing.T) {
	capture := cloneDetachListing(t)
	owned := cloneDetachCapturedDir + "/clone.sparseimage"
	ownedBlock := capture[strings.LastIndex(capture, "================================================\n"):]
	for _, tc := range []struct {
		name, info, image, want, wantErr string
		listed                           bool
	}{
		{name: "Owned", info: capture, image: owned, want: cloneDetachCapturedDisk, listed: true},
		{name: "Absent", info: capture, image: cloneDetachCapturedDir + "/other.sparseimage"},
		{name: "AbsentPrefix", info: capture, image: cloneDetachCapturedDir + "/clone"},
		// The captured system images each hold two whole disks: ambiguous, never guessed.
		{name: "TwoWholeDisks", info: capture, image: "/System/Library/AssetsV2/com_apple_MobileAsset_PKITrustStore/purpose_auto/6dd55b0d06633a00de6f57ccb910a66a5ba2409a.asset/AssetData/Restore/SECUREPKITRUSTSTOREASSETS_SECUREPKITRUSTSTORE_Cryptex.dmg", wantErr: "2 whole-disk devices"},
		{name: "NoImages", info: "framework       : 683.160.3.702.1\ndriver          : 683.160.3.702.1\nimages          : 0\n", image: owned},
		{name: "NoWholeDisk", info: strings.Replace(capture, "/dev/disk7\tGUID_partition_scheme\t\n", "", 1), image: owned, wantErr: "0 whole-disk devices"},
		{name: "ListedTwice", info: strings.Replace(capture, "images          : 3", "images          : 4", 1) + ownedBlock, image: owned, wantErr: "listed 2 times"},
		{name: "Empty", info: "", image: owned, wantErr: "header count -1"},
		{name: "Unrecognized", info: "raw image state\n" + owned + "\n", image: owned, wantErr: "header count -1"},
		{name: "CountMismatch", info: strings.Replace(capture, "images          : 3", "images          : 2", 1), image: owned, wantErr: "3 image blocks; header count 2"},
		{name: "BadCount", info: strings.Replace(capture, "images          : 3", "images          : three", 1), image: owned, wantErr: "unreadable image count"},
		{name: "BlockWithoutPath", info: strings.Replace(capture, "image-path      : /System", "image-paths     : /System", 1), image: owned, wantErr: "0 image paths"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			device, listed, err := cloneCollisionOwnedDevice([]byte(tc.info), tc.image)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || listed || device != "" {
					t.Fatalf("got %q, listed=%t, %v; want error %q", device, listed, err, tc.wantErr)
				}
				return
			}
			if err != nil || listed != tc.listed || device != tc.want {
				t.Fatalf("got %q, listed=%t, %v; want %q, listed=%t", device, listed, err, tc.want, tc.listed)
			}
		})
	}
}

func TestCloneCollisionDetach(t *testing.T) {
	capture := cloneDetachListing(t)
	// The mount state a failure reports once the final check computed it.
	const gone, stays = "not mounted: true; mount check: <nil>", "not mounted: false; mount check: <nil>"
	for _, tc := range []struct {
		name          string
		exits         []int // detach of the mount path, in order
		devices       []int // detach of the listed device, after the mount path attempts
		missing       bool
		mounted       bool
		listed        bool // the image is listed until a device detach succeeds
		listedAfter   bool // the image is still listed after a device detach succeeded
		garbled       bool
		aliasOnly     bool // the image is named only outside image-path
		infoErr       error
		mountErr      error
		parentErr     error
		unknownDevice bool
		cancelOnWait  bool
		wantOK        bool
		wantVerified  bool
		wantInfoCalls int
		wantMount     string // the mount state a failure reports; empty: not checked
	}{
		{name: "Success", exits: []int{0}, wantOK: true},
		{name: "BusyThenSuccess", exits: []int{16, 0}, wantOK: true},
		{name: "BusyThenMissing", exits: []int{16, 1}, missing: true, wantOK: true, wantVerified: true},
		{name: "BusyThenSameDevice", exits: []int{16, 1}, wantOK: true, wantVerified: true},
		{name: "StillMounted", exits: []int{16, 1}, mounted: true, wantMount: stays},
		{name: "MissingButImageListed", exits: []int{16, 1}, devices: []int{0}, missing: true, listed: true, listedAfter: true, wantInfoCalls: 2, wantMount: gone},
		{name: "SameDeviceButImageListed", exits: []int{16, 1}, devices: []int{0}, listed: true, listedAfter: true, wantInfoCalls: 2, wantMount: gone},
		{name: "MissingButInfoFailed", exits: []int{16, 1}, missing: true, infoErr: errors.New("info unavailable"), wantMount: gone},
		{name: "MountCheckFailed", exits: []int{16, 1}, mountErr: os.ErrPermission, wantMount: "not mounted: false; mount check: permission denied"},
		{name: "ParentCheckFailed", exits: []int{16, 1}, parentErr: os.ErrPermission, wantMount: "not mounted: false; mount check: permission denied"},
		{name: "ParentMissing", exits: []int{16, 1}, parentErr: os.ErrNotExist, wantMount: "not mounted: false; mount check: file does not exist"},
		{name: "UnknownDevice", exits: []int{16, 1}, unknownDevice: true, wantMount: "not mounted: false; mount check: filesystem device identity unavailable"},
		{name: "NoBusyEvenIfMissing", exits: []int{1}, missing: true},
		{name: "NoBusyImageListed", exits: []int{1}, missing: true, listed: true},
		{name: "NoBusyInfoFailed", exits: []int{1}, infoErr: errors.New("info unavailable")},
		{name: "CannotStart", exits: []int{-1}, missing: true},
		{name: "BoundedBusyRetries", exits: []int{16, 16, 16, 16, 16}, mounted: true, wantMount: stays},
		{name: "BusyExhaustedButDetached", exits: []int{16, 16, 16, 16, 16}, missing: true, wantOK: true, wantVerified: true},
		{name: "CancelledBeforeLaterAttempt", exits: []int{16}, missing: true, cancelOnWait: true},
		// The sequence recorded by hosted macOS runs: the busy attempt unmounted the
		// volume, the mount path is gone, and the image stays on its device.
		{name: "RecordedImageLeftAttached", exits: []int{16, 1}, devices: []int{0}, listed: true, wantOK: true, wantVerified: true, wantInfoCalls: 2},
		{name: "RecordedMountMissing", exits: []int{16, 1}, devices: []int{0}, missing: true, listed: true, wantOK: true, wantVerified: true, wantInfoCalls: 2},
		{name: "DeviceDetachFailed", exits: []int{16, 1}, devices: []int{1}, listed: true, wantInfoCalls: 2},
		// A busy device detach is retried on the same device, like a busy mount path.
		{name: "DeviceDetachBusy", exits: []int{16, 1}, devices: []int{16, 1}, listed: true, wantInfoCalls: 2},
		{name: "DeviceDetachBusyThenSuccess", exits: []int{16, 1}, devices: []int{16, 0}, listed: true, wantOK: true, wantVerified: true, wantInfoCalls: 2},
		{name: "DeviceDetachBusyPastBound", exits: []int{16, 1}, devices: []int{16, 16, 16}, listed: true, wantInfoCalls: 2},
		{name: "DeviceDetachBusyAtBound", exits: []int{16, 16, 16, 1}, devices: []int{16}, listed: true, wantInfoCalls: 2},
		{name: "DeviceDetachWithinBound", exits: []int{16, 16, 16, 1}, devices: []int{0}, listed: true, wantOK: true, wantVerified: true, wantInfoCalls: 2},
		{name: "NoDeviceDetachPastBound", exits: []int{16, 16, 16, 16, 1}, listed: true, wantMount: gone},
		{name: "UnreadableListingBeforeRetry", exits: []int{16, 1}, listed: true, infoErr: errors.New("info unavailable"), wantMount: gone},
		{name: "UnrecognizedListingBeforeRetry", exits: []int{16, 1}, listed: true, garbled: true, wantMount: gone},
		{name: "ImageOnlyInAlias", exits: []int{16, 1}, aliasOnly: true, wantMount: gone},
		{name: "StillMountedImageListed", exits: []int{16, 1}, mounted: true, listed: true, wantMount: stays},
		{name: "StillMountedBusyThenSuccess", exits: []int{16, 16, 0}, mounted: true, listed: true, wantOK: true},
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
			var mountAttempts, deviceAttempts, infoCalls, statCalls int
			var waits, wantWaits []time.Duration
			var logs, listings []string
			listed := tc.listed
			listing := func() string {
				owner := filepath.Join(dir, "elsewhere")
				if listed {
					owner = dir
				}
				if tc.garbled {
					return "raw image state\n" + image + "\n"
				}
				raw := strings.ReplaceAll(capture, cloneDetachCapturedDir, owner)
				if tc.aliasOnly {
					raw = strings.ReplaceAll(capture, cloneDetachCapturedDir, dir)
					raw = strings.Replace(raw, "image-path      : "+dir, "image-path      : "+owner, 1)
				}
				return raw
			}
			run := func(runCtx context.Context, args ...string) ([]byte, int, error) {
				// Match CommandContext: an expired context cannot start a command.
				if err := runCtx.Err(); err != nil {
					return nil, -1, err
				}
				if len(args) == 1 && args[0] == "info" {
					infoCalls++
					raw := listing()
					listings = append(listings, raw)
					return []byte(raw), 0, tc.infoErr
				}
				var exit int
				switch {
				case len(args) == 2 && args[0] == "detach" && args[1] == mount && deviceAttempts == 0:
					if mountAttempts >= len(tc.exits) {
						t.Fatal("extra mount path detach attempt")
					}
					exit = tc.exits[mountAttempts]
					mountAttempts++
				case len(args) == 2 && args[0] == "detach" && args[1] == cloneDetachCapturedDisk && mountAttempts == len(tc.exits):
					if deviceAttempts >= len(tc.devices) {
						t.Fatal("extra device detach attempt")
					}
					exit = tc.devices[deviceAttempts]
					deviceAttempts++
					if exit == 0 {
						listed = tc.listedAfter
					}
				default:
					t.Fatalf("unexpected hdiutil arguments: %q", args)
				}
				// Every busy attempt before the last allowed one backs off before the next.
				if attempt := mountAttempts + deviceAttempts; exit == 16 && attempt < 5 {
					wantWaits = append(wantWaits, time.Second<<(attempt-1))
				}
				var err error
				if exit != 0 {
					err = fmt.Errorf("injected exit %d", exit)
				}
				return []byte(fmt.Sprintf("detach output %d", mountAttempts+deviceAttempts)), exit, err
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
			if mountAttempts != len(tc.exits) || deviceAttempts != len(tc.devices) {
				t.Fatalf("detach attempts = %d on the mount path, %d on the device; want %d, %d",
					mountAttempts, deviceAttempts, len(tc.exits), len(tc.devices))
			}
			attempts := mountAttempts + deviceAttempts
			if attempts > 5 {
				t.Fatalf("detach attempts = %d; want at most 5", attempts)
			}
			if fmt.Sprint(waits) != fmt.Sprint(wantWaits) {
				t.Fatalf("waits = %v; want %v", waits, wantWaits)
			}
			log := strings.Join(logs, "\n")
			if strings.Contains(log, "volume was verified detached") != tc.wantVerified {
				t.Fatalf("unexpected verification log: %s", log)
			}
			if strings.Contains(log, "detaching the device") != (deviceAttempts > 0) {
				t.Fatalf("unexpected device retry log: %s", log)
			}
			if err != nil {
				log = err.Error()
			}
			if err != nil || tc.wantVerified {
				wantInfoCalls := max(tc.wantInfoCalls, 1)
				if infoCalls != wantInfoCalls || !strings.Contains(log, listings[len(listings)-1]) {
					t.Fatalf("raw hdiutil info missing: calls=%d, want %d: %s", infoCalls, wantInfoCalls, log)
				}
				for i := 1; i <= attempts; i++ {
					if !strings.Contains(log, fmt.Sprintf("attempt %d:", i)) || !strings.Contains(log, fmt.Sprintf("detach output %d", i)) {
						t.Fatalf("attempt %d missing: %s", i, log)
					}
				}
				if tc.infoErr != nil && !strings.Contains(log, tc.infoErr.Error()) {
					t.Fatalf("info error missing: %s", log)
				}
				if err != nil {
					wantMount := tc.wantMount
					if wantMount == "" {
						wantMount = "mount state: not checked"
					}
					if !strings.Contains(log, "(timeout: "+fmt.Sprint(ctx.Err())+"; "+wantMount+"; listed: ") {
						t.Fatalf("mount state missing or wrong, want %q: %s", wantMount, log)
					}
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
