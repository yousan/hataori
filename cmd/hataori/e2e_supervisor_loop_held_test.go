package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
)

// A person's message in the supervisor's thread that its agent's usage
// limit held lets a thread the loop guard stopped wake the supervisor
// again, as the same message would if it had not been held: the thread's
// turn that the supervisor starts after the wake that gave the message
// wakes it. The reset holds across a restart between keeping the message
// and giving it, and across one after the kept message was cleared (#1852).
func TestLoopGuardHeldMessageResets(t *testing.T) {
	t.Parallel()
	var (
		mu    sync.Mutex
		issue func(string) (string, error)
	)
	wt := newWakeTest(t, budget(0, 0, 0), autonomy("act"), func(cfg map[string]any) {
		cfg["scopes"].([]map[string]any)[0]["supervisor"].(map[string]any)["instructions"] = "wake-script"
	})
	hooksAt(t, wt.r.root).supervisor = func(i func(string) (string, error), _ func(string)) { mu.Lock(); issue = i; mu.Unlock() }
	conn := func() func(control.ThreadID, string, string) {
		mu.Lock()
		svc := svConn(t, wt.r.root, issue)
		mu.Unlock()
		return func(to control.ThreadID, key, text string) {
			t.Helper()
			if err := svc.Send(context.Background(), to, key, control.Input{Text: text}, control.Refuse); err != nil {
				t.Fatal(err)
			}
		}
	}
	stop, owner, sv := wt.start(t)
	w, pos := wt.worker(t, owner, "c1", "w", "reply reply w")
	wt.read(t, pos)
	wt.quiet(t)
	wt.woken(t, owner, sv.ID, 1)
	send := conn()

	// The supervisor sends to w three times, each turn end waking it: the
	// guard stops w.
	for i := 1; i <= 3; i++ {
		send(w, fmt.Sprintf("sv-%d", i), fmt.Sprintf("reply reply round %d", i))
		wt.read(t, wt.ended(t, w, i+1))
		wt.quiet(t)
		wt.woken(t, owner, sv.ID, 1+i)
	}
	eventually(t, "the loop notice", 10*time.Second, func() bool { return len(wt.loopNotices(sv)) == 1 })

	// Another thread's turn end wakes the supervisor, and that wake fails
	// for its agent's usage limit.
	turns := wt.turns(t, sv.ID)
	x, pos := wt.worker(t, owner, "c1", "x", "reply fail limit")
	wt.read(t, pos)
	wt.quiet(t)
	wt.read(t, wt.ended(t, sv.ID, turns+1))
	end := wt.stopEnd(t)
	if got := wt.wakes(t, sv.ID); !strings.Contains(got[len(got)-1], fmt.Sprintf("\nThread %d: ", x)) {
		t.Fatalf("the wake that met the usage limit:\n%s", got[len(got)-1])
	}

	// A person writes to the supervisor during the stop: it is kept.
	wt.r.driver.Inject(surface.Conversation{Channel: sv.Links[0].Channel, Thread: sv.Links[0].Thread},
		fakesurface.Person(e2eOwner), "reply held hello")
	eventually(t, "the person's message to be kept", 10*time.Second, func() bool { return wt.heldCount() == 1 })
	wakes := len(wt.wakes(t, sv.ID))

	// A restart between keeping it and giving it.
	stop()
	stop, owner, sv = wt.start(t)
	wt.until(t, end.Add(time.Minute))
	got := wt.woken(t, owner, sv.ID, wakes+1)[wakes]
	if !strings.Contains(got, "\n> reply held hello\n") {
		t.Fatalf("the wake after the stop does not give the person's message:\n%s", got)
	}
	if n := wt.heldCount(); n != 0 {
		t.Fatalf("%d messages still kept after the wake that gave them", n)
	}

	// A restart after it was cleared; then the supervisor, as in reply to
	// it, sends to w, and w's turn end wakes it.
	stop()
	stop, owner, sv = wt.start(t)
	defer stop()
	send = conn()
	send(w, "sv-4", "reply reply after")
	wt.read(t, wt.ended(t, w, 5))
	wt.settle(t, "w's wake after the person's kept message", func() bool { return len(wt.wakes(t, sv.ID)) >= wakes+2 })
	if got := wt.wakes(t, sv.ID); len(got) != wakes+2 || !strings.Contains(got[wakes+1], fmt.Sprintf("\nThread %d: ", w)) {
		t.Fatalf("the wakes after w's turn end: %q; want one more, naming thread %d", got[wakes:], w)
	}
	if n := len(wt.loopNotices(sv)); n != 1 {
		t.Fatalf("%d loop notices, want 1", n)
	}
}
