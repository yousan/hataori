//go:build linux || darwin

package workspace

import (
	"context"
	"os"
	"testing"
)

// A HEAD read while another directory took the workspace's path is not
// known; read twice in the same directory, it is, with the same Root.
func TestTurnHeadOfAWorkspaceReplacedDuringTheRead(t *testing.T) {
	f := newRepo(t)
	head := f.git(f.clone, "rev-parse", "HEAD")
	h := ObserveTurnHead(context.Background(), f.clone)
	if h.State != TurnHeadKnown || h.Head != head || h.Root == "" || h.Reason != "" {
		t.Fatalf("got %+v", h)
	}
	if again := ObserveTurnHead(context.Background(), f.clone); again != h {
		t.Fatalf("read again: %+v, first %+v", again, h)
	}

	old := progressHeadLookup
	t.Cleanup(func() { progressHeadLookup = old })
	progressHeadLookup = func(dir string) progressHeadPath {
		p := old(dir)
		// The workspace moves away once it is found, and another
		// directory takes its path.
		if err := os.Rename(dir, dir+".old"); err != nil {
			t.Error(err)
		}
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Error(err)
		}
		p.abs = dir + ".old"
		return p
	}
	if got := ObserveTurnHead(context.Background(), f.clone); got != (TurnHead{State: TurnHeadFailed, Reason: turnHeadReplaced}) {
		t.Errorf("got %+v", got)
	}
}
