package worker

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/workerproto"
	"github.com/yousan/hataori/internal/workspace"
)

// The injected copier takes the reflink route on any file system.
func byteCopyForReflink(copies *atomic.Int64) func(string, string, os.FileMode) error {
	return func(dst, src string, mode os.FileMode) error {
		copies.Add(1)
		data, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode.Perm())
		if err != nil {
			return err
		}
		_, err = f.Write(data)
		if err == nil {
			err = f.Chmod(mode.Perm())
		}
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		return err
	}
}

// waitFor is eventually with room for removal proofs, which fetch.
func waitFor(t *testing.T, what string, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestWorkerRetiresObsoleteCheckoutBases(t *testing.T) {
	f := newWorkspaceFixture(t)
	// The pass reads the clock while the test moves it.
	var offset atomic.Int64
	start := *f.now
	var copies atomic.Int64
	f.r.Close()
	// Checkout bases need git to name its attribute files, which takes a home.
	f.env = append(f.env, "HOME="+t.TempDir())
	f.options.Now = func() time.Time { return start.Add(time.Duration(offset.Load())) }
	f.options.maker = func(m workspace.Maker) workspace.Maker { return m.ForceReflink(byteCopyForReflink(&copies)) }
	f.open()

	bases := filepath.Join(f.root, "state", "workspace-bases")
	baseNames := func() (current, retiring []string) {
		entries, err := os.ReadDir(bases)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "retiring-") {
				retiring = append(retiring, e.Name())
			} else {
				current = append(current, e.Name())
			}
		}
		return current, retiring
	}
	trashed := func() (n int) {
		entries, _ := os.ReadDir(filepath.Join(f.root, workspace.TrashDir))
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), "worker-") {
				n++
			}
		}
		return n
	}
	advance := func(content string) string {
		os.WriteFile(filepath.Join(f.seed, "file.txt"), []byte(content), 0o600)
		f.git(f.seed, "commit", "-qam", "advance")
		f.git(f.seed, "push", "-q", f.repository, "main")
		return strings.TrimSpace(f.git(f.seed, "rev-parse", "HEAD"))
	}
	// clone makes a workspace for a new run of its own thread.
	clone := func(thread uint64) (workerproto.Target, string, string, string) {
		t.Helper()
		target := workerproto.Target{Thread: thread, Session: "session-base", Run: "run-base"}
		if rec := f.receipt(f.request("prepare", "prepare-base", &target, workerproto.Prepare{Policy: []string{}})); rec.State != "complete" {
			t.Fatal(rec)
		}
		rec := f.receipt(f.request("clone", "clone-base", &target, workerproto.Clone{Repository: "repository-fixture"}))
		if rec.State != "complete" || rec.Result == nil {
			t.Fatal(rec)
		}
		dir, err := f.r.ownedWorkspace(target, rec.Result.Workspace)
		if err != nil {
			t.Fatal(err)
		}
		return target, rec.Result.Workspace, dir, strings.TrimSpace(f.git(dir, "rev-parse", "HEAD"))
	}

	// Three successive upstream HEADs: one base each, the most a mirror gets.
	heads := map[string]string{}
	var firstTarget workerproto.Target
	var firstHandle string
	for i := range 3 {
		if i > 0 {
			advance("head " + string(rune('a'+i)) + "\n")
		}
		target, handle, dir, head := clone(uint64(20 + i))
		heads[dir] = head
		if i == 0 {
			firstTarget, firstHandle = target, handle
		}
	}
	if current, _ := baseNames(); len(current) != 3 {
		t.Fatalf("want a base per HEAD before retirement: %v", current)
	}
	newest := strings.TrimSpace(f.git(f.seed, "rev-parse", "HEAD"))

	// A zero retention never purges, so no base is retired at all.
	f.r.workspaceConfig.RetentionSeconds = 0
	if _, ok := f.r.baseRetirementInterval(); ok {
		t.Fatal("a zero retention still runs the base retirement pass")
	}
	f.r.workspaceConfig.RetentionSeconds = 60
	// A resident that is not ready leaves its root alone, as its requests do.
	f.r.mu.Lock()
	f.r.ready = false
	f.r.mu.Unlock()
	if !f.r.retireBases(context.Background()) {
		t.Fatal("pass ended on an open resident")
	}
	if current, retiring := baseNames(); len(current) != 3 || len(retiring) != 0 || trashed() != 0 {
		t.Fatalf("an unready resident retired bases: %v %v", current, retiring)
	}
	f.r.mu.Lock()
	f.r.ready = true
	f.r.mu.Unlock()

	baseRetirementEvery = 20 * time.Millisecond
	t.Cleanup(func() { baseRetirementEvery = 0 })
	if _, err := f.r.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.r.Serve(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	waitFor(t, "obsolete bases retired into trash", func() bool {
		current, retiring := baseNames()
		return len(current) == 1 && len(retiring) == 0 && trashed() == 2
	})
	current, _ := baseNames()
	if got := strings.TrimSpace(f.git(filepath.Join(bases, current[0]), "rev-parse", "HEAD")); got != newest {
		t.Fatalf("kept base %s, want the newest HEAD %s", got, newest)
	}
	// Workspaces are never touched by the retirement.
	for dir, head := range heads {
		if got := strings.TrimSpace(f.git(dir, "rev-parse", "HEAD")); got != head {
			t.Fatalf("workspace %s changed: %s, want %s", dir, got, head)
		}
		f.git(dir, "fsck", "--full")
	}

	// A fourth HEAD builds a new base again and is checked out from it.
	fourth := advance("head d\n")
	copies.Store(0)
	_, _, dir, head := clone(30)
	if head != fourth || copies.Load() == 0 {
		t.Fatalf("fourth HEAD did not use a new base: head %s, copies %d", head, copies.Load())
	}
	// Wait until retirement can no longer move a listed base before reading it.
	waitFor(t, "third base retired", func() bool {
		current, retiring := baseNames()
		return len(current) == 1 && len(retiring) == 0 && trashed() == 3
	})
	found := false
	current, _ = baseNames()
	for _, name := range current {
		if strings.TrimSpace(f.git(filepath.Join(bases, name), "rev-parse", "HEAD")) == fourth {
			found = true
		}
	}
	if !found {
		t.Fatalf("no base for the fourth HEAD: %v", current)
	}
	f.git(dir, "fsck", "--full")

	// Retired bases leave trash only after the retention.
	// A registered workspace's trash leaves only through the main's purge.
	removed := f.receipt(f.request("remove", "remove-base", &firstTarget, workerproto.Workspace{Workspace: firstHandle}))
	if removed.State != "complete" || removed.Result == nil {
		t.Fatal(removed)
	}
	offset.Store(int64(2 * time.Minute))
	waitFor(t, "retired bases purged after retention", func() bool { return trashed() == 0 })
	if _, err := os.Stat(filepath.Join(f.r.trashPath(removed.Result.Trash), "file.txt")); err != nil {
		t.Fatal("the base purge reached a registered workspace's trash:", err)
	}
	if current, retiring := baseNames(); len(current) != 1 || len(retiring) != 0 {
		t.Fatalf("only the newest base stays: %v %v", current, retiring)
	}
}
