package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/core"
)

// Darwin uses a disposable HFS+ image. All
// repositories, staging paths and capability probes belong to this test.
func cloneCollisionFilesystem(t *testing.T) (bool, string) {
	t.Helper()
	dir := t.TempDir()
	if runtime.GOOS == "darwin" {
		// Match the canonical absolute image path reported by hdiutil info.
		resolved, err := cloneCollisionDirectory(dir)
		if err != nil {
			t.Fatal(err)
		}
		dir = resolved
		image, mount := filepath.Join(dir, "clone.sparseimage"), filepath.Join(dir, "volume")
		if err := os.Mkdir(mount, 0700); err != nil {
			t.Fatal(err)
		}
		run := func(args ...string) {
			t.Helper()
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if out, err := exec.CommandContext(ctx, "/usr/bin/hdiutil", args...).CombinedOutput(); err != nil {
				t.Fatalf("hdiutil %s: %v: %s", args[0], err, out)
			}
		}
		run("create", "-size", "128m", "-type", "SPARSE", "-fs", "HFS+", "-volname", "clone-fixture", image)
		run("attach", "-nobrowse", "-owners", "on", "-mountpoint", mount, image)
		t.Cleanup(func() {
			detachCtx, infoCtx, cancel := cloneCollisionCleanupContexts(context.Background())
			defer cancel()
			run := func(ctx context.Context, args ...string) ([]byte, int, error) {
				cmd := exec.CommandContext(ctx, "/usr/bin/hdiutil", args...)
				cmd.WaitDelay = time.Second
				out, err := cmd.CombinedOutput()
				exitCode := -1
				if cmd.ProcessState != nil {
					exitCode = cmd.ProcessState.ExitCode()
				}
				return out, exitCode, err
			}
			wait := func(ctx context.Context, delay time.Duration) {
				timer := time.NewTimer(delay)
				defer timer.Stop()
				select {
				case <-timer.C:
				case <-ctx.Done():
				}
			}
			if err := detachCloneCollisionFilesystem(detachCtx, infoCtx, mount, image, run, os.Stat, wait, t.Logf); err != nil {
				t.Fatal(err)
			}
		})
		dir = mount
	}
	t.Setenv("TMPDIR", dir)
	t.Setenv("GOTMPDIR", dir)
	caseAliases := false
	for i, pair := range [][2]string{{"Case", "case"}, {"caf\u00e9", "cafe\u0301"}} {
		path := filepath.Join(dir, pair[0])
		if err := os.WriteFile(path, []byte("capability"), 0600); err != nil {
			t.Fatal(err)
		}
		a, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.Stat(filepath.Join(dir, pair[1]))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		aliases := err == nil && os.SameFile(a, b)
		t.Logf("filesystem capability %q / %q: aliases=%t", pair[0], pair[1], aliases)
		if runtime.GOOS == "darwin" && !aliases {
			t.Fatal("required case/Unicode-insensitive filesystem capability missing")
		}
		if i == 0 {
			caseAliases = aliases
		}
	}
	volume, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return caseAliases, volume
}

// hdiutil info reports absolute paths even when TMPDIR was relative.
func cloneCollisionDirectory(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		// Preserve symlink/.. semantics, including those in a logical PWD.
		// Abs and Join would clean away .. before resolving the symlink.
		dir = cwd + string(filepath.Separator) + dir
	}
	return filepath.EvalSymlinks(dir)
}

func cloneCollisionCleanupContexts(parent context.Context) (context.Context, context.Context, context.CancelFunc) {
	// Keep the existing minute limit, including one second for output pipes,
	// and reserve five seconds within it to inspect image state after a timeout.
	infoCtx, cancelInfo := context.WithTimeout(parent, time.Minute-time.Second)
	deadline, _ := infoCtx.Deadline()
	detachCtx, cancelDetach := context.WithDeadline(infoCtx, deadline.Add(-5*time.Second))
	return detachCtx, infoCtx, func() {
		cancelDetach()
		cancelInfo()
	}
}

// Keep the retry decision injectable so Linux also exercises the macOS cleanup policy.
func detachCloneCollisionFilesystem(ctx, infoCtx context.Context, mount, image string,
	run func(context.Context, ...string) ([]byte, int, error), stat func(string) (os.FileInfo, error),
	wait func(context.Context, time.Duration), logf func(string, ...any),
) error {
	var attempts []string
	var info []byte
	var infoErr error
	busy, haveInfo, deviceDetached := false, false, false
	target := mount
	for attempt := 1; attempt <= 5; attempt++ {
		out, exitCode, err := run(ctx, "detach", target)
		attempts = append(attempts, fmt.Sprintf("attempt %d: exit %d: %v: %s", attempt, exitCode, err, out))
		if err == nil {
			if target == mount {
				return nil
			}
			// The device detach still has to be verified below.
			deviceDetached = true
			break
		}
		if attempt == 5 || ctx.Err() != nil {
			break
		}
		if exitCode != 16 {
			// A device detach that fails for any reason but busy is final.
			if !busy || target != mount {
				break
			}
			// A busy attempt can unmount the volume without ejecting the image,
			// and then the mount path no longer names it. Retry on the device that
			// a fresh listing ties to this image, only once the volume is gone.
			if unmounted, mountErr := cloneCollisionMountAbsent(mount, stat); !unmounted || mountErr != nil {
				break
			}
			info, _, infoErr = run(infoCtx, "info")
			haveInfo = true
			if infoErr != nil {
				break
			}
			device, listed, listErr := cloneCollisionOwnedDevice(info, image)
			if listErr != nil || !listed {
				break
			}
			logf("hdiutil detach: volume is gone but %s is attached at %s; detaching the device (%s)", image, device, attempts[len(attempts)-1])
			target, haveInfo = device, false
			continue
		}
		// A busy mount path or device is retried on the same target, within the same bound.
		busy = true
		delay := time.Second << (attempt - 1)
		logf("hdiutil detach %s busy; retrying in %s (%s)", target, delay, attempts[len(attempts)-1])
		wait(ctx, delay)
		if ctx.Err() != nil {
			break
		}
	}
	// A device that was never detached leaves the image attached: never read the listing as gone.
	deviceFailed := target != mount && !deviceDetached
	// Always retain the raw image state on failure, even without a prior busy result.
	if !haveInfo {
		info, _, infoErr = run(infoCtx, "info")
	}
	var listed bool
	var listErr error
	if infoErr == nil {
		_, listed, listErr = cloneCollisionOwnedDevice(info, image)
	}
	mountState := "mount state: not checked"
	if busy && len(attempts) > 1 && !deviceFailed {
		unmounted, mountErr := cloneCollisionMountAbsent(mount, stat)
		// Keep the substring check too: a mention outside image-path is never read as gone.
		if unmounted && mountErr == nil && infoErr == nil && listErr == nil && !listed && !strings.Contains(string(info), image) {
			logf("hdiutil detach: volume was verified detached:\n%s\nhdiutil info:\n%s", strings.Join(attempts, "\n"), info)
			return nil
		}
		mountState = fmt.Sprintf("not mounted: %t; mount check: %v", unmounted, mountErr)
	}
	return fmt.Errorf("hdiutil detach failed (timeout: %v; %s; listed: %t; listing: %v):\n%s\nhdiutil info (error: %v):\n%s",
		ctx.Err(), mountState, listed, listErr, strings.Join(attempts, "\n"), infoErr, info)
}

var cloneCollisionWholeDisk = regexp.MustCompile(`^/dev/disk[0-9]+$`)

// cloneCollisionOwnedDevice reads the text form of hdiutil info and returns the
// whole-disk device of the block whose image-path is image. listed is false
// only when the listing is fully understood and no block names image; any
// listing it cannot read with certainty is an error.
func cloneCollisionOwnedDevice(info []byte, image string) (device string, listed bool, err error) {
	var header []string
	var blocks [][]string
	for _, line := range strings.Split(string(info), "\n") {
		if line != "" && strings.Trim(line, "=") == "" {
			blocks = append(blocks, nil)
		} else if len(blocks) == 0 {
			header = append(header, line)
		} else {
			blocks[len(blocks)-1] = append(blocks[len(blocks)-1], line)
		}
	}
	count := -1
	for _, line := range header {
		if key, value, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(key) == "images" {
			if count, err = strconv.Atoi(strings.TrimSpace(value)); err != nil || count < 0 {
				return "", false, fmt.Errorf("hdiutil info: unreadable image count %q", line)
			}
		}
	}
	if count < 0 || count != len(blocks) {
		return "", false, fmt.Errorf("hdiutil info: %d image blocks; header count %d", len(blocks), count)
	}
	var devices []string
	for _, block := range blocks {
		var paths, disks []string
		for _, line := range block {
			if key, value, ok := strings.Cut(line, ":"); ok && strings.TrimSpace(key) == "image-path" {
				paths = append(paths, strings.TrimPrefix(value, " "))
			} else if name, _, _ := strings.Cut(line, "\t"); cloneCollisionWholeDisk.MatchString(name) {
				disks = append(disks, name)
			}
		}
		if len(paths) != 1 {
			return "", false, fmt.Errorf("hdiutil info: image block with %d image paths", len(paths))
		}
		if paths[0] != image {
			continue
		}
		if len(disks) != 1 {
			return "", false, fmt.Errorf("hdiutil info: %s has %d whole-disk devices", image, len(disks))
		}
		devices = append(devices, disks[0])
	}
	switch len(devices) {
	case 0:
		return "", false, nil
	case 1:
		return devices[0], true, nil
	}
	return "", false, fmt.Errorf("hdiutil info: %s is listed %d times", image, len(devices))
}

func cloneCollisionMountAbsent(mount string, stat func(string) (os.FileInfo, error)) (bool, error) {
	mounted, err := stat(mount)
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	parent, err := stat(filepath.Dir(mount))
	if err != nil {
		return false, err
	}
	device, _, ok := identity(mounted)
	parentDevice, _, parentOK := identity(parent)
	if !ok || !parentOK {
		return false, errors.New("filesystem device identity unavailable")
	}
	return device == parentDevice, nil
}

func newCloneCollisionFixture(t *testing.T, volume string) *removal {
	t.Helper()
	x := newRemoval(t)
	rel, err := filepath.Rel(volume, x.tmp)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatal("fixture escaped the disposable filesystem")
	}
	device := func(path string) uint64 {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		dev, _, ok := identity(info)
		if !ok {
			t.Fatal("filesystem device identity unavailable")
		}
		return dev
	}
	if device(x.tmp) != device(volume) {
		t.Fatal("fixture is not on the disposable filesystem device")
	}
	return x
}

// Reuse real local Git fixtures, and preserve both inode and content evidence.
// This fixture never asks the removal proof to inspect unrelated processes.
func clonePreservation(t *testing.T, x *removal) func() {
	t.Helper()
	x.commit(x.clone, "unpushed")
	x.write("untracked", "only local copy\n")
	sentinel := filepath.Join(x.root, "sentinel")
	if err := os.WriteFile(sentinel, []byte("unrelated\n"), 0600); err != nil {
		t.Fatal(err)
	}
	head := x.git(x.clone, "rev-parse", "HEAD")
	status := x.git(x.clone, "status", "--porcelain=v1")
	if x.git(x.clone, "rev-list", "--count", "origin/main..HEAD") != "1" || !strings.Contains(status, "?? untracked") {
		t.Fatal("fixture lacks untracked/unpushed work")
	}
	paths := []string{x.clone, filepath.Join(x.clone, "unpushed"), filepath.Join(x.clone, "untracked"), sentinel}
	infos := make([]os.FileInfo, len(paths))
	contents := make([][]byte, len(paths))
	for i, path := range paths {
		var err error
		infos[i], err = os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !infos[i].IsDir() {
			contents[i], err = os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	return func() {
		t.Helper()
		for i, path := range paths {
			after, err := os.Stat(path)
			if err != nil || !os.SameFile(infos[i], after) {
				t.Fatalf("protected fixture identity changed: %s: %v", filepath.Base(path), err)
			}
			if !after.IsDir() {
				data, err := os.ReadFile(path)
				if err != nil || string(data) != string(contents[i]) {
					t.Fatalf("protected fixture contents changed: %s: %v", filepath.Base(path), err)
				}
			}
		}
		if x.git(x.clone, "rev-parse", "HEAD") != head || x.git(x.clone, "status", "--porcelain=v1") != status {
			t.Fatal("untracked/unpushed work changed")
		}
	}
}

func TestCaseInsensitiveMirrorClone(t *testing.T) {
	aliases, volume := cloneCollisionFilesystem(t)
	// A fresh T is required: the parent already cached its pre-mount TempDir.
	t.Run("OnVolume", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			pair [2]string
		}{{"Case", [2]string{"Repo.git", "repo.git"}}, {"Unicode", [2]string{"caf\u00e9.git", "cafe\u0301.git"}}} {
			t.Run("Mirror"+tc.name, func(t *testing.T) {
				x := newCloneCollisionFixture(t, volume)
				preserved := clonePreservation(t, x)
				defer preserved()
				m := x.r.Maker
				var mirrors [2]string
				var first os.FileInfo
				for i, name := range tc.pair {
					source := filepath.Join(x.tmp, name)
					if _, err := os.Stat(source); errors.Is(err, os.ErrNotExist) {
						x.git(x.tmp, "clone", "--bare", "--", x.bare, source)
					} else if err != nil {
						t.Fatal(err)
					}
					repo := "file://" + source
					key := MirrorKey(repo)
					if len(key) != 64 || strings.Trim(key, "0123456789abcdef") != "" || key != MirrorKey(source) || key != MirrorKey(repo+"/") {
						t.Fatal("mirror canonical-key contract changed")
					}
					mirrors[i] = filepath.Join(m.Root, "mirrors", key+".git")
					if i == 1 && mirrors[0] == mirrors[1] {
						t.Fatal("distinct mirror identities collapsed")
					}
					got, unlock := m.mirror(context.Background(), repo)
					unlock()
					if got != mirrors[i] {
						t.Fatal("mirror fell back instead of proving isolated publication")
					}
					info, err := os.Stat(got)
					if err != nil {
						t.Fatal(err)
					}
					if i == 0 {
						first = info
						// An actual local-only ref is retained alongside an unrelated file.
						x.git(got, "fetch", x.clone, "HEAD:refs/keep/local-work")
						if err := os.WriteFile(filepath.Join(got, "sentinel"), []byte("first mirror\n"), 0600); err != nil {
							t.Fatal(err)
						}
					} else if os.SameFile(first, info) {
						t.Fatal("distinct mirror records share a directory")
					}
				}
				if after, err := os.Stat(mirrors[0]); err != nil || !os.SameFile(first, after) {
					t.Fatal("first mirror replaced", err)
				}
				if x.git(mirrors[0], "rev-parse", "refs/keep/local-work") != x.git(x.clone, "rev-parse", "HEAD") {
					t.Fatal("local-only mirror ref changed")
				}
				if b, err := os.ReadFile(filepath.Join(mirrors[0], "sentinel")); err != nil || string(b) != "first mirror\n" {
					t.Fatal("first mirror sentinel changed", err)
				}
			})
		}
		for _, phase := range []string{"Existing", "Publication", "Recovery"} {
			t.Run("CloneCase"+phase, func(t *testing.T) {
				x := newCloneCollisionFixture(t, volume)
				m := x.r.Maker
				handle, other := "clone", "Clone"
				if !aliases {
					other = handle
					t.Log("case-sensitive host: exact-name refusal control only; hosted macOS supplies alias proof")
				}
				target := filepath.Join(x.root, Dir, other)
				if phase == "Existing" {
					if err := os.Rename(x.clone, target); err != nil {
						t.Fatal(err)
					}
					x.clone = target
				}
				preserved := clonePreservation(t, x)
				defer preserved()
				var stage string
				var p core.Placement
				var collision os.FileInfo
				paused := errors.New("fixture journal pause")
				_, err := m.CloneRegistered(context.Background(), handle, "file://"+x.bare, func(s string, placement core.Placement) error {
					stage, p = s, placement
					if phase == "Existing" {
						t.Fatal("existing alias reached clone journal")
					}
					// Empty directories are intentional: plain rename could replace one.
					if err := os.Mkdir(target, 0700); err != nil {
						t.Fatal(err)
					}
					var err error
					collision, err = os.Stat(target)
					if err != nil {
						t.Fatal(err)
					}
					if phase == "Recovery" {
						return paused
					}
					return nil
				})
				if phase == "Recovery" {
					if !errors.Is(err, paused) {
						t.Fatal("clone did not reach journal pause", err)
					}
					err = m.RecoverClone(context.Background(), stage, p)
					if err == nil && samePlacement(p.Dir, p) {
						t.Fatal("recovery replaced colliding destination")
					}
					if !errors.Is(err, os.ErrExist) {
						t.Fatalf("unexpected recovery result: %v", err)
					}
				} else {
					if err == nil && samePlacement(p.Dir, p) {
						t.Fatal("clone replaced colliding destination")
					}
					if !errors.Is(err, ErrExists) {
						t.Fatalf("unexpected clone result: %v", err)
					}
				}
				if phase != "Existing" {
					if after, err := os.Stat(target); err != nil || !os.SameFile(collision, after) {
						t.Fatal("colliding directory replaced", err)
					}
					if !samePlacement(stage, p) || x.git(stage, "rev-parse", "HEAD") != x.git(x.bare, "rev-parse", "HEAD") {
						t.Fatal("journaled staging clone changed")
					}
				}
			})
		}
		t.Run("CloneUnicode", func(t *testing.T) {
			x := newCloneCollisionFixture(t, volume)
			preserved := clonePreservation(t, x)
			defer preserved()
			for _, handle := range []string{"caf\u00e9", "cafe\u0301"} {
				_, err := x.r.Maker.CloneRegistered(context.Background(), handle, "file://"+x.bare, func(string, core.Placement) error {
					t.Fatal("noncanonical Unicode handle reached journal")
					return nil
				})
				if err == nil || !strings.Contains(err.Error(), "requires handle and journal callback") {
					t.Fatalf("noncanonical Unicode handle not refused at boundary: %v", err)
				}
				if _, err := os.Stat(filepath.Join(x.root, cloneDir)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("refused Unicode handle created staging state", err)
				}
				preserved()
			}
		})
		t.Run("NumericPath", func(t *testing.T) {
			x := newCloneCollisionFixture(t, volume)
			preserved := clonePreservation(t, x)
			defer preserved()
			path, err := x.r.Maker.Clone(context.Background(), 123, "file://"+x.bare, nil)
			if err != nil || path != filepath.Join(x.root, Dir, "123") {
				t.Fatalf("numeric workspace path changed: %q: %v", path, err)
			}
			_, err = x.r.Maker.CloneRegistered(context.Background(), "123", "file://"+x.bare, func(string, core.Placement) error {
				t.Fatal("numeric workspace reached replacement journal")
				return nil
			})
			if !errors.Is(err, ErrExists) || x.git(path, "rev-parse", "HEAD") != x.git(x.bare, "rev-parse", "HEAD") {
				t.Fatal("numeric workspace replaced", err)
			}
		})
	})
}
