package main

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/supervisor"
	"github.com/yousan/hataori/internal/wire"
)

// resumeSupervisorForTokenCheck establishes a live launch before a test
// checks that closing another thread leaves this session's token alone.
// A token file survives sleep; its binding need not survive a restart
// while asleep. A person's input takes the ordinary confined resume path.
func resumeSupervisorForTokenCheck(t *testing.T, owner *wire.Client, id control.ThreadID) {
	t.Helper()
	if got := sendAndRead(t, owner, id, "own-token-check", "reply own token ready"); got != "own token ready" {
		t.Fatalf("the supervisor's resumed turn: %q", got)
	}
}

// Stop at the waker's stored boundary: toSleep has committed, but Send
// has not resumed the session. Hold the replay before Send after restart
// so that scheduling and the idle timeout cannot decide the assertion.
func TestSupervisorTokenAfterSleepRestart(t *testing.T) {
	wt := newWakeTest(t)
	stored := make(chan struct{})
	var storedOnce sync.Once
	hook := func(step string) error {
		if step == "stored" {
			storedOnce.Do(func() { close(stored) })
			return errors.New("stop after sleep, before resume")
		}
		return nil
	}
	wt.hook.Store(&hook)
	stop, owner, sv := wt.start(t)
	t.Cleanup(func() { owner.Close(); stop() })
	token := tokenOf(t, wt.r.root, sv.ID)
	ctx := context.Background()
	other, _ := wt.worker(t, owner, "c2", "other-scope", "reply elsewhere")
	_, pos := wt.worker(t, owner, "c1", "wake", "reply wake the supervisor")
	wt.read(t, pos)
	wt.quiet(t)
	eventually(t, "the wake stored after sleep", 10*time.Second, func() bool {
		select {
		case <-stored:
			return true
		default:
			return false
		}
	})
	if d, err := owner.Thread(ctx, sv.ID, 0, 0); err != nil || d.State != control.Asleep {
		t.Fatalf("before restart: state %s, error %v; want asleep", d.State, err)
	}
	owner.Close()
	stop()

	replay := make(chan struct{})
	release := make(chan struct{})
	var replayOnce, releaseOnce sync.Once
	previous := wakerHook
	wakerHook = func(w *supervisor.Waker) {
		previous(w)
		before := w.Before
		w.Before = func(ctx context.Context, id control.ThreadID) {
			if before != nil {
				before(ctx, id)
			}
			replayOnce.Do(func() { close(replay) })
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
	}
	t.Cleanup(func() {
		releaseOnce.Do(func() { close(release) })
		wakerHook = previous
	})
	stop, owner, _ = wt.start(t)
	eventually(t, "the replay held before resume", 10*time.Second, func() bool {
		select {
		case <-replay:
			return true
		default:
			return false
		}
	})
	if d, err := owner.Thread(ctx, sv.ID, 0, 0); err != nil || d.State != control.Asleep {
		t.Fatalf("after restart: state %s, error %v; want asleep", d.State, err)
	}
	if c, err := wire.DialToken(wt.r.root, token); err == nil {
		c.Close()
		t.Fatal("restart restored an asleep supervisor's token")
	} else if !strings.Contains(err.Error(), "unknown token") {
		t.Fatalf("asleep token: %v; want unknown token", err)
	}

	resumeSupervisorForTokenCheck(t, owner, sv.ID)
	if got := tokenOf(t, wt.r.root, sv.ID); got != token {
		t.Fatal("resume replaced the session's token")
	}
	c, err := wire.DialToken(wt.r.root, token)
	if err != nil {
		t.Fatalf("the resumed supervisor's own token: %v", err)
	}
	defer c.Close()
	if _, err := c.Thread(ctx, sv.ID, 0, 0); err != nil {
		t.Fatalf("the resumed token cannot read its own thread: %v", err)
	}
	if _, err := c.Thread(ctx, other, 0, 0); !errors.Is(err, core.ErrNotFound) {
		t.Fatalf("the resumed token reading another scope: %v; want not found", err)
	}
}
