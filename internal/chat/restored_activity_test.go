package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/activity"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

func progressFilesIn(f *front, conv surface.Conversation) []surface.File {
	var files []surface.File
	for _, call := range f.driver.Calls(conv) {
		if call.Op == fake.OpPost {
			for _, file := range call.Message.Files {
				if strings.HasPrefix(file.Name, "progress") {
					files = append(files, file)
				}
			}
		}
	}
	return files
}

// A post-restoration terminal event does not authorize the whole activity
// history of a turn that was already running while this link was revoked.
func TestRestoredLinkRefusesStraddlingTurnActivity(t *testing.T) {
	for _, mode := range []activity.Mode{activity.FinalOnly, activity.Streaming} {
		t.Run(string(mode), func(t *testing.T) {
			f := newFront(t, workspaces{}, func(fe *FrontEnd) {
				fe.FileDir = t.TempDir()
				fe.ShowIn = map[string][]string{"c9": {channel}}
				fe.ProgressLogModes = map[string]activity.Mode{channel: mode}
			})
			id, _ := f.started(t)
			own, shown := f.conv(id), f.shownIn(t, id, "c9")
			turn(f, t, id, 8, "")
			f.fe.ShowIn = nil
			if err := f.fe.settleLinks(context.Background()); err != nil {
				t.Fatal(err)
			}
			f.event(t, id, "tool_started", map[string]any{"id": "hidden", "tool": "shell", "activity": "command: REVOKED SECRET"})
			f.event(t, id, "tool_ended", map[string]any{"id": "hidden", "tool": "shell", "activity": "result: REVOKED RESULT"})
			f.fe.ShowIn = map[string][]string{"c9": {channel}}
			if err := f.fe.settleLinks(context.Background()); err != nil {
				t.Fatal(err)
			}
			// The streaming batch also straddles the boundary, while its
			// newest tool event and the consolidated file's key follow it.
			f.event(t, id, "tool_started", map[string]any{"id": "visible", "tool": "shell", "activity": "command: restored work"})
			f.event(t, id, "text", map[string]any{"text": "restored final answer", "final": true})
			ended(f, t, id, 8, "completion", "")
			f.event(t, id, "text", map[string]any{"text": "straddling turn marker", "final": false})
			stop := f.showing(t)
			waitFor(t, "both straddling turn markers", func() bool {
				return posts(f.driver, own, "straddling turn marker") == 1 && posts(f.driver, shown, "straddling turn marker") == 1
			})
			if files := progressFilesIn(f, shown); len(files) != 0 {
				t.Errorf("restored link received straddling activity: %s", activityBytes(t, files))
			}
			if got := activityBytes(t, progressFilesIn(f, own)); !strings.Contains(got, "REVOKED SECRET") || !strings.Contains(got, "REVOKED RESULT") {
				t.Errorf("continuous link lost its activity: %s", got)
			}
			if posts(f.driver, shown, "restored final answer") != 1 {
				t.Error("restored link lost the new final answer")
			}
			stop()

			// A reader restart and a wholly new turn must still deliver
			// new activity to both links, without replaying the old file.
			turn(f, t, id, 9, "")
			f.event(t, id, "tool_started", map[string]any{"id": "new", "tool": "shell", "activity": "command: NEW TURN"})
			ended(f, t, id, 9, "completion", "")
			f.event(t, id, "text", map[string]any{"text": "new turn marker", "final": false})
			f.showing(t)
			waitFor(t, "both new turn markers", func() bool {
				return posts(f.driver, own, "new turn marker") == 1 && posts(f.driver, shown, "new turn marker") == 1
			})
			got := activityBytes(t, progressFilesIn(f, shown))
			if !strings.Contains(got, "NEW TURN") || strings.Contains(got, "REVOKED") || strings.Contains(got, "restored work") {
				t.Errorf("restored link's new activity: %s", got)
			}
		})
	}
}

func TestRestoredLinkRefusesStraddlingSubagentEnd(t *testing.T) {
	for _, ending := range []string{"subagent", "turn", "agent"} {
		t.Run(ending, func(t *testing.T) {
			f := newFront(t, workspaces{}, func(fe *FrontEnd) {
				fe.ShowIn = map[string][]string{"c9": {channel}}
			})
			id, _ := f.started(t)
			own, shown := f.conv(id), f.shownIn(t, id, "c9")
			turn(f, t, id, 8, "")
			f.fe.ShowIn = nil
			if err := f.fe.settleLinks(context.Background()); err != nil {
				t.Fatal(err)
			}
			f.event(t, id, "subagent_started", map[string]any{"id": "hidden", "name": "REVOKED-SUBAGENT-NAME"})
			f.event(t, id, "tool_started", map[string]any{"id": "hidden-tool", "tool": "Read", "parent": "hidden"})
			f.fe.ShowIn = map[string][]string{"c9": {channel}}
			if err := f.fe.settleLinks(context.Background()); err != nil {
				t.Fatal(err)
			}
			switch ending {
			case "subagent":
				f.event(t, id, "subagent_ended", map[string]any{"id": "hidden"})
			case "turn":
				ended(f, t, id, 8, "completion", "")
			case "agent":
				f.event(t, id, "state", map[string]any{"from": "idle", "to": "asleep", "reason": "idle"})
			}
			f.event(t, id, "subagent_started", map[string]any{"id": "new", "name": "visible-subagent"})
			f.event(t, id, "subagent_ended", map[string]any{"id": "new"})
			f.event(t, id, "text", map[string]any{"text": "subagent boundary marker", "final": false})
			f.showing(t)
			waitFor(t, "both subagent boundary markers", func() bool {
				return posts(f.driver, own, "subagent boundary marker") == 1 && posts(f.driver, shown, "subagent boundary marker") == 1
			})
			primary := strings.Join(postsIn(f.driver, own), "\n")
			secondary := strings.Join(postsIn(f.driver, shown), "\n")
			if !strings.Contains(primary, "Subagent REVOKED-SUBAGENT-NAME ended") || !strings.Contains(primary, "1 tool call") {
				t.Errorf("continuous link lost its subagent end: %s", primary)
			}
			if strings.Contains(secondary, "REVOKED-SUBAGENT-NAME") || !strings.Contains(secondary, "Subagent visible-subagent ended") {
				t.Errorf("restored link's subagent output: %s", secondary)
			}
		})
	}
}

// Visible output resets a quiet stretch's row key, but its running-tool
// names can still come from the earlier, revoked part of the same turn.
func TestRestoredLinkRefusesStraddlingStatusCard(t *testing.T) {
	c := &clock{t: t0}
	f := newFront(t, workspaces{}, withClock(c), func(fe *FrontEnd) {
		fe.ShowIn = map[string][]string{"c9": {channel}}
	})
	id, _ := f.started(t)
	own, shown := f.conv(id), f.shownIn(t, id, "c9")
	f.at(t, id, 0, "turn_started", map[string]any{"turn": 8, "by": "agent"})
	f.fe.ShowIn = nil
	if err := f.fe.settleLinks(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.at(t, id, 1, "tool_started", map[string]any{"id": "hidden", "tool": "REVOKED-TOOL-NAME"})
	f.fe.ShowIn = map[string][]string{"c9": {channel}}
	if err := f.fe.settleLinks(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.at(t, id, 2, "text", map[string]any{"text": "new visible output", "final": false})
	f.showing(t)
	waitFor(t, "the visible output in both links", func() bool {
		return posts(f.driver, own, "new visible output") == 1 && posts(f.driver, shown, "new visible output") == 1
	})
	f.advance(t, c, 100)
	waitFor(t, "the original link's progress", func() bool {
		return func() bool {
			for _, call := range f.driver.Calls(own) {
				if strings.Contains(call.Message.Text, "Now: REVOKED-TOOL-NAME") {
					return true
				}
			}
			return false
		}()
	})
	// A later event's marker flushes the earlier progress write on both
	// links; no sleep-based negative assertion is needed.
	f.at(t, id, 101, "text", map[string]any{"text": "progress boundary marker", "final": false})
	waitFor(t, "both progress boundary markers", func() bool {
		return posts(f.driver, own, "progress boundary marker") == 1 && posts(f.driver, shown, "progress boundary marker") == 1
	})
	var shownTexts []string
	for _, call := range f.driver.Calls(shown) {
		shownTexts = append(shownTexts, call.Message.Text)
	}
	if got := strings.Join(shownTexts, "\n"); strings.Contains(got, "REVOKED-TOOL-NAME") {
		t.Errorf("restored link received old running-tool name: %s", got)
	}
}
