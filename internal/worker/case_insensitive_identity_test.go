package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/workerproto"
)

// On Darwin every fixture lives on our disposable, case-insensitive HFS+
// image, not on the checkout or an operator's workspace. Linux still exercises
// the logical identity guards; it cannot supply the macOS collision proof.
func identityFilesystem(t *testing.T) bool {
	t.Helper()
	dir := t.TempDir()
	if runtime.GOOS == "darwin" {
		resolved, err := identityDirectory(dir)
		if err != nil {
			t.Fatal(err)
		}
		image := filepath.Join(resolved, "identity.sparseimage")
		mount := filepath.Join(resolved, "volume")
		if err := os.Mkdir(mount, 0700); err != nil {
			t.Fatal(err)
		}
		run := func(args ...string) string {
			t.Helper()
			out, err := exec.Command("/usr/bin/hdiutil", args...).CombinedOutput()
			if err != nil {
				t.Fatalf("hdiutil %s: %v: %s", args[0], err, out)
			}
			return string(out)
		}
		run("create", "-size", "64m", "-type", "SPARSE", "-fs", "HFS+", "-volname", "identity-fixture", image)
		// The raw attach output names the devices this fixture owns, so a later
		// detach error's diskN can be tied to this attach.
		t.Logf("hdiutil attach:\n%s", run("attach", "-nobrowse", "-owners", "on", "-mountpoint", mount, image))
		volume := identityVolume{mount: mount, image: image}
		// Registered before fixture creation, so their open roots close first.
		t.Cleanup(func() {
			detachCtx, infoCtx, cancel := identityCleanupContexts(context.Background())
			defer cancel()
			hdiutil := func(ctx context.Context, args ...string) identityDetachResult {
				cmd := exec.CommandContext(ctx, "/usr/bin/hdiutil", args...)
				cmd.WaitDelay = time.Second
				out, err := cmd.CombinedOutput()
				code := -1
				if cmd.ProcessState != nil {
					code = cmd.ProcessState.ExitCode()
				}
				return identityDetachResult{code, string(out), err}
			}
			detach := func(ctx context.Context) identityDetachResult { return hdiutil(ctx, "detach", mount) }
			info := func(ctx context.Context) (string, error) {
				result := hdiutil(ctx, "info")
				return result.output, result.err
			}
			// Open files on the fixture's own volume, as this user can see them.
			// The output is capped while it is read, not after.
			holders := func(ctx context.Context) (string, error) {
				out := &identityCappedOutput{limit: identityHolderLimit}
				cmd := exec.CommandContext(ctx, "/usr/sbin/lsof", "-n", "-P", "+f", "--", mount)
				cmd.Stdout, cmd.Stderr = out, out
				cmd.WaitDelay = identityHolderWaitDelay
				err := cmd.Run()
				return out.String(), err
			}
			if err := detachIdentityFilesystem(detachCtx, infoCtx, volume, detach, info, holders, os.Stat, waitIdentityDetach, t.Logf); err != nil {
				t.Fatal(err)
			}
		})
		// The mounted root's identity names the volume this fixture attached.
		// Cleanup is already registered, so a failure here still detaches.
		root, err := os.Stat(mount)
		if err != nil {
			t.Fatal(err)
		}
		parent, err := os.Stat(resolved)
		if err != nil {
			t.Fatal(err)
		}
		var ok, parentOK bool
		var parentDevice uint64
		volume.device, volume.inode, ok = fileIdentity(root)
		parentDevice, _, parentOK = fileIdentity(parent)
		if !ok || !parentOK || volume.device == parentDevice {
			t.Fatal("attached volume is not mounted at the fixture's mount path")
		}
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
		aliases := err == nil && os.SameFile(a, b)
		if i == 0 {
			caseAliases = aliases
		}
		t.Logf("filesystem capability %q / %q: aliases=%t", pair[0], pair[1], aliases)
		if runtime.GOOS == "darwin" && !aliases {
			t.Fatal("required case/Unicode-insensitive filesystem capability missing")
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
	}
	return caseAliases
}

// Keep this fixture independent of workspace's disposable image cleanup.
type identityDetachResult struct {
	exitCode int
	output   string
	err      error
}

// hdiutil info reports canonical absolute image paths, even when TMPDIR is
// relative or passes through a symlink.
func identityDirectory(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		// Keep symlink/.. semantics, including a logical PWD: Abs and Join
		// would clean away .. before the symlink is resolved.
		dir = cwd + string(filepath.Separator) + dir
	}
	return filepath.EvalSymlinks(dir)
}

// Keep the 55-second limit, which leaves WaitDelay room before one minute, and
// reserve its last five seconds to record image state after a detach deadline.
func identityCleanupContexts(parent context.Context) (context.Context, context.Context, context.CancelFunc) {
	infoCtx, cancelInfo := context.WithTimeout(parent, 55*time.Second)
	deadline, _ := infoCtx.Deadline()
	detachCtx, cancelDetach := context.WithDeadline(infoCtx, deadline.Add(-5*time.Second))
	return detachCtx, infoCtx, func() {
		cancelDetach()
		cancelInfo()
	}
}

// The fixture's own volume: its paths and, once attached, the identity of the
// mounted root. Zero device and inode mean the identity was not recorded.
type identityVolume struct {
	mount, image  string
	device, inode uint64
}

// Cleanup states. Only these words name the image's state in the evidence:
// an error message or a green rerun never stands in for one.
const (
	identityOwnedAttached    = "owned image attached"
	identityVerifiedDetached = "verified detached"
	identityStateUnknown     = "unknown"
)

// Before a retry a holder listing gets no more than the backoff it runs in, so
// the next attempt starts no later than without it. After the last attempt it
// runs once the state is recorded, for at most five seconds inside the detach
// deadline. Its raw output is capped while it is read.
const (
	identityHolderTimeout   = 5 * time.Second
	identityHolderWaitDelay = 100 * time.Millisecond
	identityHolderLimit     = 16 << 10
)

// The decision takes its commands and observations as arguments, so Linux
// also exercises the macOS cleanup policy.
func detachIdentityFilesystem(ctx, infoCtx context.Context, volume identityVolume,
	detach func(context.Context) identityDetachResult, info, holders func(context.Context) (string, error),
	stat func(string) (os.FileInfo, error), wait func(context.Context, time.Duration) error, logf func(string, ...any),
) error {
	mount, image := volume.mount, volume.image
	start := time.Now()
	var attempts []string
	busy, tried, lastBusy := false, 0, 0
	for attempt := 1; attempt <= 5; attempt++ {
		if ctx.Err() != nil {
			break
		}
		tried = attempt
		attempts = append(attempts, fmt.Sprintf("attempt %d started at +%s; detach deadline: %s",
			attempt, time.Since(start).Round(time.Millisecond), identityRemaining(ctx)))
		result := detach(ctx)
		attempts = append(attempts, fmt.Sprintf("attempt %d: exit %d: %v: %s", attempt, result.exitCode, result.err, result.output))
		if result.err == nil && ctx.Err() == nil {
			// A busy attempt is evidence even when a later attempt detached.
			if busy {
				logf("hdiutil detach: detached by hdiutil after a busy attempt:\n%s", strings.Join(attempts, "\n"))
			}
			return nil
		}
		if result.exitCode != 16 {
			break
		}
		// Who held the volume when hdiutil reported it busy. Before a retry the
		// listing runs inside the backoff, which waits only for what is left;
		// after the last attempt it waits until the image state has been read.
		if attempt == 5 || ctx.Err() != nil {
			lastBusy = attempt
			break
		}
		delay := time.Second << (attempt - 1)
		listed := time.Now()
		attempts = append(attempts, identityHolders(ctx, holders, attempt, min(identityHolderTimeout, delay-identityHolderWaitDelay)))
		busy = true
		if err := wait(ctx, max(0, delay-time.Since(listed))); err != nil {
			break
		}
	}
	// Every failure records the raw image state, busy or not.
	state, infoErr := info(infoCtx)
	var unmounted bool
	var mountErr error
	// A failure counts as a finished cleanup only after a busy attempt, when a
	// later attempt failed and both the mount and the image are verified gone.
	if busy && tried > 1 {
		unmounted, mountErr = identityMountAbsent(mount, stat)
		if unmounted && mountErr == nil && infoErr == nil && !strings.Contains(state, image) {
			// The mount path no longer holds the volume, so a listing there now
			// would describe something else: record why there is none.
			if lastBusy != 0 {
				attempts = append(attempts, fmt.Sprintf("holders after attempt %d: not listed: the volume was verified detached first", lastBusy))
			}
			logf("hdiutil detach: volume was verified detached (state: %s):\n%s\nhdiutil info:\n%s",
				identityVerifiedDetached, strings.Join(attempts, "\n"), state)
			return nil
		}
	}
	// Still attached only when the mount path holds the very root this fixture
	// mounted; the info listing stays raw evidence and is not parsed.
	cleanup := identityStateUnknown
	owned, ownedErr := identityOwnedMounted(volume, stat)
	if owned && ownedErr == nil {
		cleanup = identityOwnedAttached
	}
	if lastBusy != 0 {
		attempts = append(attempts, identityHolders(ctx, holders, lastBusy, identityHolderTimeout))
	}
	return fmt.Errorf("hdiutil detach failed (state: %s; timeout: %v; not mounted: %t; mount check: %v; owned volume mounted: %t; owned check: %v):\n%s\nhdiutil info (error: %v):\n%s",
		cleanup, ctx.Err(), unmounted, mountErr, owned, ownedErr, strings.Join(attempts, "\n"), infoErr, state)
}

func identityRemaining(ctx context.Context) string {
	deadline, ok := ctx.Deadline()
	if !ok {
		return "none"
	}
	return "in " + time.Until(deadline).Round(time.Millisecond).String()
}

// A listing that failed, timed out or found nothing records only that; it is
// never evidence that nothing held the volume.
func identityHolders(ctx context.Context, holders func(context.Context) (string, error), attempt int, limit time.Duration) string {
	holderCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	out, err := holders(holderCtx)
	return fmt.Sprintf("holders after attempt %d (open files on the mount as this user sees them; error: %v):\n%s", attempt, err, out)
}

// identityCappedOutput keeps the first limit bytes and drains the rest, so a
// command's output stays bounded while it is still being read.
type identityCappedOutput struct {
	limit     int
	data      []byte
	truncated bool
}

func (o *identityCappedOutput) Write(p []byte) (int, error) {
	room := max(0, o.limit-len(o.data))
	if len(p) > room {
		o.truncated = true
	}
	o.data = append(o.data, p[:min(room, len(p))]...)
	return len(p), nil
}

func (o *identityCappedOutput) String() string {
	if o.truncated {
		return string(o.data) + "\n[holder listing truncated]"
	}
	return string(o.data)
}

// The mount path still holds this fixture's volume when its root has the
// device and inode recorded right after attach, on a device other than its
// parent's. Any error or unrecorded identity leaves it unknown.
func identityOwnedMounted(volume identityVolume, stat func(string) (os.FileInfo, error)) (bool, error) {
	if volume.device == 0 && volume.inode == 0 {
		return false, errors.New("attached volume identity not recorded")
	}
	mounted, err := stat(volume.mount)
	if err != nil {
		return false, err
	}
	parent, err := stat(filepath.Dir(volume.mount))
	if err != nil {
		return false, err
	}
	device, inode, ok := fileIdentity(mounted)
	parentDevice, _, parentOK := fileIdentity(parent)
	if !ok || !parentOK {
		return false, errors.New("filesystem device identity unavailable")
	}
	return device == volume.device && inode == volume.inode && device != parentDevice, nil
}

// The mount path is no longer a mount point when it does not exist or has its
// parent directory's device. Any other error leaves it unknown.
func identityMountAbsent(mount string, stat func(string) (os.FileInfo, error)) (bool, error) {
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
	device, _, ok := fileIdentity(mounted)
	parentDevice, _, parentOK := fileIdentity(parent)
	if !ok || !parentOK {
		return false, errors.New("filesystem device identity unavailable")
	}
	return device == parentDevice, nil
}

func waitIdentityDetach(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Keep an actual numeric workspace with an unpushed commit and an untracked
// file alongside the worker fixtures. Compare identity as well as contents.
func identityPreservation(t *testing.T, f *workspaceFixture) func() {
	t.Helper()
	dir := filepath.Join(f.root, "workspaces", "240")
	f.git(f.root, "clone", "-q", f.repository, dir)
	tracked := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(tracked, []byte("unpushed fixture work\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f.git(dir, "commit", "-qam", "fixture work retained locally")
	untracked := filepath.Join(dir, "untracked.txt")
	sentinel := filepath.Join(f.root, "unrelated-sentinel")
	for _, path := range []string{untracked, sentinel} {
		if err := os.WriteFile(path, []byte("must survive\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	head, status := f.git(dir, "rev-parse", "HEAD"), f.git(dir, "status", "--porcelain=v1")
	if f.git(dir, "rev-list", "--count", "origin/main..HEAD") != "1\n" || !strings.Contains(status, "?? untracked.txt") {
		t.Fatal("fixture lacks unpushed/untracked work")
	}
	paths := []string{dir, tracked, untracked, sentinel, filepath.Join(f.root, registrationFile)}
	infos := make([]os.FileInfo, len(paths))
	contents := make([][]byte, len(paths))
	for i, path := range paths {
		var err error
		infos[i], err = os.Lstat(path)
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
	device, inode, ok := directoryIdentity(infos[0])
	if !ok {
		t.Fatal("numeric fixture identity unknown")
	}
	return func() {
		t := f.t
		t.Helper()
		for i, path := range paths {
			info, err := os.Lstat(path)
			if err != nil || !os.SameFile(infos[i], info) {
				t.Fatalf("protected fixture identity changed: %s: %v", filepath.Base(path), err)
			}
			if !info.IsDir() {
				data, err := os.ReadFile(path)
				if err != nil || string(data) != string(contents[i]) {
					t.Fatalf("protected fixture contents changed: %s: %v", filepath.Base(path), err)
				}
			}
		}
		if f.git(dir, "rev-parse", "HEAD") != head || f.git(dir, "status", "--porcelain=v1") != status {
			t.Fatal("numeric workspace or untracked/unpushed work changed")
		}
		for _, w := range f.r.state.Workspaces {
			if w.Handle == "240" || w.Device == device && w.Inode == inode {
				t.Fatal("unregistered numeric workspace acquired worker authority")
			}
		}
	}
}

func TestWorkerCaseInsensitiveIdentity(t *testing.T) {
	collisions := identityFilesystem(t)
	// testing.T caches its temporary parent. Use a fresh T after setting the
	// volume, so fixtures cannot reuse the parent's pre-mount temp directory.
	t.Run("OnVolume", func(t *testing.T) { workerIdentityCases(t, collisions) })
}

func workerIdentityCases(t *testing.T, collisions bool) {
	f := newWorkspaceFixture(t)
	volume, err := filepath.EvalSymlinks(os.Getenv("TMPDIR"))
	if err != nil {
		t.Fatal(err)
	}
	volumeInfo, err := os.Stat(volume)
	if err != nil {
		t.Fatal(err)
	}
	volumeDevice, _, ok := fileIdentity(volumeInfo)
	if !ok {
		t.Fatal("test volume device unknown")
	}
	for _, path := range []string{f.root, f.seed, f.repository} {
		physical, err := filepath.EvalSymlinks(path)
		if err != nil || !inside(physical, volume) {
			t.Fatal("identity fixture escaped the test volume", err)
		}
		info, err := os.Stat(physical)
		if err != nil {
			t.Fatal(err)
		}
		device, _, ok := fileIdentity(info)
		if !ok || device != volumeDevice {
			t.Fatal("identity fixture is on another filesystem")
		}
	}
	t.Log("resident, workspace and Git fixtures verified on the capability-probed volume")
	protected := identityPreservation(t, f)
	run := func(name string, test func(*testing.T)) {
		t.Run(name, func(t *testing.T) {
			previous := f.t
			f.t = t
			defer func() { f.t = previous }()
			test(t)
		})
	}

	run("Machine", func(t *testing.T) {
		// Configured machine keys have the stricter lowercase registry contract.
		for _, key := range []string{"build", "Build", "caf\u00e9", "cafe\u0301"} {
			data := testJSON(t, map[string]any{"owner": "fixture", "trigger": "!go", "idle": "1m", "machines": []map[string]string{{"key": key, "ssh": "offline-fixture", "root": "/fixture"}}})
			_, err := instance.ParseConfig(data)
			if (err == nil) != (key == "build") {
				t.Fatalf("machine canonical-key contract for %q: %v", key, err)
			}
			if err != nil && !strings.Contains(err.Error(), "machines[0].key") {
				t.Fatalf("machine rejected for an unrelated reason: %v", err)
			}
			protected()
		}
		for _, main := range []string{"MAIN-TEST", "caf\u00e9", "cafe\u0301"} {
			if _, err := Initialize(f.root, main); !errors.Is(err, ErrBinding) {
				t.Fatalf("machine root rebound to %q", main)
			}
			protected()
		}
		for _, field := range []string{"main", "worker"} {
			binding := f.binding
			if field == "main" {
				binding.Main = strings.ToUpper(binding.Main)
			} else {
				// Valid opaque spelling, but never another installation's identity.
				binding.Worker = "Other-Worker"
			}
			if r, err := Open(f.root, binding, f.options); !errors.Is(err, ErrBinding) {
				if r != nil {
					r.Close()
				}
				t.Fatalf("foreign installation binding not refused as binding: %v", err)
			}
			protected()
		}
		for _, pair := range [][2]string{{"Worker", "worker"}, {"caf\u00e9", "cafe\u0301"}} {
			parent := t.TempDir()
			path := filepath.Join(parent, pair[0])
			binding, err := Initialize(path, "main-original")
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			other, err := Initialize(filepath.Join(parent, pair[1]), "main-other")
			if collisions && !errors.Is(err, ErrBinding) || !collisions && (err != nil || other == binding) {
				t.Fatalf("root alias replaced/adopted another installation: %v", err)
			}
			after, err := os.Stat(path)
			if err != nil || !os.SameFile(before, after) {
				t.Fatal("machine root replaced", err)
			}
			if got, err := Initialize(path, "main-original"); err != nil || got != binding {
				t.Fatal("original registration changed", err)
			}
			protected()
		}
	})

	run("Session", func(t *testing.T) {
		// Opaque ASCII case is significant; the hashed physical paths stay
		// distinct even when the filesystem would fold the original spelling.
		first := workerproto.Target{Thread: 81, Session: "Case", Run: "Run"}
		second := workerproto.Target{Thread: 82, Session: "case", Run: "run"}
		for _, alias := range []workerproto.Target{
			{Thread: first.Thread, Session: "case", Run: first.Run},
			{Thread: first.Thread, Session: first.Session, Run: "run"},
		} {
			firstPath, aliasPath := f.r.runDir(first), f.r.runDir(alias)
			if strings.IndexFunc(firstPath+aliasPath, func(c rune) bool { return c > 127 }) >= 0 {
				t.Fatal("physical session keys must stay ASCII")
			}
			if strings.EqualFold(firstPath, aliasPath) {
				t.Fatal("case-distinct targets of the same thread share a physical key")
			}
			if workerproto.CheckTarget(first, alias) == nil {
				t.Fatal("case alias acquired authority over another target")
			}
			protected()
		}
		for _, target := range []workerproto.Target{first, second} {
			if rec := f.receipt(f.request("prepare", "case-prepare", &target, workerproto.Prepare{Policy: []string{}})); rec.State != "complete" {
				t.Fatal(rec)
			}
			protected()
		}
		a, err := f.r.root.Stat(f.r.runDir(first))
		if err != nil {
			t.Fatal(err)
		}
		b, err := f.r.root.Stat(f.r.runDir(second))
		if err != nil || os.SameFile(a, b) || f.r.checkMarker(f.r.state.Runs[targetKey(first)]) != nil || f.r.checkMarker(f.r.state.Runs[targetKey(second)]) != nil {
			t.Fatal("case-distinct session records or directories mixed", err)
		}
		for _, name := range []string{"caf\u00e9", "cafe\u0301"} {
			target := workerproto.Target{Thread: 83, Session: name, Run: "run"}
			m := f.request("prepare", "unicode-prepare", &target, workerproto.Prepare{Policy: []string{}})
			// The fixture's normal reply decoder also rejects this invalid target.
			refused(t, f.r.Dispatch(context.Background(), f.connection, testFrame(t, m)), "wrong_target")
			protected()
		}
		// Transfer must not case-fold a handle into authority over a workspace.
		handle := f.clone()
		// Keep the existing inode but choose deterministic case-bearing fixture
		// spelling; random generated handles could contain only digits.
		w := f.r.state.Workspaces[workspaceKey(f.target, handle)]
		if err := f.r.root.Rename(filepath.Join("workspaces", handle), "workspaces/workspace-case"); err != nil {
			t.Fatal(err)
		}
		delete(f.r.state.Workspaces, workspaceKey(f.target, handle))
		handle = "workspace-case"
		w.Handle = handle
		f.r.state.Workspaces[workspaceKey(f.target, handle)] = w
		if err := f.r.save(); err != nil {
			t.Fatal(err)
		}
		if _, err := f.r.ownedWorkspace(f.target, handle); err != nil {
			t.Fatal(err)
		}
		if _, err := f.r.ownedWorkspace(f.target, strings.ToUpper(handle)); err == nil {
			t.Fatal("case alias acquired workspace authority")
		}
		protected()
	})

	fileHandleRan := false
	run("FileHandle", func(t *testing.T) {
		fileHandleRan = true
		original := []byte("original session attachment")
		m := f.request("upload", "case-file", &f.target, workerproto.Upload{Handle: "Case", Digest: fileDigest(original), Size: uint64(len(original)), Data: original, Final: true})
		if rec := f.receipt(m); rec.State != "complete" {
			t.Fatal(rec)
		}
		path := filepath.Join(f.root, f.r.filePath(f.target, "Case"))
		before, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"case", "caf\u00e9", "cafe\u0301"} {
			data := []byte("different incoming bytes")
			m := f.request("upload", "alias-upload", &f.target, workerproto.Upload{Handle: name, Digest: fileDigest(data), Size: uint64(len(data)), Data: data, Final: true})
			reply := f.call(m)
			if name != "case" {
				refused(t, reply, "invalid_message")
			} else if collisions {
				if f.r.state.Files[workspaceKey(f.target, "case")] != nil {
					t.Fatal("refused alias acquired a file record")
				}
				refused(t, reply, "unavailable")
			} else {
				var rec workerproto.Receipt
				if reply.Kind != "reply" || json.Unmarshal(reply.Body, &rec) != nil || rec.State != "complete" {
					t.Fatalf("case collision did not refuse/remain distinct: %s", reply.Body)
				}
			}
			after, err := os.Stat(path)
			if err != nil || !os.SameFile(before, after) {
				t.Fatal("original file identity replaced", err)
			}
			got, err := os.ReadFile(path)
			if err != nil || string(got) != string(original) {
				t.Fatal("original file overwritten", err)
			}
			protected()
		}
	})

	run("Source", func(t *testing.T) {
		// Empty fixture files supply no invented service/agent payload to parse.
		path := filepath.Join(f.r.hostDir(f.target), host.EventsFile)
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		source, refusal := f.r.followSource(f.target, "events")
		if refusal != nil {
			t.Fatal(refusal)
		}
		// Choose a deterministic case-bearing opaque handle for the fixture.
		record := f.r.state.Sources[targetKey(f.target)+"-events"]
		oldHistory := f.r.historyPath(record)
		source.Handle = "source-case"
		record.Source = source
		if err := f.r.root.Rename(oldHistory, f.r.historyPath(record)); err != nil {
			t.Fatal(err)
		}
		if err := f.r.save(); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"Events", "caf\u00e9", "cafe\u0301"} {
			if _, refusal := f.r.followSource(f.target, name); refusal == nil {
				t.Fatalf("unreported source %q accepted", name)
			}
			protected()
		}
		for _, handle := range []string{strings.ToUpper(source.Handle), "caf\u00e9", "cafe\u0301"} {
			alias := source
			alias.Handle = handle
			if alias == source {
				t.Fatal("fixture source needs a case-distinct alias")
			}
			if _, refusal := f.r.readSource(f.target, workerproto.Read{Source: alias, Order: 1, Limit: 1}); refusal == nil {
				t.Fatal("source alias acquired read authority")
			}
			protected()
		}
		if got, refusal := f.r.readSource(f.target, workerproto.Read{Source: source, Order: 1, Limit: 1}); refusal != nil || got.State != "empty" {
			t.Fatal("original source stopped working", got, refusal)
		}
		if len(f.r.state.Sources) != 1 {
			t.Fatal("source aliases changed journal records")
		}
		protected()
	})
	// Persisted identity checks remain valid after closing the resident.
	f.restart()
	// An exclusive-create collision retains an unknown receipt, never adopts
	// the existing file or silently replays the upload after restart.
	if collisions && fileHandleRan {
		rec := f.r.state.Receipts[receiptKey(f.target, "upload", "alias-upload")]
		if rec == nil || rec.Receipt.State != "unknown" || rec.Receipt.Result != nil || f.r.state.Files[workspaceKey(f.target, "case")] != nil {
			t.Fatal("collision recovery adopted or replayed an existing file")
		}
	} else if !f.r.ready {
		t.Fatal("identity checks prevented restart reconciliation")
	}
	protected()
}
