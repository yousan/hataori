package relay

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/session"
)

// Hold the old terminal callback until the replacement has emitted all its
// output and ended. Its link must still follow that terminal callback. The
// callback can then start another flow without waiting on its own delivery.
func TestReplacementNotificationsFollowTheOldTerminal(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	var once sync.Once
	var restart atomic.Bool
	restarted := make(chan error, 1)
	f := newFixtureWith(t, fake.Login{Code: goodCode}, 0, func(r *Relay) {
		notify := r.Notify
		r.Notify = func(u Update) {
			if u.Done == Stopped {
				once.Do(func() {
					close(entered)
					<-release
					if restart.Load() {
						// Replace a callback-started flow too: its reader and
						// finish must enqueue without waiting for this callback.
						for range 2 {
							if err := r.Start(context.Background(), "chat:owner", "fake", 0); err != nil {
								restarted <- err
								return
							}
						}
						restarted <- nil
					}
				})
			}
			notify(u)
		}
	})
	t.Cleanup(unblock)
	if err := f.relay.Start(context.Background(), "chat:owner", "fake", 0); err != nil {
		t.Fatal(err)
	}
	if u := f.next("the original link"); u.Link == "" {
		t.Fatalf("original: %+v", u)
	}
	startDone := make(chan struct{})
	var startErr error
	go func() {
		startErr = f.relay.Start(context.Background(), "chat:owner", "fake", 0)
		close(startDone)
	}()
	// Release a blocked callback before the fixture stops its flows, including
	// when an ordering assertion fails against the original implementation.
	t.Cleanup(func() {
		unblock()
		waitNotificationOrder(t, startDone, "replacement Start cleanup")
	})
	waitNotificationOrder(t, entered, "old terminal callback")
	waitNotificationOrder(t, startDone, "replacement Start while callback is blocked")
	if startErr != nil {
		t.Fatal(startErr)
	}
	f.relay.mu.Lock()
	replacement := f.relay.flows[session.Login{Agent: "fake"}]
	f.relay.mu.Unlock()
	if replacement == nil {
		t.Fatal("replacement flow missing")
	}
	f.code(goodCode)
	waitNotificationOrder(t, replacement.exited, "replacement completion")
	// Completion follows decoding every output line. In the old code its
	// synchronous link callback has therefore already overtaken the terminal.
	select {
	case u := <-f.updates:
		t.Fatalf("replacement update overtook old terminal: %+v", u)
	default:
	}
	restart.Store(true)
	unblock()
	select {
	case err := <-restarted:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("terminal callback could not reenter Start")
	}
	if u := f.next("the old terminal"); u.Done != Stopped {
		t.Fatalf("old terminal: %+v", u)
	}
	if u := f.next("the replacement link"); u.Link == "" || u.Done != "" {
		t.Fatalf("replacement link: %+v", u)
	}
	if u := f.next("the replacement terminal"); u.Done != LoggedIn {
		t.Fatalf("replacement terminal: %+v", u)
	}
	// The callback's first flow may print its link before being replaced;
	// its terminal must always be delivered before the second flow's link.
	u := f.next("the callback-replaced flow")
	if u.Link != "" && u.Done == "" {
		u = f.next("the callback-replaced terminal")
	}
	if u.Done != Stopped {
		t.Fatalf("callback-replaced terminal: %+v", u)
	}
	if u := f.next("the callback-started link"); u.Link == "" || u.Done != "" {
		t.Fatalf("callback-started link: %+v", u)
	}
	f.code(goodCode)
	if u := f.next("the callback-started terminal"); u.Done != LoggedIn {
		t.Fatalf("callback-started terminal: %+v", u)
	}
}

func waitNotificationOrder(t *testing.T, done <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}
