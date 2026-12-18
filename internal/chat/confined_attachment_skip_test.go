package chat

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/attachments"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/supervisor"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// handedFiles is the fake runner that also keeps every input Deliver is
// given, so a test reads the files the agent got and not only its text.
type handedFiles struct {
	*starts
	mu     sync.Mutex
	inputs []control.Input
}

func (r *handedFiles) Deliver(ctx context.Context, sid, pending int64, in control.Input) error {
	r.mu.Lock()
	r.inputs = append(r.inputs, in)
	r.mu.Unlock()
	return r.starts.Deliver(ctx, sid, pending, in)
}

func (r *handedFiles) delivered() []control.Input {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]control.Input(nil), r.inputs...)
}

// A person's files sent to a confined thread, the supervisor's own thread
// or a conversation, reach the agent as skipped files: each named, with the
// confined reason code and no path, and none is opened at the chat service.
// The input still starts a turn, and the turn finishes (#1291, #891).
func TestConfinedThreadAttachmentIsNamedAsSkipped(t *testing.T) {
	for _, kind := range []control.ThreadKind{control.KindSupervisor, control.KindConversation} {
		t.Run(string(kind), func(t *testing.T) {
			f := conversationsFront(t)
			d := &attachmentDriver{Driver: f.driver, data: []byte("must not be read")}
			f.fe.Driver = d
			f.core.Attachments = &attachments.Manager{Root: t.TempDir(), Store: f.core.Store, Driver: func(string) surface.Driver { return d }}
			r := &handedFiles{starts: f.runner}
			f.core.Runner = r
			ctx := context.Background()

			var conv surface.Conversation
			switch kind {
			case control.KindSupervisor:
				sv := &supervisor.Sessions{Core: f.core, Root: t.TempDir(), Log: f.fe.Log, Owner: "owner",
					Scopes: map[string]supervisor.Scope{channel: {Conversations: true}}}
				id, err := sv.StartOne(ctx, channel)
				if err != nil {
					t.Fatal(err)
				}
				conv = f.conv(id)
			case control.KindConversation:
				conv = surface.Conversation{Channel: channel, Thread: "talk"}
				if err := f.fe.handle(callMessage(conv, "talk-call", fake.Person(owner), "hello")); err != nil {
					t.Fatal(err)
				}
			}
			launches := f.runner.all()
			if len(launches) != 1 || !launches[0].Confined {
				t.Fatalf("launches: %+v", launches)
			}
			l := launches[0]
			if got := f.threadAt(t, conv); got != l.Thread {
				t.Fatalf("conversation %+v is thread %v, want %v", conv, got, l.Thread)
			}
			var gotKind control.ThreadKind
			if err := f.core.Store.DB.QueryRow(`SELECT kind FROM threads WHERE id = ?`, int64(l.Thread)).Scan(&gotKind); err != nil || gotKind != kind {
				t.Fatalf("thread kind %q (%v), want %q", gotKind, err, kind)
			}
			if err := f.core.Machine.Apply(ctx, l.Session, session.Input{Kind: session.AgentEvent,
				Agent: agent.Event{Seq: 1, Kind: agent.SessionReady, SessionID: "fake"}}); err != nil {
				t.Fatal(err)
			}

			files := []surface.File{{Name: "photo.png", URL: "https://cdn.example.invalid/photo"},
				{Name: "notes.txt", URL: "https://cdn.example.invalid/notes"}}
			in := surface.Inbound{Ref: surface.MessageRef{Conv: conv, ID: "confined-files"}, Author: fake.Person(owner), Text: "look", Files: files}
			if kind == control.KindConversation {
				// A conversation takes a message that calls it.
				in = callMessage(conv, "confined-files", fake.Person(owner), "look")
				in.Files = files
			}
			if err := f.fe.followUp(in); err != nil {
				t.Fatal(err)
			}
			if d.calls != 0 {
				t.Fatalf("confined attachment opened %d times", d.calls)
			}
			var copies int
			if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM input_attachments`).Scan(&copies); err != nil || copies != 0 {
				t.Fatalf("confined attachment stored %d copies (%v)", copies, err)
			}

			got := r.delivered()
			if len(got) != 1 {
				t.Fatalf("delivered %d inputs, want 1: %+v; handed %v; log %v", len(got), got, f.runner.handed(), f.log.lines())
			}
			hand := got[0]
			if len(hand.Attachments) != 0 || len(hand.Files) != len(files) {
				t.Fatalf("handed files %+v, attachments %+v; want one file per attachment", hand.Files, hand.Attachments)
			}
			const reason = "attachments for confined sessions are not enabled"
			for i, file := range hand.Files {
				if file.Name != files[i].Name || file.ReasonCode != control.SkipConfined || file.Reason != reason ||
					file.Path != "" || file.Size != 0 || file.SHA256 != "" {
					t.Fatalf("file %d: %+v, want %q skipped as %s with no path", i, file, files[i].Name, control.SkipConfined)
				}
				if line := "Attachment " + strconv.Quote(file.Name) + " skipped: " + reason; !strings.Contains(hand.Text, line) {
					t.Fatalf("handed text %q does not name %q", hand.Text, line)
				}
			}
			if !strings.Contains(hand.Text, "look") || strings.Contains(hand.Text, "cdn.example") {
				t.Fatalf("handed text: %q", hand.Text)
			}

			// The input started a turn, and the agent's end of it ends it.
			var turn int64
			if err := f.core.Store.DB.QueryRow(`SELECT id FROM turns WHERE session_id = ? AND ended_at IS NULL`, l.Session).Scan(&turn); err != nil {
				t.Fatalf("no running turn: %v", err)
			}
			if err := f.core.Machine.Apply(ctx, l.Session, session.Input{Kind: session.AgentEvent,
				Agent: agent.Event{Seq: 2, Kind: agent.TurnEnded, Status: agent.Completed}}); err != nil {
				t.Fatal(err)
			}
			var ended int
			if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM turns WHERE id = ? AND ended_at IS NOT NULL`, turn).Scan(&ended); err != nil || ended != 1 {
				t.Fatalf("turn %d did not finish (%v)", turn, err)
			}
			var state control.State
			if err := f.core.Store.DB.QueryRow(`SELECT state FROM sessions WHERE id = ?`, l.Session).Scan(&state); err != nil || state != control.Idle {
				t.Fatalf("session state %q (%v), want idle", state, err)
			}
		})
	}
}
