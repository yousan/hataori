package chat

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/activity"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

func progressFiles(f *front, id control.ThreadID) []surface.File {
	var files []surface.File
	for _, call := range f.driver.Calls(f.conv(id)) {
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

func TestDetailedActivityDefaultOffAndOutcomes(t *testing.T) {
	for _, outcome := range []string{"completion", "failure"} {
		for _, setting := range []string{"default", "on", "off"} {
			t.Run(outcome+"/"+setting, func(t *testing.T) {
				f := newFront(t, workspaces{}, func(fe *FrontEnd) {
					fe.FileDir = t.TempDir()
					if setting != "default" {
						fe.ProgressLogs = map[string]bool{channel: setting == "on"}
					}
				})
				id, _ := f.started(t)
				// Replay the earlier tool event from a different turn; never include it.
				turn(f, t, id, 7, "")
				f.event(t, id, "tool_started", map[string]any{"id": "old", "tool": "shell", "activity": "OLD TURN MUST NOT ESCAPE"})
				ended(f, t, id, 7, "blocked", "")
				turn(f, t, id, 8, "")
				f.event(t, id, "tool_started", map[string]any{"id": "tool-8", "tool": "shell", "parent": "child-8", "activity": "command: echo 日本語"})
				f.event(t, id, "tool_ended", map[string]any{"id": "tool-8", "tool": "shell", "activity": "result: 日本語\nexitCode: 0"})
				f.event(t, id, "text", map[string]any{"text": "ordinary final answer", "final": true})
				reason := ""
				if outcome == "failure" {
					reason = "interrupted"
				}
				end := f.event(t, id, "turn_ended", map[string]any{"turn": 8, "by": "agent", "outcome": outcome, "reason": reason, "background": 0})
				f.event(t, id, "text", map[string]any{"text": "after-end-marker", "final": false})
				stop := f.showing(t)
				f.postedUntil(t, id, "after-end-marker")
				files := progressFiles(f, id)
				if posts(f.driver, f.conv(id), "ordinary final answer") != 1 {
					t.Fatal("lost ordinary reply")
				}
				if setting == "off" {
					if len(files) != 0 {
						t.Fatal("opt-out published activity")
					}
					return
				}
				if len(files) != 1 {
					t.Fatalf("wanted one progress attachment, got %+v", files)
				}
				data, err := os.ReadFile(files[0].Path)
				if err != nil {
					t.Fatal(err)
				}
				for _, want := range []string{"turn 8", "tool-8", "child-8", "echo 日本語", "result: 日本語", "exitCode: 0"} {
					if !strings.Contains(string(data), want) {
						t.Fatalf("missing %q: %s", want, data)
					}
				}
				for _, bad := range []string{"OLD TURN", "ordinary final answer"} {
					if strings.Contains(string(data), bad) {
						t.Fatal(string(data))
					}
				}
				if posts(f.driver, f.conv(id), "ordinary final answer") != 1 {
					t.Fatal("lost ordinary reply")
				}
				// Reset only the reader cursor to before the same terminal event. Existing
				// pending/sent outbox rows, keyed by event/link/part, must deduplicate.
				stop()
				if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE chat_cursors SET pos=? WHERE client=?`, end-1, f.fe.Name); err != nil {
					t.Fatal(err)
				}
				f.showing(t)
				f.event(t, id, "text", map[string]any{"text": "replay-marker", "final": false})
				f.postedUntil(t, id, "replay-marker")
				if len(progressFiles(f, id)) != 1 {
					t.Fatal("replay duplicated attachment")
				}
			})
		}
	}
}

func TestDetailedActivitySplitsUTF8AndMarksTruncation(t *testing.T) {
	for _, limit := range []int64{40, 41, 42, 43, 1000, 0} {
		text := strings.Repeat("日本語\n", 100000)
		parts := activityParts(text, limit)
		if len(parts) == 0 || len(parts) > maxActivityFiles {
			t.Fatalf("limit %d: %d parts", limit, len(parts))
		}
		for _, p := range parts {
			if !utf8.ValidString(p) || (limit > 0 && int64(len(p)) > limit) {
				t.Fatal("invalid/oversize part")
			}
		}
		if !strings.HasSuffix(strings.Join(parts, ""), activity.Marker) {
			t.Fatal("silent loss")
		}
	}
	if len(activityParts("abc", 1)) != 0 {
		t.Fatal("impossibly small attachment was accepted")
	}
}

func TestDetailedActivityFailureDoesNotSuppressReplies(t *testing.T) {
	f := newFront(t, workspaces{}, func(fe *FrontEnd) {
		fe.FileDir = filepath.Join(t.TempDir(), "not-directory")
		os.WriteFile(fe.FileDir, []byte("x"), 0o600)
	})
	id, _ := f.started(t)
	f.showing(t)
	turn(f, t, id, 1, "")
	f.event(t, id, "tool_started", map[string]any{"id": "one", "tool": "shell", "activity": "echo ok"})
	ended(f, t, id, 1, "completion", "")
	f.event(t, id, "text", map[string]any{"text": "still successful", "final": true})
	f.postedUntil(t, id, "still successful")
	if posts(f.driver, f.conv(id), "Detailed activity could not be attached.") != 1 {
		t.Fatal("missing bounded failure notice")
	}
}

func TestDetailedActivityBoundsAndSessionRoute(t *testing.T) {
	f := newFront(t, workspaces{})
	id, _ := f.started(t)
	turn(f, t, id, 1, "")
	f.event(t, id, "tool_started", map[string]any{"id": "a", "tool": "shell", "activity": "this turn"})
	ended(f, t, id, 1, "completion", "")
	turn(f, t, id, 2, "")
	for i := 0; i < 100; i++ {
		f.event(t, id, "tool_started", map[string]any{"id": fmt.Sprint(i), "tool": "shell", "activity": strings.Repeat("x", 16000)})
	}
	pos := endedPos(f, t, id, 2)
	var start uint64
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT max(pos) FROM events WHERE thread_id=? AND kind='turn_started'`, id).Scan(&start); err != nil {
		t.Fatal(err)
	}
	r := &reader{api: f.fe.API(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpRead}), quiet: map[control.ThreadID]*quiet{id: {turn: start}}}
	// Same thread/turn but wrong session never receives the existing activity.
	for _, session := range []int{1, 999} {
		data := fmt.Sprintf(`{"session":%d,"turn":2,"outcome":"completion"}`, session)
		got, err := turnActivity(context.Background(), r, control.Event{Thread: id, Pos: pos, Data: []byte(data)})
		if err != nil {
			t.Fatal(err)
		}
		if session == 999 {
			if got != "" {
				t.Fatal("foreign session activity")
			}
			continue
		}
		if len(got) > maxTurnActivity || !strings.HasSuffix(got, activity.Marker) || strings.Contains(got, "this turn") {
			t.Fatalf("bad bound/turn: %d", len(got))
		}
	}
}

func endedPos(f *front, t *testing.T, id control.ThreadID, n int) uint64 {
	return f.event(t, id, "turn_ended", map[string]any{"turn": n, "outcome": "completion", "by": "agent", "background": 0})
}

func TestRetainedActivitySurvivesPartialWorkAndRefusesPathEscape(t *testing.T) {
	dir := t.TempDir()
	// An uncommitted temporary write must not poison the deterministic filename.
	os.WriteFile(filepath.Join(dir, ".activity-incomplete"), []byte("partial"), 0o600)
	if err := retainActivity(dir, "progress.txt", "complete"); err != nil {
		t.Fatal(err)
	}
	if err := retainActivity(dir, "progress.txt", "complete"); err != nil {
		t.Fatal(err)
	}
	if err := retainActivity(dir, "progress.txt", "changed"); err == nil {
		t.Fatal("overwrote retained activity")
	}
	outside := filepath.Join(t.TempDir(), "private")
	os.WriteFile(outside, []byte("complete"), 0o600)
	os.Symlink(outside, filepath.Join(dir, "escape.txt"))
	if err := retainActivity(dir, "escape.txt", "complete"); err == nil {
		t.Fatal("followed a symlink outside attachment storage")
	}
}

func TestDetailedActivityUsesOnlyCurrentLinkedConversationsAndServiceLimits(t *testing.T) {
	f := newFront(t, workspaces{}, func(fe *FrontEnd) { fe.FileDir = t.TempDir() })
	lim := fake.DefaultLimits
	lim.MaxFileBytes = 80
	lim.MaxFiles = 2
	f.driver.SetLimits(lim)
	id, _ := f.started(t)
	second := f.secondLink(t, id, "second")
	unrelated := surface.Conversation{Channel: channel, Thread: "unlinked"}
	f.showing(t)
	turn(f, t, id, 1, "")
	f.event(t, id, "tool_started", map[string]any{"id": "one", "tool": "shell", "activity": strings.Repeat("abc 日本語\n", 1000)})
	ended(f, t, id, 1, "completion", "")
	f.event(t, id, "text", map[string]any{"text": "routing-marker", "final": false})
	f.postedUntil(t, id, "routing-marker")
	waitFor(t, "linked copy", func() bool { return posts(f.driver, second, "routing-marker") == 1 })
	for _, conv := range []surface.Conversation{f.conv(id), second} {
		n := 0
		var data strings.Builder
		for _, call := range f.driver.Calls(conv) {
			if call.Op != fake.OpPost || len(call.Message.Files) == 0 {
				continue
			}
			if len(call.Message.Files) > 2 {
				t.Fatal("service file count exceeded")
			}
			for _, file := range call.Message.Files {
				n++
				b, err := os.ReadFile(file.Path)
				if err != nil {
					t.Fatal(err)
				}
				if len(b) > 80 {
					t.Fatal("service file bytes exceeded")
				}
				data.Write(b)
			}
		}
		if n != 8 || !strings.HasSuffix(data.String(), activity.Marker) {
			t.Fatalf("wrong file count/truncation: %d", n)
		}
	}
	if len(f.driver.Calls(unrelated)) != 0 {
		t.Fatal("activity reached unlinked conversation")
	}
}

func TestDetailedActivityCannotBypassConfinedPublicationPolicy(t *testing.T) {
	for _, kind := range []control.ThreadKind{control.KindSupervisor, control.KindConversation, control.KindLookup} {
		for _, outcome := range []string{"completion", "failure"} {
			t.Run(string(kind)+"/"+outcome, func(t *testing.T) {
				dir := filepath.Join(t.TempDir(), "no-artifacts")
				f := newFront(t, workspaces{}, func(fe *FrontEnd) {
					fe.FileDir = dir
					fe.ProgressLogs = map[string]bool{channel: true}
					fe.Supervisors = map[string]Posts{channel: {Report: "digest"}}
				})
				id, _ := f.started(t)
				f.setKind(t, id, kind)
				turn(f, t, id, 1, wakeKeyPrefix+"test")
				f.event(t, id, "tool_started", map[string]any{"id": "sensitive-quiet-tool", "tool": "shell", "activity": "visible tool content of suppressed turn"})
				f.event(t, id, "text", map[string]any{"text": quietAnswer, "final": true})
				ended(f, t, id, 1, outcome, "api_error")
				stop := f.showing(t)
				// Wait on the durable cursor instead of adding a visible marker to a
				// deliberately quiet supervisor turn.
				var end uint64
				f.fe.Outbox.Store.DB.QueryRow(`SELECT max(pos) FROM events WHERE kind='turn_ended'`).Scan(&end)
				waitFor(t, "confined terminal event processed", func() bool {
					var pos uint64
					f.fe.Outbox.Store.DB.QueryRow(`SELECT pos FROM chat_cursors WHERE client=?`, f.fe.Name).Scan(&pos)
					return pos >= end
				})
				stop()
				if len(progressFiles(f, id)) != 0 {
					t.Fatal("bypassed confined reporting gate")
				}
				var n int
				f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM chat_outbox WHERE part>=? AND part<?`, activityPart, activityPart+maxActivityFiles).Scan(&n)
				if n != 0 {
					t.Fatal("confined attachment or failure notice enqueued")
				}
				if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Fatal("read/wrote automatic artifacts for confined turn")
				}
			})
		}
	}
}

func TestDetailedActivityDoesNotPublishLifecycleNamesAlone(t *testing.T) {
	f := newFront(t, workspaces{}) // no outgoing directory is needed for no details
	id, _ := f.started(t)
	f.showing(t)
	turn(f, t, id, 1, "")
	f.event(t, id, "tool_started", map[string]any{"id": "legacy", "tool": "shell"})
	f.event(t, id, "tool_ended", map[string]any{"id": "legacy", "tool": "shell"})
	ended(f, t, id, 1, "completion", "")
	f.event(t, id, "text", map[string]any{"text": "no-details-marker", "final": false})
	f.postedUntil(t, id, "no-details-marker")
	if len(progressFiles(f, id)) != 0 || posts(f.driver, f.conv(id), "Detailed activity could not be attached.") != 0 {
		t.Fatal("names alone produced a purported detailed log")
	}
}

func TestDetailedActivityMarksDetailsAfterBoundedLegacyPrefix(t *testing.T) {
	events := []control.Event{{Thread: 1, Pos: 1, Kind: "turn_started", Data: []byte(`{"session":1,"turn":2}`)}}
	for i := 0; i < 6000; i++ {
		events = append(events, control.Event{Thread: 1, Pos: uint64(i + 2), Kind: "tool_started", Data: []byte(`{"session":1,"id":"legacy","tool":"shell"}`)})
	}
	events = append(events, control.Event{Thread: 1, Pos: 6002, Kind: "tool_ended", Data: []byte(`{"session":1,"id":"current","tool":"shell","activity":"actual later result"}`)})
	events = append(events, control.Event{Kind: control.CaughtUp})
	done := make(chan struct{})
	close(done)
	r := &reader{api: &heldEvents{send: events, release: done, cancelled: make(chan struct{})}, quiet: map[control.ThreadID]*quiet{1: {turn: 1}}}
	got, err := turnActivity(context.Background(), r, control.Event{Thread: 1, Pos: 6003, Data: []byte(`{"session":1,"turn":2,"outcome":"completion"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if got == "" || len(got) > maxTurnActivity || !strings.HasSuffix(got, activity.Marker) {
		t.Fatal("later available activity was silently omitted instead of marking the bounded prefix")
	}
}
