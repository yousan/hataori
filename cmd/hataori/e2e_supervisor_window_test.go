package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
)

// windowPace turns c1's supervisor provider window pace on.
func windowPace(cfg map[string]any) {
	cfg["scopes"].([]map[string]any)[0]["supervisor"].(map[string]any)["window_pace"] = true
}

// windowNotices returns the window hard-stop notices posted in the
// supervisor's thread.
func (wt *wakeTest) windowNotices(sv control.ThreadInfo) []string {
	var out []string
	conv := surface.Conversation{Channel: sv.Links[0].Channel, Thread: sv.Links[0].Thread}
	for _, c := range wt.r.driver.Calls(conv) {
		if c.Op == fakesurface.OpPost && strings.Contains(c.Message.Text, "provider window hard stop") {
			out = append(out, c.Message.Text)
		}
	}
	return out
}

// With window_pace on, the supervisor's account ahead of its window's pace
// has its starts and sends refused, with the pace and until when, and is
// still woken; above window_stop it is no longer woken, and a person is
// told once (#1813).
func TestWindowPace(t *testing.T) {
	t.Parallel()
	wt := newWakeTest(t, windowPace, autonomy("act"))
	stop, owner, sv := wt.start(t)
	defer stop()
	call := func(key, script string) string { return sendAndRead(t, owner, sv.ID, key, script) }
	// A week's window that resets in 3 days, as the supervisor's own agent
	// reports it: 4 of 7 days, 57%, have passed. The report is an hour old
	// by the real time, so never ahead of the waker's clock, and holds for
	// a day.
	reset := wakeBase.Add(72 * time.Hour)
	limits := func(used int) string {
		return fmt.Sprintf("limits 3600 86400 seven_day:10080:%d:%d", used, reset.Unix())
	}
	w, pos := wt.worker(t, owner, "c1", "w", "reply w")
	wt.read(t, pos)
	wt.quiet(t)
	wt.woken(t, owner, sv.ID, 1)

	call("l1", limits(90)+"\nreply reported")
	start := fmt.Sprintf("mcp start_thread {\"repo\": %q, \"text\": \"reply started\"}", wt.repo)
	send := fmt.Sprintf("mcp send_to_thread {\"number\": %d, \"text\": \"reply sent\"}", w)
	for key, script := range map[string]string{"s1": start, "s2": send} {
		a := call(key, script)
		if !strings.HasPrefix(a, "mcp error: ") || !strings.Contains(a, "provider window pace: seven_day 90% used") ||
			!strings.Contains(a, "new starts and sends wait until ") {
			t.Fatalf("%s ahead of the pace: %s", key, a)
		}
	}
	if n := len(threadEvents(t, owner, w, "turn_ended")); n != 1 {
		t.Fatalf("the worker ran %d turns, want 1", n)
	}
	// Its wakes go on.
	sendAndRead(t, owner, w, "w2", "reply again")
	pos = wt.ended(t, w, 2)
	wt.read(t, pos)
	wt.quiet(t)
	wt.woken(t, owner, sv.ID, 2)
	if got := wt.windowNotices(sv); len(got) != 0 {
		t.Fatalf("a notice under the pace: %q", got)
	}

	// Above window_stop, 95%, the next turn end is held and a person told,
	// once, also when the agent reports again.
	call("l2", limits(97)+"\nreply reported")
	sendAndRead(t, owner, w, "w3", "reply more")
	wt.held(t, wt.ended(t, w, 3))
	call("l3", limits(98)+"\nreply reported")
	if a := call("s3", send); !strings.Contains(a, "above 95% hard stop") {
		t.Fatalf("a send above the hard stop: %s", a)
	}
	eventually(t, "the hard-stop notice", 10*time.Second, func() bool { return len(wt.windowNotices(sv)) > 0 })
	time.Sleep(300 * time.Millisecond)
	got := wt.windowNotices(sv)
	if len(got) != 1 || !strings.Contains(got[0], "then recheck") {
		t.Fatalf("the hard-stop notices: %q", got)
	}
	if n := len(wt.wakes(t, sv.ID)); n != 2 {
		t.Fatalf("%d wakes above the hard stop, want 2", n)
	}
}
