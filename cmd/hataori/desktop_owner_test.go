package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/desktopstate"
)

func desktopOwnerFixture(t *testing.T) (string, *desktopstate.State, func()) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := desktopstate.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	closeState := sync.OnceFunc(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(closeState)
	return root, s, closeState
}

func TestDesktopLocalOwnerRetainsOwnershipOnRecovery(t *testing.T) {
	t.Parallel()
	root, s, closeState := desktopOwnerFixture(t)
	ctx := context.Background()
	key := desktopstate.NewLocalKey()
	request := desktopDraft{Key: key, Text: "Synthetic local request"}
	if err := s.PutLocalRecord(ctx, "request:"+key, request, false); err != nil {
		t.Fatal(err)
	}
	want := control.LinkRef{Client: desktopLocalClient, Channel: desktopLocalScope, Thread: key}
	check := func(owner desktopLocalOwner) {
		t.Helper()
		got, made, err := owner.NewThread(ctx, desktopLocalScope, key, "Ignored title")
		if err != nil || !made || got != want {
			t.Fatalf("saved local ownership: link=%+v made=%v err=%v", got, made, err)
		}
		var retained desktopDraft
		if err := owner.state.LocalRecord(ctx, "request:"+key, &retained); err != nil || retained != request {
			t.Fatalf("saved request changed: %+v, %v", retained, err)
		}
	}
	check(desktopLocalOwner{state: s})
	check(desktopLocalOwner{state: s})
	// Reopening after closing the old state recovers the durable local identity.
	closeState()
	reopened, err := desktopstate.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	check(desktopLocalOwner{state: reopened})
}

func TestDesktopLocalOwnerRefusesUnknownOwnership(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"wrong scope", "empty key", "noncanonical key", "unknown request", "draft only", "mismatched receipt", "invalid record", "cancelled read", "closed state"} {
		t.Run(name, func(t *testing.T) {
			_, s, closeState := desktopOwnerFixture(t)
			ctx := context.Background()
			key := desktopstate.NewLocalKey()
			scope := desktopLocalScope
			request := desktopDraft{Key: key, Text: "Synthetic private request"}
			if name != "unknown request" && name != "draft only" {
				if err := s.PutLocalRecord(ctx, "request:"+key, request, false); err != nil {
					t.Fatal(err)
				}
			}
			switch name {
			case "wrong scope":
				scope = "synthetic.external"
			case "empty key":
				key = ""
			case "noncanonical key":
				key = strings.Repeat("A", 32)
			case "draft only":
				if err := s.PutLocalRecord(ctx, "draft", request, false); err != nil {
					t.Fatal(err)
				}
			case "mismatched receipt":
				request.Key = desktopstate.NewLocalKey()
				if err := s.PutLocalRecord(ctx, "request:"+key, request, true); err != nil {
					t.Fatal(err)
				}
			case "invalid record":
				if err := s.PutLocalRecord(ctx, "request:"+key, "not a request object", true); err != nil {
					t.Fatal(err)
				}
			case "cancelled read":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			case "closed state":
				closeState()
			}
			got, made, err := (desktopLocalOwner{state: s}).NewThread(ctx, scope, key, "Ignored title")
			if err == nil || made || got != (control.LinkRef{}) {
				t.Fatalf("unknown ownership accepted: link=%+v made=%v err=%v", got, made, err)
			}
		})
	}
}
