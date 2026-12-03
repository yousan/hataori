package chat

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/activity"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

func activityBytes(t *testing.T, files []surface.File) string {
	t.Helper()
	var b strings.Builder
	for _, f := range files {
		v, err := os.ReadFile(f.Path)
		if err != nil {
			t.Fatal(err)
		}
		if !utf8.Valid(v) {
			t.Fatal("invalid UTF-8")
		}
		b.Write(v)
	}
	return b.String()
}

func waitActivitySent(t *testing.T, f *front, id control.ThreadID, n int) {
	t.Helper()
	waitFor(t, "activity acknowledgements", func() bool {
		var sent int
		conv := f.conv(id)
		err := f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM chat_outbox WHERE channel=? AND thread=? AND part>=? AND part<? AND state='sent'`, conv.Channel, conv.Thread, streamActivityPart, activityPart+maxActivityFiles).Scan(&sent)
		return err == nil && sent == n
	})
}

func TestActivityModesStreamingCadenceEmptyAndTerminal(t *testing.T) {
	for _, mode := range []activity.Mode{"", activity.Streaming, activity.FinalOnly, activity.Off} {
		for _, outcome := range []string{"completion", "failure"} {
			t.Run(string(mode)+"/"+outcome, func(t *testing.T) {
				c := &clock{t: t0}
				f := newFront(t, workspaces{}, withClock(c), func(fe *FrontEnd) {
					fe.FileDir = t.TempDir()
					if mode != "" {
						fe.ProgressLogModes = map[string]activity.Mode{channel: mode}
					}
				})
				id, _ := f.started(t)
				f.at(t, id, 0, "turn_started", map[string]any{"turn": 8, "by": "agent"})
				f.at(t, id, 1, "tool_started", map[string]any{"id": "a", "tool": "shell", "activity": "command: echo first 日本語"})
				f.showing(t)
				f.advance(t, c, 59)
				settle()
				if len(progressFiles(f, id)) != 0 {
					t.Fatal("published before minimum interval")
				}
				f.advance(t, c, 60)
				if mode == activity.Streaming {
					waitActivitySent(t, f, id, 1)
				} else {
					settle()
				}
				f.advance(t, c, 120)
				settle()
				want := 0
				if mode == activity.Streaming {
					want = 1
				}
				if len(progressFiles(f, id)) != want {
					t.Fatal("empty interval or non-streaming mode published")
				}
				f.at(t, id, 121, "tool_ended", map[string]any{"id": "a", "tool": "shell", "activity": "result: second 日本語"})
				f.advance(t, c, 121)
				if mode == activity.Streaming {
					waitActivitySent(t, f, id, 2)
				}
				f.at(t, id, 122, "tool_ended", map[string]any{"id": "b", "tool": "shell", "activity": "result: terminal tail"})
				f.at(t, id, 122, "text", map[string]any{"text": "ordinary final answer", "final": true})
				f.at(t, id, 122, "turn_ended", map[string]any{"turn": 8, "outcome": outcome, "reason": "interrupted", "by": "agent", "background": 0})
				f.at(t, id, 122, "text", map[string]any{"text": "terminal marker", "final": false})
				f.postedUntil(t, id, "terminal marker")
				files := progressFiles(f, id)
				if posts(f.driver, f.conv(id), "ordinary final answer") != 1 {
					t.Fatal("ordinary reply lost")
				}
				if mode == activity.Off {
					if len(files) != 0 {
						t.Fatal("off published")
					}
					return
				}
				want = 1
				if mode == activity.Streaming {
					want = 4
				}
				if len(files) != want {
					t.Fatalf("files=%+v want %d", files, want)
				}
				if files[len(files)-1].Name != "progress.txt" {
					t.Fatal("final consolidated file missing")
				}
				full := activityBytes(t, files[len(files)-1:])
				for _, text := range []string{"first 日本語", "second 日本語", "terminal tail"} {
					if !strings.Contains(full, text) {
						t.Fatal(full)
					}
				}
				if mode == activity.Streaming {
					for i, word := range []string{"first 日本語", "second 日本語", "terminal tail"} {
						data := activityBytes(t, files[i:i+1])
						if !strings.Contains(data, word) || !strings.Contains(data, fmt.Sprintf("update %d", i+1)) || !strings.Contains(files[i].Name, "turn-8-update-") {
							t.Fatal(data)
						}
						for j, other := range []string{"first 日本語", "second 日本語", "terminal tail"} {
							if i != j && strings.Contains(data, other) {
								t.Fatal("delta repeated other interval", data)
							}
						}
					}
					if posts(f.driver, f.conv(id), "Final consolidated activity (bounded full turn).") != 1 {
						t.Fatal("missing final identity")
					}
				}
			})
		}
	}
}

func TestActivityStreamingRestartAndReplay(t *testing.T) {
	c := &clock{t: t0}
	f := newFront(t, workspaces{}, withClock(c), func(fe *FrontEnd) {
		fe.FileDir = t.TempDir()
		fe.ProgressLogModes = map[string]activity.Mode{channel: activity.Streaming}
	})
	id, _ := f.started(t)
	f.at(t, id, 0, "turn_started", map[string]any{"turn": 9, "by": "agent"})
	f.at(t, id, 1, "tool_ended", map[string]any{"id": "a", "tool": "shell", "activity": "accepted first"})
	stop := f.showing(t)
	f.advance(t, c, 60)
	waitActivitySent(t, f, id, 1)
	stop()
	// Model an open machine turn so startup must recover without a fresh event.
	if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE threads SET state='running' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	f.at(t, id, 70, "tool_ended", map[string]any{"id": "b", "tool": "shell", "activity": "unpublished suffix"})
	c.set(t0.Add(120 * time.Second))
	stop = f.showing(t)
	waitActivitySent(t, f, id, 2)
	stop()
	files := progressFiles(f, id)
	if len(files) != 2 || strings.Contains(activityBytes(t, files[1:]), "accepted first") || !strings.Contains(activityBytes(t, files[1:]), "unpublished suffix") {
		t.Fatal("restart lost or repeated accepted suffix")
	}
	// Rewind the global reader to before the accepted second chunk. Its
	// checkpoint still wins; replay cannot manufacture a third sequence.
	var start uint64
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT min(event) FROM chat_outbox WHERE part=?`, streamActivityPart).Scan(&start); err != nil {
		t.Fatal(err)
	}
	if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE chat_cursors SET pos=? WHERE client=?`, start-2, f.fe.Name); err != nil {
		t.Fatal(err)
	}
	f.showing(t)
	f.advance(t, c, 180)
	settle()
	if len(progressFiles(f, id)) != 2 {
		t.Fatal("replay duplicated accepted chunk")
	}
	f.at(t, id, 181, "turn_ended", map[string]any{"turn": 9, "outcome": "completion", "by": "agent", "background": 0})
	f.at(t, id, 181, "text", map[string]any{"text": "restart terminal marker", "final": false})
	f.postedUntil(t, id, "restart terminal marker")
	if len(progressFiles(f, id)) != 3 {
		t.Fatal("missing consolidated file after restart")
	}
}

func TestActivityStreamBoundsAndSessionIsolation(t *testing.T) {
	start := control.Event{Pos: 10, Thread: 1, Scope: channel, Kind: "turn_started", Time: t0, Data: []byte(`{"session":2,"turn":7}`)}
	s := newActivityStream(start)
	for i := 0; i < 1000; i++ {
		raw, _ := json.Marshal(map[string]any{"session": 2, "id": "x", "tool": "shell", "activity": strings.Repeat("日本語", 8000)})
		s.take(control.Event{Pos: uint64(11 + i), Thread: 1, Kind: "tool_ended", Data: raw})
	}
	if len(s.pending) > maxTurnActivity-activityHeaderReserve || !s.Limited || !strings.Contains(s.pending, activity.Marker) || !utf8.ValidString(s.pending) {
		t.Fatalf("unbounded/missing marker: %d", len(s.pending))
	}
	for _, e := range []control.Event{
		{Pos: 11, Thread: 2, Kind: "tool_ended", Data: []byte(`{"session":2,"activity":"FOREIGN"}`)},
		{Pos: 12, Thread: 1, Kind: "tool_ended", Data: []byte(`{"session":3,"activity":"FOREIGN"}`)},
		{Pos: 13, Thread: 1, Kind: "tool_ended", Data: []byte(`{"session":2,"tool":"names only"}`)},
	} {
		fresh := newActivityStream(start)
		fresh.take(e)
		if fresh.pending != "" {
			t.Fatal("foreign or names-only detail exported")
		}
	}
}

func TestActivityStreamingRecoverySeeksAcceptedCheckpoint(t *testing.T) {
	f := newFront(t, workspaces{}, func(fe *FrontEnd) { fe.FileDir = t.TempDir() })
	id, _ := f.started(t)
	a := &activityHistoryAPI{start: 100, events: []control.Event{
		{Pos: 1, Thread: id, Kind: "tool_ended", Data: []byte(`{"session":1,"activity":"OLD"}`)},
		{Pos: 100, Thread: id, Scope: channel, Kind: "turn_started", Time: t0, Data: []byte(`{"session":1,"turn":7}`)},
		{Pos: 101, Thread: id, Kind: "tool_ended", Data: []byte(`{"session":1,"activity":"first"}`)},
		{Pos: 102, Thread: id, Kind: "tool_ended", Data: []byte(`{"session":1,"activity":"second"}`)},
	}}
	r := &reader{api: a, quiet: map[control.ThreadID]*quiet{id: {turn: 100}}}
	s := newActivityStream(a.events[1])
	s.take(a.events[2])
	rows := f.fe.streamRows(context.Background(), s, f.conv(id), t0.Add(time.Minute), true)
	if len(rows) != 1 {
		t.Fatal("missing first chunk")
	}
	if err := f.fe.Outbox.Write(context.Background(), rows...); err != nil {
		t.Fatal(err)
	}
	got := f.fe.resumeActivity(context.Background(), r, id, channel, 102)
	if got == nil || got.Sequence != 1 || !strings.Contains(got.pending, "second") || strings.Contains(got.pending, "first") || a.oldReads != 0 || len(a.after) != 1 || a.after[0] != 101 {
		t.Fatalf("unbounded/wrong recovery: %+v after=%v old=%d", got, a.after, a.oldReads)
	}
	// Tick batching itself must not subscribe at all.
	before := len(a.after)
	_ = f.fe.streamRows(context.Background(), got, f.conv(id), t0.Add(2*time.Minute), true)
	if len(a.after) != before {
		t.Fatal("tick rescanned transcript")
	}
}
