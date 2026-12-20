package chat

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

func TestOutsidePostMentionsOnlyTheLastPerson(t *testing.T) {
	ctx := context.Background()
	f := newFront(t, workspaces{})
	id, _ := f.started(t)
	f.setKind(t, id, control.KindSupervisor)
	if err := f.core.Machine.Apply(ctx, 1, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Kind: agent.SessionReady, Seq: 1}}); err != nil {
		t.Fatal(err)
	}
	api := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpSend | control.OpAnswer})
	if err := api.Send(ctx, id, "person", control.Input{Text: "hello", Outside: []control.OutsideText{{Kind: "message", ID: "outside"}}}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	post := func(want []string) {
		t.Helper()
		text := "@owner @hook"
		pos := f.event(t, id, "text", map[string]any{"text": text, "final": true})
		got, _, err := f.fe.svPost(ctx, &reader{}, control.Event{Thread: id, Pos: pos}, svThread{sv: true, scope: channel}, false, text)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("mentions %v, %v; want %v", got, err, want)
		}
	}
	post([]string{owner})
	// A person's answer during a wake turn must count too; a wake's own
	// daemon-written input must not replace the last person.
	if _, err := f.core.Store.DB.Exec(`UPDATE turns SET trigger = 'hataori-wake-first'`); err != nil {
		t.Fatal(err)
	}
	if err := f.core.Machine.Apply(ctx, 1, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Kind: agent.Request, Seq: 2, Request: &agent.RequestInfo{ID: "q", Text: "Which?"}}}); err != nil {
		t.Fatal(err)
	}
	other := f.core.As(control.Caller{Principal: "hook", Scopes: []string{channel}, May: control.OpAnswer})
	if err := other.Answer(ctx, session.RequestHandle(1, "q"), control.Answer{Text: "this"}); err != nil {
		t.Fatal(err)
	}
	post([]string{hook})
}

// The mark limits whom a wake's final answer mentions, not whether the
// scope's report posts it: an answer naming someone other than the last
// person still counts as naming a person.
func TestOutsideAnswerNamingAnotherPersonIsReported(t *testing.T) {
	for _, report := range []string{"needed", "digest"} {
		t.Run(report, func(t *testing.T) {
			ctx := context.Background()
			f := newFront(t, workspaces{}, func(fe *FrontEnd) {
				fe.Supervisors = map[string]Posts{channel: {Report: report}}
			})
			id, _ := f.started(t)
			f.setKind(t, id, control.KindSupervisor)
			if err := f.core.Machine.Apply(ctx, 1, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Kind: agent.SessionReady, Seq: 1}}); err != nil {
				t.Fatal(err)
			}
			api := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpSend})
			if err := api.Send(ctx, id, "person", control.Input{Text: "hello", Outside: []control.OutsideText{{Kind: "message", ID: "outside"}}}, control.Refuse); err != nil {
				t.Fatal(err)
			}
			for _, c := range []struct {
				text     string
				mentions []string
				posted   bool
			}{
				{"@hook please review", nil, true},
				{"@owner @hook please review", []string{owner}, true},
				{"all quiet", nil, false},
			} {
				r := &reader{}
				pos := f.event(t, id, "text", map[string]any{"text": c.text, "final": true})
				got, posted, err := f.fe.svPost(ctx, r, control.Event{Thread: id, Pos: pos}, svThread{sv: true, scope: channel}, true, c.text)
				if err != nil || posted != c.posted || !reflect.DeepEqual(got, c.mentions) {
					t.Fatalf("%q: mentions %v posted %v, %v; want %v %v", c.text, got, posted, err, c.mentions, c.posted)
				}
				if held := len(r.held) == 1; held != (report == "digest" && !c.posted) || len(r.held) > 1 {
					t.Fatalf("%q: held %+v", c.text, r.held)
				}
			}
		})
	}
}

func TestOutsideRequestsShowProvenance(t *testing.T) {
	line := store.OutsideLine([]control.OutsideText{{Kind: "message", ID: "source-message"}})
	text := (&FrontEnd{}).proposalText("", eventData{Number: 3, Action: "send", Target: 4, Text: "do it", Outside: []control.OutsideText{{Kind: "message", ID: "source-message"}}})
	if !strings.HasPrefix(text, line+"\n") || !strings.Contains(text, "send to thread 4") {
		t.Fatalf("proposal omitted mark or text: %s", text)
	}
}

func TestOutsidePendingPostAndQuietMentionsAreRechecked(t *testing.T) {
	ctx := context.Background()
	f := newFront(t, workspaces{})
	id, _ := f.started(t)
	f.setKind(t, id, control.KindSupervisor)
	if err := f.core.Machine.Apply(ctx, 1, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Kind: agent.SessionReady, Seq: 1}}); err != nil {
		t.Fatal(err)
	}
	api := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpSend})
	if err := api.Send(ctx, id, "person", control.Input{Text: "hello"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	pos := f.event(t, id, "text", map[string]any{"text": "@owner @hook", "final": true})
	encoded, err := encode(Row{Event: pos, Message: surface.Message{Text: "@owner @hook", Notify: []string{owner, hook}}})
	if err != nil {
		t.Fatal(err)
	}
	// Both the serialized post and quiet-hour records were made before
	// outside text arrived during this same still-open turn.
	if err := f.core.Store.Update(ctx, func(tx *store.Tx) error {
		for _, name := range []string{"owner", "hook"} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO chat_named (client, thread, end_at, name, times, pos) VALUES ('chat', ?, 1, ?, 1, ?)`, int64(id), name, pos); err != nil {
				return err
			}
		}
		return store.MarkConversation(ctx, tx, id, "", []control.OutsideText{{Kind: "message", ID: "late-outside"}})
	}); err != nil {
		t.Fatal(err)
	}
	driver := fake.New()
	o := &Outbox{Store: f.core.Store, Client: "chat", Driver: driver, People: testPeople(), Log: f.fe.Log}
	conv := surface.Conversation{Channel: channel, Thread: "replayed"}
	if got := o.send(ctx, conv, pending{event: pos, message: encoded}); got != posted {
		t.Fatalf("replay outcome: %v", got)
	}
	calls := driver.Calls(conv)
	if len(calls) != 1 || !reflect.DeepEqual(calls[0].Message.Notify, []string{owner}) {
		t.Fatalf("stale serialized mentions replayed: %+v", calls)
	}
	limited, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	if err := f.core.Store.Update(limited, func(tx *store.Tx) error {
		ends, err := f.fe.dueQuietEnds(limited, tx, 2, 0)
		if err != nil {
			return err
		}
		if len(ends) != 1 || !reflect.DeepEqual(ends[0].notify, []string{owner}) {
			t.Fatalf("stale quiet-hour mentions replayed: %+v", ends)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestQuietEndMentionsEachNameByItsOwnTurn: the end-of-quiet-hours post
// checks each mention against the turn that named it, not against the
// newest one (#2016).
func TestQuietEndMentionsEachNameByItsOwnTurn(t *testing.T) {
	ctx := context.Background()
	f := newFront(t, workspaces{})
	id, _ := f.started(t)
	f.setKind(t, id, control.KindSupervisor)
	if err := f.core.Machine.Apply(ctx, 1, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Kind: agent.SessionReady, Seq: 1}}); err != nil {
		t.Fatal(err)
	}
	api := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpSend})
	if err := api.Send(ctx, id, "first", control.Input{Text: "first"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	// An unmarked turn names hook.
	first := f.event(t, id, "text", map[string]any{"text": "@hook", "final": true})
	var seq uint64
	if err := f.core.Store.DB.QueryRow(`SELECT last_seq FROM sessions WHERE id = 1`).Scan(&seq); err != nil {
		t.Fatal(err)
	}
	if err := f.core.Machine.Apply(ctx, 1, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: seq + 1, Kind: agent.TurnEnded, Status: agent.Completed}}); err != nil {
		t.Fatal(err)
	}
	if err := api.Send(ctx, id, "second", control.Input{Text: "second"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	// The next turn, whose last person is owner, names owner and grace.
	second := f.event(t, id, "text", map[string]any{"text": "@owner @grace", "final": true})
	if err := f.core.Store.Update(ctx, func(tx *store.Tx) error {
		for name, pos := range map[string]uint64{"hook": first, "owner": second, "grace": second} {
			if _, err := tx.ExecContext(ctx, `INSERT INTO chat_named (client, thread, end_at, name, times, pos) VALUES ('chat', ?, 1, ?, 1, ?)`, int64(id), name, pos); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	end := func() dueQuietEnd {
		t.Helper()
		var ends []dueQuietEnd
		if err := f.core.Store.Update(ctx, func(tx *store.Tx) (err error) {
			ends, err = f.fe.dueQuietEnds(ctx, tx, 2, 0)
			return err
		}); err != nil || len(ends) != 1 {
			t.Fatalf("quiet ends %+v, %v", ends, err)
		}
		return ends[0]
	}
	deliver := func(q dueQuietEnd, want []string) {
		t.Helper()
		encoded, err := encode(Row{Event: q.pos, Part: quietEndPart, Message: surface.Message{Text: q.text, Notify: q.notify}, notifyAt: q.notifyAt})
		if err != nil {
			t.Fatal(err)
		}
		driver := fake.New()
		o := &Outbox{Store: f.core.Store, Client: "chat", Driver: driver, People: testPeople(), Log: f.fe.Log}
		conv := surface.Conversation{Channel: channel, Thread: "quiet-end"}
		if got := o.send(ctx, conv, pending{event: q.pos, part: quietEndPart, message: encoded}); got != posted {
			t.Fatalf("outcome: %v", got)
		}
		calls := driver.Calls(conv)
		if len(calls) != 1 || !reflect.DeepEqual(calls[0].Message.Notify, want) {
			t.Fatalf("mentions %+v; want %v", calls, want)
		}
	}
	// Written while the second turn was unmarked, then the turn is marked
	// before the post is sent: grace is no longer mentioned, hook still is.
	before := end()
	if !reflect.DeepEqual(before.notify, []string{outsider, hook, owner}) {
		t.Fatalf("unmarked mentions %v", before.notify)
	}
	if err := f.core.Store.Update(ctx, func(tx *store.Tx) error {
		return store.MarkConversation(ctx, tx, id, "", []control.OutsideText{{Kind: "message", ID: "late-outside"}})
	}); err != nil {
		t.Fatal(err)
	}
	deliver(before, []string{hook, owner})
	// Written after the turn was marked: the same.
	deliver(end(), []string{hook, owner})
}
