package claudecode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

// laterCapture is one session's captured right-override warning (#2051):
// the warning screen from the consecutive capture, the confirmed report of
// the same paste, and an ordinary first input of the same session with its
// report.
type laterCapture struct {
	name      string
	screen    []byte
	held      invisibleCase // the right-override paste, confirmed
	firstText string        // an ordinary input with its captured report
	firstRep  json.RawMessage
}

var laterModes = []string{"ordinary_start", "ordinary_resume", "confined_start", "confined_resume"}

func laterCaptureOf(t *testing.T, mode string) laterCapture {
	t.Helper()
	held := invisibleWarning(t, mode)
	var first *invisibleCase
	for _, mc := range invisibleCases(t, mode) {
		if mc.Case != held.Case && !strings.ContainsFunc(mc.After, func(r rune) bool { return r < ' ' || r > '~' }) {
			first = &mc
			break
		}
	}
	if first == nil {
		t.Fatalf("%s: no ordinary input captured", mode)
	}
	var mc struct{ Text, Pasted string }
	b, err := os.ReadFile(filepath.Join(invisibleDir, "consecutive_"+mode, "outcome.json"))
	if err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(b, &mc)
	if mc.Text != held.Text || mc.Pasted != held.Pasted || !strings.Contains(held.Text, "‮") {
		t.Fatalf("%s: the warning and the confirmed capture have different pastes", mode)
	}
	screen := readScreen(t, filepath.Join(invisibleDir, "consecutive_"+mode, "first.raw"))
	if !bytes.Contains(screen, []byte("review and press Enter to send")) {
		t.Fatalf("%s: capture has no invisible-character warning", mode)
	}
	return laterCapture{name: mode, screen: screen, held: held, firstText: first.After, firstRep: first.FollowingReports[0]}
}

// splitAtRedraw cuts the captured screen at its last full redraw, which
// the CLI draws for the warning after the paste's echo.
func (lc laterCapture) splitAtRedraw(t *testing.T) (before, after []byte) {
	t.Helper()
	i := bytes.LastIndex(lc.screen, fullClear)
	if i <= 0 || !bytes.Contains(lc.screen[i:], []byte("review and press Enter to send")) {
		t.Fatalf("%s: the warning is not drawn after the last full redraw", lc.name)
	}
	return lc.screen[:i], lc.screen[i:]
}

// laterCodec returns a codec of a session hataori started, opened as the
// runner opens one; taken: taken in instead; opened false: rebuilt after a
// restart, not opened.
func laterCodec(t *testing.T, lc laterCapture, taken, opened bool) *codec {
	t.Helper()
	var p payload
	json.Unmarshal(lc.held.Reports[0], &p)
	spec := agent.Spec{TakenIn: taken}
	if taken {
		spec.ResumeID = p.SessionID
	}
	if strings.Contains(lc.name, "confined") {
		spec.Confine = &agent.Confinement{}
	}
	c := (&Adapter{}).NewCodec(spec).(*codec)
	if opened {
		if a := c.Open(); a.WatchScreen == taken {
			t.Fatalf("taken=%v: Open asks for the screen: %v", taken, a.WatchScreen)
		}
	}
	if !taken {
		start := fmt.Sprintf(`{"hook":"s1","wait":false,"payload":{"hook_event_name":"SessionStart","source":"startup","session_id":%q}}`, p.SessionID)
		c.Decode(agent.Hook, []byte(start))
	}
	if !c.ready {
		t.Fatal("the session is not ready")
	}
	return c
}

// deliverFirst runs the session's first input through its whole turn with
// the codec's own lifecycle: paste, Enter, the captured report, the end.
func deliverFirst(t *testing.T, c *codec, lc laterCapture, now time.Time) time.Time {
	t.Helper()
	a, err := c.Input(agent.Input{ID: "first", Text: lc.firstText})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; len(a.Keys) == 0 && i < 100; i++ {
		now = now.Add(time.Second)
		a = c.Tick(now)
	}
	if len(a.Keys) != 1 || a.Keys[0].Paste != lc.firstText {
		t.Fatalf("first input: %+v", a)
	}
	c.Tick(now)
	now = now.Add(pasteSettle)
	if k := keysOf(c.Tick(now)); k != "enter" {
		t.Fatalf("first input's Enter: %q", k)
	}
	a = c.Decode(agent.Hook, envelope("r1", "", lc.firstRep))
	if summary(a) != "turn(caller)" || a.Events[0].Input != "first" || c.sent != nil {
		t.Fatalf("first report: %+v", a)
	}
	if c.watch {
		t.Fatal("the watch goes on after the first input was reported")
	}
	c.track(c.runningPrompt, c.events(agent.Event{Kind: agent.TurnEnded, Status: agent.Completed}))
	return now.Add(time.Second)
}

// A later input with a bidi mark gets the confirming Enter as the first
// does (#2051): the input resumes the watch, the warning drawn after its
// Enter gets exactly one Enter, the captured report releases it, and the
// next input is pasted on its own.
func TestLaterInvisibleInputIsConfirmed(t *testing.T) {
	for _, mode := range laterModes {
		t.Run(mode, func(t *testing.T) {
			lc := laterCaptureOf(t, mode)
			before, after := lc.splitAtRedraw(t)
			c := laterCodec(t, lc, false, true)
			now := deliverFirst(t, c, lc, time.Now())

			a, err := c.Input(agent.Input{ID: "held", Text: lc.held.Text})
			if err != nil || len(a.Keys) != 1 || a.Keys[0].Paste != lc.held.Pasted || a.InputText["held"] != lc.held.Pasted {
				t.Fatalf("second paste, unchanged bytes: %+v, %v", a, err)
			}
			if !a.WatchScreen || a.StopScreen {
				t.Fatalf("the second paste does not ask for the screen: watch %v, stop %v", a.WatchScreen, a.StopScreen)
			}
			c.Decode(agent.Screen, before) // what the runner reads mid-stream, before the Enter
			c.Tick(now)
			now = now.Add(pasteSettle)
			if k := keysOf(c.Tick(now)); k != "enter" {
				t.Fatalf("second input's Enter: %q", k)
			}
			if k := keysOf(c.Tick(now.Add(5 * time.Second))); k != "" {
				t.Fatalf("Enter again %q with no redraw after the Enter", k)
			}
			c.Decode(agent.Screen, after)
			now = now.Add(5 * time.Second)
			c.Tick(now)
			var keys []string
			for i := 1; i <= 150; i++ { // 15 s: within the input's timeout
				if k := keysOf(c.Tick(now.Add(time.Duration(i) * 100 * time.Millisecond))); k != "" {
					keys = append(keys, k)
				}
			}
			if len(keys) != 1 || keys[0] != "enter" {
				t.Fatalf("confirming keys %q, want exactly one Enter", keys)
			}
			a = c.Decode(agent.Hook, envelope("confirmed", "", lc.held.Reports[0]))
			if summary(a) != "turn(caller)" || a.Events[0].Input != "held" || c.sent != nil || c.holdsBox() || len(c.pasted) != 0 {
				t.Fatalf("the captured report did not release the input: %+v", a)
			}
			if !a.StopScreen || c.watch {
				t.Fatalf("the watch goes on after the report: stop %v", a.StopScreen)
			}
			if a, err := c.Input(agent.Input{ID: "next", Text: lc.held.After}); err != nil || len(a.Keys) != 0 {
				t.Fatalf("next input during the turn: %+v, %v", a, err)
			}
			a = c.track(c.runningPrompt, c.events(agent.Event{Kind: agent.TurnEnded, Status: agent.Completed}))
			if len(a.Keys) != 1 || a.Keys[0].Paste != lc.held.After || !a.WatchScreen {
				t.Fatalf("next paste is not separate, or watches no screen: %+v", a)
			}
			a = c.Decode(agent.Hook, envelope("following", "", lc.held.FollowingReports[0]))
			if summary(a) != "turn(caller)" || a.Events[0].Input != "next" {
				t.Fatalf("following report: %+v", a)
			}
		})
	}
}

// A resumed watch sees the screen only from where the runner stood: it
// presses no confirming Enter on a screen it cannot tell is complete, and
// one that only an earlier redraw drew is stale.
func TestLaterInputNeedsAFreshFullRedraw(t *testing.T) {
	for _, mode := range laterModes {
		for _, variant := range []string{"redraw-before-enter", "no-redraw"} {
			t.Run(mode+"/"+variant, func(t *testing.T) {
				lc := laterCaptureOf(t, mode)
				c := laterCodec(t, lc, false, true)
				now := deliverFirst(t, c, lc, time.Now())
				if a, _ := c.Input(agent.Input{ID: "held", Text: lc.held.Text}); !a.WatchScreen {
					t.Fatal("no watch resumed")
				}
				screen := lc.screen
				if variant == "redraw-before-enter" {
					c.Decode(agent.Screen, screen)
					screen = nil
				}
				c.Tick(now)
				now = now.Add(pasteSettle)
				if k := keysOf(c.Tick(now)); k != "enter" {
					t.Fatalf("Enter: %q", k)
				}
				if variant == "no-redraw" {
					c.Decode(agent.Screen, bytes.ReplaceAll(screen, fullClear, nil))
				}
				if !c.watch {
					t.Fatal("watch ended")
				}
				heldTurnEnds(t, c, now.Add(100*time.Millisecond), 2*DefaultInputTimeout, variant)
			})
		}
	}
}

// Without a stream of its own terminal, a session gets no confirming Enter
// for a later input, as before #2051: a taken-in codec and one rebuilt
// after a restart do not ask for the screen. (A session on another machine
// asks, and its runner ignores it; see the runner's tests.)
func TestLaterInputWatchesOnlyAnOpenedTerminal(t *testing.T) {
	lc := laterCaptureOf(t, "ordinary_start")
	for _, kind := range []string{"taken-in", "rebuilt"} {
		t.Run(kind, func(t *testing.T) {
			c := laterCodec(t, lc, kind == "taken-in", kind == "taken-in")
			a, _ := c.Input(agent.Input{ID: "first", Text: lc.firstText})
			if a.WatchScreen || len(a.Keys) != 1 {
				t.Fatalf("first input: %+v", a)
			}
			c.Tick(time.Now())
			c.Tick(time.Now().Add(pasteSettle))
			c.Decode(agent.Hook, envelope("r1", "", lc.firstRep))
			c.track(c.runningPrompt, c.events(agent.Event{Kind: agent.TurnEnded, Status: agent.Completed}))
			a, _ = c.Input(agent.Input{ID: "held", Text: lc.held.Text})
			if a.WatchScreen || c.watch || len(a.Keys) != 1 || a.Keys[0].Paste != lc.held.Pasted {
				t.Fatalf("second input: %+v, watch %v", a, c.watch)
			}
		})
	}
}

// A resumed watch is bounded as the first: past maxScreen it ends.
func TestResumedWatchIsBounded(t *testing.T) {
	lc := laterCaptureOf(t, "ordinary_start")
	c := laterCodec(t, lc, false, true)
	deliverFirst(t, c, lc, time.Now())
	if a, _ := c.Input(agent.Input{ID: "held", Text: lc.held.Text}); !a.WatchScreen {
		t.Fatal("no watch resumed")
	}
	if a := c.Decode(agent.Screen, bytes.Repeat([]byte("x"), maxScreen+1)); !a.StopScreen || c.watch {
		t.Fatalf("past maxScreen: stop %v, watch %v", a.StopScreen, c.watch)
	}
}

// merge keeps the order of a watch's end and its start again.
func TestMergeOrdersTheWatch(t *testing.T) {
	for _, tc := range []struct {
		a, b        Actions
		watch, stop bool
	}{
		{Actions{WatchScreen: true}, Actions{StopScreen: true}, false, true},
		{Actions{StopScreen: true}, Actions{WatchScreen: true}, true, true},
		{Actions{WatchScreen: true}, Actions{}, true, false},
	} {
		if m := merge(tc.a, tc.b); m.WatchScreen != tc.watch || m.StopScreen != tc.stop {
			t.Errorf("merge(%+v, %+v): watch %v stop %v", tc.a, tc.b, m.WatchScreen, m.StopScreen)
		}
	}
}
