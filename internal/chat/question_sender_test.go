package chat

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// This fixture uses only a temporary store, fake surface and fake runner.
func questionSenderFixture(t *testing.T) (*front, core.Launch, surface.Conversation, surface.MessageRef, string) {
	t.Helper()
	f := conversationsFront(t)
	conv := surface.Conversation{Channel: channel, Thread: "existing"}
	if err := f.fe.handle(callMessage(conv, "start", fake.Person(owner), "hello")); err != nil {
		t.Fatal(err)
	}
	l := f.runner.all()[0]
	if err := f.core.Machine.Apply(t.Context(), l.Session, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 1, Kind: agent.SessionReady, SessionID: "chat"}}); err != nil {
		t.Fatal(err)
	}
	if err := f.fe.handle(callMessage(conv, "prime", fake.Person(owner), "prime")); err != nil {
		t.Fatal(err)
	}
	if err := f.core.Machine.Apply(t.Context(), l.Session, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 2, Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "sender question?"}}}); err != nil {
		t.Fatal(err)
	}
	var pos int64
	if err := f.core.Store.DB.QueryRow(`SELECT max(pos) FROM events WHERE kind='request'`).Scan(&pos); err != nil {
		t.Fatal(err)
	}
	f.showing(t)
	q := postedSenderQuestion(t, f, conv)
	return f, l, conv, q, fmt.Sprintf("answer:%s:question:%d", session.RequestHandle(l.Session, "q1"), pos)
}

func postedSenderQuestion(t *testing.T, f *front, conv surface.Conversation) surface.MessageRef {
	t.Helper()
	var q surface.MessageRef
	waitFor(t, "sender question post", func() bool {
		for _, c := range f.driver.Calls(conv) {
			if c.Op == fake.OpPost && strings.Contains(c.Message.Text, "sender question?") {
				q = c.Ref
				return true
			}
		}
		return false
	})
	return q
}

func senderReply(f *front, q surface.MessageRef, who, text string) surface.Inbound {
	in := f.driver.Inject(q.Conv, fake.Person(who), text)
	in.ReplyTo = &q
	return in
}

func assertQuestionSender(t *testing.T, f *front, key string, in surface.Inbound) {
	t.Helper()
	s, ok, err := f.fe.senderOf(t.Context(), key)
	if err != nil || !ok || s.msg != in.Ref || s.ping != in.Author.ID {
		t.Fatalf("sender=%+v exists=%t err=%v; want accepted message %v by %s", s, ok, err, in.Ref, in.Author.ID)
	}
}

func TestQuestionReplySenderBelongsToAcceptedMessage(t *testing.T) {
	f, l, conv, q, key := questionSenderFixture(t)
	gate := &questionInputGate{blocked: true}
	f.core.Hooks = gate
	a := senderReply(f, q, owner, "rejected A")
	if err := f.fe.handle(a); err != nil {
		t.Fatal(err)
	}
	gate.blocked = false
	b := senderReply(f, q, hook, "accepted B")
	if err := f.fe.handle(b); err != nil {
		t.Fatal(err)
	}
	assertQuestionSender(t, f, key, b)
	if err := f.fe.handle(a); err != nil {
		t.Fatal(err)
	}
	assertQuestionSender(t, f, key, b)
	if len(gate.calls) != 2 || strings.Join(f.runner.handed(), ";") != "deliver prime;answer q1 accepted B" {
		t.Fatalf("gate=%d delivered=%v", len(gate.calls), f.runner.handed())
	}
	if err := f.core.Machine.Apply(t.Context(), l.Session, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 3, Kind: agent.TurnEnded, Status: agent.Failed}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "accepted reply lamp and ping", func() bool {
		working, failed, ping := false, false, false
		for _, c := range f.driver.Calls(conv) {
			if c.Op == fake.OpSetStatus && c.Ref == b.Ref {
				working = working || c.Status == surface.Working
				failed = failed || c.Status == surface.Failed
			}
			if c.Op == fake.OpPost && slices.Contains(c.Message.Notify, hook) && c.Message.ReplyTo != nil && *c.Message.ReplyTo == b.Ref {
				ping = true
			}
		}
		return working && failed && ping
	})
	for _, c := range f.driver.Calls(conv) {
		if c.Op == fake.OpSetStatus && c.Ref == a.Ref {
			t.Fatalf("rejected reply decorated: %+v", c)
		}
	}
}

type concurrentSenderGate struct {
	entered, release chan struct{}
	stop             bool
	calls            atomic.Int32
}

func (g *concurrentSenderGate) Run(_ context.Context, c control.HookCall) control.HookResult {
	if g.calls.Add(1) == 1 {
		close(g.entered)
		<-g.release
		return control.HookResult{Stopped: g.stop, By: "policy"}
	}
	return control.HookResult{}
}

func TestQuestionReplySenderSerializesAcrossDisplayLinks(t *testing.T) {
	for _, stop := range []bool{false, true} {
		t.Run(fmt.Sprintf("stop-first=%t", stop), func(t *testing.T) {
			f, l, _, q, key := questionSenderFixture(t)
			other := surface.Conversation{Channel: channel, Thread: "linked"}
			api := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpRead | control.OpSend})
			if _, err := api.Link(t.Context(), l.Thread, control.LinkRef{Client: "chat", Channel: other.Channel, Thread: other.Thread}); err != nil {
				t.Fatal(err)
			}
			var event uint64
			if err := f.core.Store.DB.QueryRow(`SELECT max(pos) FROM events WHERE kind='request'`).Scan(&event); err != nil {
				t.Fatal(err)
			}
			if err := f.fe.Outbox.Write(t.Context(), Row{Event: event, Conv: other, Message: surface.Message{Text: "sender question?"}}); err != nil {
				t.Fatal(err)
			}
			q2 := postedSenderQuestion(t, f, other)
			gate := &concurrentSenderGate{entered: make(chan struct{}), release: make(chan struct{}), stop: stop}
			defer func() {
				select {
				case <-gate.release:
				default:
					close(gate.release)
				}
			}()
			f.core.Hooks = gate
			a, b := senderReply(f, q, owner, "A"), senderReply(f, q2, hook, "B")
			bChecked := make(chan struct{})
			check := f.fe.CheckCall
			f.fe.CheckCall = func(scope, from string) error {
				err := check(scope, from)
				if from == "chat:"+hook {
					close(bChecked)
				}
				return err
			}
			done := make(chan error, 2)
			go func() { done <- f.fe.handle(a) }()
			<-gate.entered
			go func() { done <- f.fe.handle(b) }()
			<-bChecked
			select {
			case err := <-done:
				t.Fatalf("reply returned before first gate released: %v", err)
			case <-time.After(50 * time.Millisecond):
			}
			close(gate.release)
			for i := 0; i < 2; i++ {
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}
			accepted := a
			if stop {
				accepted = b
			}
			assertQuestionSender(t, f, key, accepted)
			if got := strings.Join(f.runner.handed(), ";"); got != "deliver prime;answer q1 "+accepted.Text {
				t.Fatalf("delivered=%s", got)
			}
		})
	}
}

type questionSenderHook func(control.HookCall) control.HookResult

func (g questionSenderHook) Run(_ context.Context, c control.HookCall) control.HookResult {
	return g(c)
}

// Confined sessions must remain local. Exercise the typed-answer helper's
// held receipt contract using a separate ordinary remote session and the real
// core admission/replay API; no host, process or connection is started.
func TestQuestionReplySenderKeepsHeldReceiptAcrossRetryAndRecovery(t *testing.T) {
	for _, otherClient := range []bool{false, true} {
		t.Run(fmt.Sprintf("other-client=%t", otherClient), func(t *testing.T) {
			f := newFront(t, workspaces{})
			f.core.People = people.New([]people.Person{
				{Name: "owner", IDs: []string{"chat:" + owner, "other:" + owner}},
				{Name: "hook", IDs: []string{"chat:" + hook, "other:" + hook}},
			}, "owner", map[string][]string{channel: {"hook"}})
			st := f.core.Store
			if err := st.SyncMachines(t.Context(), []store.MachineBinding{{Key: "remote", SSH: "fixture", Root: "/fixture"}}); err != nil {
				t.Fatal(err)
			}
			if _, err := st.DB.Exec(`INSERT INTO threads(id,scope,key,started_by,state,kind,machine,created_at,updated_at) VALUES(1,?,'sender','owner','idle','ordinary','remote',0,0)`, channel); err != nil {
				t.Fatal(err)
			}
			if _, err := st.DB.Exec(`INSERT INTO sessions(id,thread_id,agent,state,agent_session_id,first_input,created_at,updated_at) VALUES(1,1,'agent','idle','fixture','',0,0)`); err != nil {
				t.Fatal(err)
			}
			if _, err := st.DB.Exec(`INSERT INTO session_machine_runs(session_id,machine,run,workspace,agent_config,phase) VALUES(1,'remote','fixture','handle','default','running')`); err != nil {
				t.Fatal(err)
			}
			conv := surface.Conversation{Channel: channel, Thread: "held"}
			if _, err := st.DB.Exec(`INSERT INTO links(thread_id,client,channel,thread,made_by,created_at,opened) VALUES(1,'chat',?,?,'owner',0,0)`, channel, conv.Thread); err != nil {
				t.Fatal(err)
			}
			for _, in := range []session.Input{
				{Kind: session.Send, Key: "prime", Principal: "owner"},
				{Kind: session.AgentEvent, Agent: agent.Event{Seq: 1, Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "held question?"}}},
			} {
				if err := f.core.Machine.Apply(t.Context(), 1, in); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := st.ObserveConnection(t.Context(), "remote", false, "", "transport", false, time.Millisecond, time.Now().Add(-time.Second)); err != nil {
				t.Fatal(err)
			}
			var ready atomic.Bool
			f.core.Away = &core.MachineAway{
				Status: func(context.Context, string) (control.MachineAvailability, error) {
					state := "unavailable"
					if ready.Load() {
						state = "ready"
					}
					return control.MachineAvailability{State: state}, nil
				},
				Caller: func(_ context.Context, old control.Caller, scope, _ string) (control.Caller, error) {
					return control.Caller{Principal: old.Principal, From: old.From, Scopes: []string{scope}, May: control.OpAnswer}, nil
				},
			}
			var pos int64
			if err := st.DB.QueryRow(`SELECT max(pos) FROM events WHERE kind='request'`).Scan(&pos); err != nil {
				t.Fatal(err)
			}
			q := questionReply{request: session.RequestHandle(1, "q1"), position: pos}
			key := fmt.Sprintf("answer:%s:question:%d", q.request, pos)
			ref := surface.MessageRef{Conv: conv, ID: "question"}
			a, b := senderReply(f, ref, owner, "A"), senderReply(f, ref, hook, "B")
			var calls atomic.Int32
			entered, release := make(chan struct{}), make(chan struct{})
			defer func() {
				select {
				case <-release:
				default:
					close(release)
				}
			}()
			f.core.Hooks = questionSenderHook(func(control.HookCall) control.HookResult {
				switch calls.Add(1) {
				case 1:
					return control.HookResult{Stopped: true, By: "policy"}
				case 2:
					close(entered)
					<-release
				}
				return control.HookResult{}
			})
			answer := func(fe *FrontEnd, in surface.Inbound) error {
				api := f.core.As(control.Caller{From: fe.Name + ":" + in.Author.ID, Scopes: []string{channel}, May: control.OpAnswer})
				return fe.answerQuestionInput(t.Context(), api.(control.QuestionInputAnswerer), 1, q, in)
			}
			if err := answer(f.fe, a); !errors.Is(err, control.ErrStopped) {
				t.Fatalf("hook refusal: %v", err)
			}
			if _, ok, err := f.fe.senderOf(t.Context(), key); err != nil || ok {
				t.Fatalf("refused reservation remains: exists=%t err=%v", ok, err)
			}
			fresh := &FrontEnd{Name: f.fe.Name, Outbox: f.fe.Outbox}
			if otherClient {
				fresh.Name = "other"
				// A supervisor guest can reach core authorization after read-only lookup.
				// Its abandoned pre-admission sender must not survive another client's
				// later accepted answer.
				guest := senderReply(f, ref, "guest", "unauthorized")
				if err := answer(fresh, guest); !errors.Is(err, control.ErrForbidden) {
					t.Fatalf("guest answer: %v", err)
				}
			}
			done := make(chan error, 2)
			go func() { done <- answer(f.fe, b) }()
			<-entered
			started := make(chan struct{})
			go func() { close(started); done <- answer(fresh, a) }()
			<-started
			select {
			case err := <-done:
				t.Fatalf("parallel retry returned before accepted hook: %v", err)
			case <-time.After(50 * time.Millisecond):
			}
			close(release)
			for i := 0; i < 2; i++ {
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}
			assertQuestionSender(t, f, key, b)
			if otherClient {
				if _, ok, err := fresh.senderOf(t.Context(), key); err != nil || ok {
					t.Fatalf("rejected other-client sender remains: exists=%t err=%v", ok, err)
				}
			}
			for _, in := range []surface.Inbound{b, a, senderReply(f, ref, owner, "C")} {
				if err := answer(fresh, in); err != nil {
					t.Fatal(err)
				}
				assertQuestionSender(t, f, key, b)
				if otherClient {
					if _, ok, err := fresh.senderOf(t.Context(), key); err != nil || ok {
						t.Fatalf("rejected other-client sender remains: exists=%t err=%v", ok, err)
					}
				}
			}
			var receipts int
			if err := st.DB.QueryRow(`SELECT count(*) FROM machine_held_actions`).Scan(&receipts); err != nil || receipts != 1 {
				t.Fatalf("receipts=%d err=%v", receipts, err)
			}
			ready.Store(true)
			for i := 0; i < 2; i++ {
				if err := f.core.DispatchHeld(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			if calls.Load() != 2 || strings.Join(f.runner.handed(), ";") != "answer q1 B" {
				t.Fatalf("gates=%d delivered=%v", calls.Load(), f.runner.handed())
			}
			assertQuestionSender(t, f, key, b)
			if otherClient {
				if _, ok, err := fresh.senderOf(t.Context(), key); err != nil || ok {
					t.Fatalf("rejected other-client sender remains: exists=%t err=%v", ok, err)
				}
			}
			var from string
			if err := st.DB.QueryRow(`SELECT from_id FROM turns WHERE trigger=?`, key).Scan(&from); err != nil || from != "chat:"+hook {
				t.Fatalf("accepted turn from=%s err=%v", from, err)
			}

		})
	}
}

// Sender attribution also identifies a message already given as input. An
// edit of that same accepted reply must never execute a text command.
func TestQuestionReplySenderKeepsSourceMessageIdentityOnEdit(t *testing.T) {
	f, _, _, q, _ := questionSenderFixture(t)
	in := senderReply(f, q, owner, "accepted answer")
	if err := f.fe.handle(in); err != nil {
		t.Fatal(err)
	}
	in.Text = "!go stop"
	if err := f.fe.handle(in); err != nil {
		t.Fatal(err)
	}
	f.runner.mu.Lock()
	stops := f.runner.stops
	f.runner.mu.Unlock()
	if stops != 0 {
		t.Fatalf("an edited accepted reply ran a stop command: stops=%d", stops)
	}
	if got := strings.Join(f.runner.handed(), ";"); got != "deliver prime;answer q1 accepted answer" {
		t.Fatalf("edited reply changed accepted input: %s", got)
	}
}
