package chat

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/activity"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

func TestActivityStreamingConfinedAndRevoked(t *testing.T) {
	for _, kind := range []control.ThreadKind{control.KindSupervisor, control.KindConversation, control.KindLookup} {
		t.Run(string(kind), func(t *testing.T) {
			c := &clock{t: t0}
			dir := filepath.Join(t.TempDir(), "absent")
			f := newFront(t, workspaces{}, withClock(c), func(fe *FrontEnd) {
				fe.FileDir = dir
				fe.ProgressLogModes = map[string]activity.Mode{channel: activity.Streaming}
			})
			id, _ := f.started(t)
			f.setKind(t, id, kind)
			f.at(t, id, 0, "turn_started", map[string]any{"turn": 1, "by": "agent"})
			f.at(t, id, 1, "tool_ended", map[string]any{"id": "x", "tool": "shell", "activity": "confined visible data"})
			f.showing(t)
			f.advance(t, c, 60)
			settle()
			ended(f, t, id, 1, "failure", "interrupted")
			f.advance(t, c, 61)
			settle()
			var n int
			f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM chat_outbox WHERE part>=? AND part<?`, streamActivityPart, activityPart+maxActivityFiles).Scan(&n)
			if n != 0 {
				t.Fatal("confined attachment or notice")
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatal("confined artifacts created")
			}
		})
	}
	t.Run("unlink", func(t *testing.T) {
		f := newFront(t, workspaces{}, func(fe *FrontEnd) {
			fe.FileDir = t.TempDir()
			fe.ProgressLogModes = map[string]activity.Mode{channel: activity.Streaming}
		})
		id, _ := f.started(t)
		s := newActivityStream(control.Event{Thread: id, Pos: 100, Scope: channel, Kind: "turn_started", Time: t0, Data: []byte(`{"session":1,"turn":9}`)})
		s.take(control.Event{Thread: id, Pos: 101, Kind: "tool_ended", Data: []byte(`{"session":1,"activity":"revoked"}`)})
		r := &reader{activity: map[control.ThreadID]*activityStream{id: s}}
		if _, err := f.fe.Outbox.Store.DB.Exec(`DELETE FROM links WHERE thread_id=?`, id); err != nil {
			t.Fatal(err)
		}
		if rows := f.fe.streamTick(context.Background(), r, t0.Add(time.Minute)); len(rows) != 0 || len(r.activity) != 0 {
			t.Fatal("revoked link retained publication state")
		}
	})
	t.Run("lookup-failure", func(t *testing.T) {
		f := newFront(t, workspaces{}, func(fe *FrontEnd) {
			fe.FileDir = filepath.Join(t.TempDir(), "absent")
			fe.ProgressLogModes = map[string]activity.Mode{channel: activity.Streaming}
		})
		id, _ := f.started(t)
		f.fe.Outbox.Store.DB.Close()
		r := &reader{}
		if rows := f.fe.streamEvent(context.Background(), r, control.Event{Thread: id, Scope: channel, Pos: 1, Kind: "turn_started", Data: []byte(`{"session":1,"turn":1}`)}, surface.Conversation{}); len(rows) != 0 || len(r.activity) != 0 {
			t.Fatal("lookup failure did not fail closed")
		}
		if _, err := os.Stat(f.fe.FileDir); !os.IsNotExist(err) {
			t.Fatal("lookup failure created artifacts")
		}
	})
}

func TestActivityStreamingRoutesInterleavedTurnsAndServiceBounds(t *testing.T) {
	c := &clock{t: t0}
	f := newFront(t, workspaces{}, withClock(c), func(fe *FrontEnd) {
		fe.FileDir = t.TempDir()
		fe.ProgressLogModes = map[string]activity.Mode{channel: activity.Streaming}
	})
	first, _ := f.started(t)
	f.deliver(chanConv, fake.Webhook(hook), "!go repo:https://example.com/s.git second")
	ths := f.threads()
	if len(ths) != 2 {
		t.Fatal("missing second thread")
	}
	second := f.threadAt(t, ths[1].Opened)
	linked := f.secondLink(t, first, "extra-link")
	lim := fake.DefaultLimits
	lim.MaxFiles = 2
	lim.MaxFileBytes = 80
	f.driver.SetLimits(lim)
	for _, id := range []control.ThreadID{first, second} {
		f.at(t, id, 0, "turn_started", map[string]any{"turn": 7, "by": "agent"})
	}
	f.at(t, second, 1, "tool_ended", map[string]any{"id": "b", "tool": "shell", "activity": strings.Repeat("SECOND 日本語\n", 100)})
	f.at(t, first, 2, "tool_ended", map[string]any{"id": "a", "tool": "shell", "activity": strings.Repeat("FIRST 日本語\n", 100)})
	f.showing(t)
	f.advance(t, c, 60)
	waitActivitySent(t, f, first, 4)
	waitActivitySent(t, f, second, 4)
	waitFor(t, "second authorized link", func() bool { return len(f.driver.Calls(linked)) >= 4 })
	for _, tc := range []struct {
		conv       surface.Conversation
		own, other string
	}{{f.conv(first), "FIRST", "SECOND"}, {linked, "FIRST", "SECOND"}, {f.conv(second), "SECOND", "FIRST"}} {
		var files []surface.File
		for _, call := range f.driver.Calls(tc.conv) {
			if len(call.Message.Files) > 2 {
				t.Fatal("service file count exceeded")
			}
			files = append(files, call.Message.Files...)
		}
		if len(files) != 8 {
			t.Fatalf("files=%d", len(files))
		}
		for _, file := range files {
			st, err := os.Stat(file.Path)
			if err != nil || st.Size() > 80 {
				t.Fatal("service bytes exceeded")
			}
		}
		text := activityBytes(t, files)
		if !strings.Contains(text, tc.own) || strings.Contains(text, tc.other) || !strings.HasSuffix(text, activity.Marker) {
			t.Fatal(text)
		}
	}
	if len(f.driver.Calls(surface.Conversation{Channel: channel, Thread: "unlinked"})) != 0 {
		t.Fatal("unlinked output")
	}
}

// Fail the first chunk once. Later activity waits, while ordinary replies can
// pass; retry retains both the checkpoint and each surface idempotency key.
func TestActivityStreamingRetryOrdersFilesWithoutHoldingReplies(t *testing.T) {
	ctx := context.Background()
	conv := surface.Conversation{Channel: "c1", Thread: "a"}
	st := newThread(t, t.TempDir(), map[string][]surface.Conversation{"chat": {conv}})
	d := newFlaky()
	var mu sync.Mutex
	failed := false
	d.setFail(func(_ surface.Conversation, m surface.Message) bool {
		mu.Lock()
		defer mu.Unlock()
		if m.Text == "chunk one" && !failed {
			failed = true
			return true
		}
		return false
	})
	o := &Outbox{Store: st, Client: "chat", Driver: d, Retry: 100 * time.Millisecond}
	cp := &activityCheckpoint{Start: 1, Thread: 1, Session: 1, Turn: 1, Through: 1, Sequence: 1, At: t0}
	one := row(1, streamActivityPart, conv, "chunk one")
	one.Decoration = true
	one.activity = cp
	two := row(2, streamActivityPart, conv, "chunk two")
	two.Decoration = true
	two.activity = cp
	final := row(3, activityPart, conv, "final copy")
	final.Decoration = true
	final.activity = cp
	if err := o.Write(ctx, one, two, final, row(4, 0, conv, "ordinary reply")); err != nil {
		t.Fatal(err)
	}
	run(t, o)
	waitFor(t, "all ordered files and ordinary reply", func() bool { _, ok, _ := o.Sent(ctx, 3, activityPart); return ok })
	var order []string
	for _, call := range d.Calls(conv) {
		order = append(order, call.Message.Text)
	}
	// The failed attempt itself is absent from fake.Driver's successful calls.
	if strings.Join(order, "|") != "ordinary reply|chunk one|chunk two|final copy" {
		t.Fatalf("order=%v", order)
	}
}

type activityDeadlineDriver struct {
	surface.Driver
	deadline time.Time
}

func (d *activityDeadlineDriver) Post(ctx context.Context, _ surface.Conversation, _ string, _ surface.Message) (surface.MessageRef, error) {
	d.deadline, _ = ctx.Deadline()
	return surface.MessageRef{}, errors.New("slow service")
}
func TestActivityUploadDeadlineIsOptionalOnly(t *testing.T) {
	d := &activityDeadlineDriver{}
	o := &Outbox{Driver: d}
	for _, part := range []int{streamActivityPart, activityPart, 0} {
		before := time.Now()
		o.postActivity(context.Background(), surface.Conversation{}, "key", surface.Message{}, part)
		if part == 0 {
			if !d.deadline.IsZero() {
				t.Fatal("ordinary post policy changed")
			}
		} else if d.deadline.Before(before.Add(9*time.Second)) || d.deadline.After(before.Add(11*time.Second)) {
			t.Fatal("activity upload lacks finite deadline")
		}
	}
}

func TestActivityStreamingCheckpointSurvivesStoreReopen(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	conv := surface.Conversation{Channel: "c1", Thread: "a"}
	st := newThread(t, root, map[string][]surface.Conversation{"chat": {conv}})
	d := fake.New()
	o := &Outbox{Store: st, Client: "chat", Driver: d}
	cp := &activityCheckpoint{Start: 1, Thread: 1, Session: 2, Turn: 3, Through: 11, Sequence: 4, Used: 1234, At: t0, Limited: true}
	r := row(11, streamActivityPart, conv, "immutable retained chunk")
	r.Decoration = true
	r.activity = cp
	if err := o.Write(ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st = openStore(t, root)
	t.Cleanup(func() { st.Close() })
	o = &Outbox{Store: st, Client: "chat", Driver: d}
	f := &FrontEnd{Name: "chat", Outbox: o}
	got, err := f.savedActivity(ctx, 1, 1)
	if err != nil || got == nil || *got != *cp {
		t.Fatalf("checkpoint lost: %+v %v", got, err)
	}
	if err := o.Write(ctx, r); err != nil {
		t.Fatal(err)
	}
	run(t, o)
	waitFor(t, "reopened pending chunk", func() bool { _, ok, _ := o.Sent(ctx, 11, streamActivityPart); return ok })
	if len(d.Calls(conv)) != 1 {
		t.Fatal("pending chunk duplicated")
	}
}

func TestActivityModesPreserveStopAuthority(t *testing.T) {
	for _, mode := range []activity.Mode{activity.Streaming, activity.FinalOnly, activity.Off} {
		t.Run(string(mode), func(t *testing.T) {
			f := newFront(t, workspaces{}, func(fe *FrontEnd) { fe.ProgressLogModes = map[string]activity.Mode{channel: mode} })
			id := f.runningThread(t)
			var start uint64
			if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT max(pos) FROM events WHERE thread_id=? AND kind='turn_started'`, id).Scan(&start); err != nil {
				t.Fatal(err)
			}
			token := stopChoice(id, start).Token
			press := surface.Selection{Ref: surface.MessageRef{Conv: f.conv(id), ID: "line"}, Author: fake.Person(owner), Token: token, Tokens: []string{token}}
			f.fe.Choice(press)
			f.fe.Choice(press)
			f.runner.mu.Lock()
			stops := f.runner.stops
			f.runner.mu.Unlock()
			if stops != 1 {
				t.Fatalf("stop applied %d times", stops)
			}
		})
	}
}
