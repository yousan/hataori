package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Two removals in one instance at the same time both succeed, and their
// process checks do not overlap: another check's lsof would find the
// short-lived files that this process opens during one gone.
func TestConcurrentRemovalsInOneInstanceBothSucceed(t *testing.T) {
	x := newRemoval(t)
	other := filepath.Join(x.root, Dir, "c", "s", "other")
	x.git(x.tmp, "clone", "-q", x.bare, other)

	var mu sync.Mutex
	entered, inside, most := 0, 0, 0
	both := make(chan struct{})
	x.r.inProcessCheck = func() {
		mu.Lock()
		entered++
		inside++
		most = max(most, inside)
		if entered == 2 {
			close(both)
		}
		mu.Unlock()
		// Give the other removal time to reach its process check as well.
		select {
		case <-both:
		case <-time.After(2 * time.Second):
		}
		mu.Lock()
		inside--
		mu.Unlock()
	}

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, dir := range []string{x.clone, other} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = x.r.Remove(context.Background(), dir)
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("removal %d: %v", i, err)
		}
	}
	if entered != 2 {
		t.Fatalf("%d process checks ran, want 2", entered)
	}
	if most != 1 {
		t.Fatalf("%d process checks ran at the same time, want 1", most)
	}
	for _, dir := range []string{x.clone, other} {
		if _, err := os.Lstat(dir); err == nil {
			t.Errorf("%s is still there", dir)
		}
	}
}

// A removal refused in its process check lets the next one run its own.
func TestRefusedProcessCheckReleasesTheInstanceLock(t *testing.T) {
	x := newRemoval(t)
	cmd := exec.Command("sleep", "60")
	cmd.Dir = x.clone
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	_, err := x.r.Remove(context.Background(), x.clone)
	wantRefusal(t, err, InUse, "")
	wantRefusal(t, x.check(), InUse, "")
	cmd.Process.Kill()
	cmd.Wait()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := x.r.Remove(ctx, x.clone); err != nil {
		t.Fatal(err)
	}
}
