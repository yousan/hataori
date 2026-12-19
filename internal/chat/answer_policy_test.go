package chat

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// Masks, in input order: plain=1, call=2, others-only=4, both=8.
// Each operator key is exercised both ways through the real front end,
// against all five locations. Other keys retain their documented defaults.
func TestSupervisorAnswerPolicyMatrix(t *testing.T) {
	keys := []string{"require_mention", "require_mention_in_threads", "require_mention_in_own_threads", "ignore_other_mentions", "private_threads"}
	for _, key := range keys {
		for _, value := range []bool{false, true} {
			for _, place := range []string{"channel", "existing", "opened", "own", "private"} {
				t.Run(fmt.Sprintf("%s/%t/%s", key, value, place), func(t *testing.T) {
					f := conversationsFront(t)
					p := f.fe.answerPolicy(channel)
					switch key {
					case "require_mention":
						p.RequireMention = value
					case "require_mention_in_threads":
						p.RequireMentionInThreads = value
					case "require_mention_in_own_threads":
						p.RequireMentionInOwnThreads = value
					case "ignore_other_mentions":
						p.IgnoreOtherMentions = value
					case "private_threads":
						p.PrivateThreads = value
					}
					conv := chanConv
					if place != "channel" {
						conv = surface.Conversation{Channel: channel, Thread: "there"}
						seed := callMessage(conv, "seed", fake.Person(owner), "seed")
						if place == "opened" || place == "own" {
							seed.Ref.Conv = chanConv
						}
						if err := f.fe.handle(seed); err != nil {
							t.Fatal(err)
						}
						launch := f.runner.all()[0]
						if err := f.core.Machine.Apply(context.Background(), launch.Session, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 1, Kind: agent.SessionReady, SessionID: "seed"}}); err != nil {
							t.Fatal(err)
						}
						if place == "opened" || place == "own" {
							conv = f.threads()[0].Opened
						}
						if place == "own" {
							f.setKind(t, launch.Thread, control.KindSupervisor)
						}
						if place == "private" {
							f.driver.SetPrivate(conv, true)
						}
					}
					f.fe.AnswerPolicies = map[string]AnswerPolicy{channel: p}
					want := map[string]int{"channel": 10, "existing": 10, "opened": 11, "own": 15, "private": 0}[place]
					if key == "require_mention" && !value && place == "channel" {
						want = 11
					}
					if key == "require_mention_in_threads" && !value && place == "existing" {
						want = 11
					}
					if key == "require_mention_in_own_threads" && value && (place == "opened" || place == "own") {
						want = 10
					}
					if key == "ignore_other_mentions" && !value && place == "opened" {
						want = 15
					}
					if key == "private_threads" && value && place == "private" {
						want = 10
					}
					got := 0
					for i, kind := range []string{"plain", "call", "others", "both"} {
						in := surface.Inbound{Time: time.Now(), Ref: surface.MessageRef{Conv: conv, ID: kind}, Author: fake.Person(owner), Text: "message " + kind, Call: kind == "call" || kind == "both", OthersOnly: kind == "others"}
						before := len(f.runner.all()) + len(f.runner.handed())
						if err := f.fe.handle(in); err != nil {
							t.Fatal(err)
						}
						if after := len(f.runner.all()) + len(f.runner.handed()); after > before {
							got |= 1 << i
						}
					}
					if got != want {
						t.Fatalf("accepted mask %04b, want %04b", got, want)
					}
				})
			}
		}
	}
}

func TestUnmentionedChannelInputStillAuthorizesAndOrdersWin(t *testing.T) {
	f := conversationsFront(t)
	p := f.fe.answerPolicy(channel)
	p.RequireMention = false
	f.fe.AnswerPolicies = map[string]AnswerPolicy{channel: p}
	for _, author := range []surface.Author{fake.Person("guest"), fake.Bot(owner), fake.Webhook(hook)} {
		in := surface.Inbound{Time: time.Now(), Ref: surface.MessageRef{Conv: chanConv, ID: fmt.Sprint(author.Kind) + author.ID}, Author: author, Text: "secret"}
		if err := f.fe.handle(in); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.runner.all()) != 0 {
		t.Fatal("unauthorized message started a conversation")
	}
	var n int
	if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM chat_triggers`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("stored guest text: %d, %v", n, err)
	}
	in := surface.Inbound{Time: time.Now(), Ref: surface.MessageRef{Conv: chanConv, ID: "order"}, Author: fake.Person(owner), Text: "!go repo:file:///unused do work"}
	if err := f.fe.handle(in); err != nil {
		t.Fatal(err)
	}
	kind, err := f.core.Kind(t.Context(), f.runner.all()[0].Thread)
	if len(f.runner.all()) != 1 || err != nil || kind != control.KindOrdinary {
		t.Fatalf("launches: %+v", f.runner.all())
	}
}

func TestPrivateConversationListsOnlyIdentityToOtherSessions(t *testing.T) {
	f := conversationsFront(t)
	p := f.fe.answerPolicy(channel)
	p.PrivateThreads = true
	f.fe.AnswerPolicies = map[string]AnswerPolicy{channel: p}
	conv := surface.Conversation{Channel: channel, Thread: "private"}
	f.driver.SetPrivate(conv, true)
	if err := f.fe.handle(callMessage(conv, "private-first", fake.Person(owner), "private title and text")); err != nil {
		t.Fatal(err)
	}
	id := f.runner.all()[0].Thread
	other := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpRead, AsksIn: 999})
	ts, err := other.Threads(t.Context(), control.Filter{})
	if err != nil || len(ts) != 1 {
		t.Fatalf("list %+v, %v", ts, err)
	}
	if !reflect.DeepEqual(ts[0], control.ThreadInfo{ID: id, Kind: control.KindConversation, State: control.Creating, Restricted: true, Links: []control.ThreadLink{}}) {
		t.Fatalf("leaked summary: %+v", ts[0])
	}
	if _, err := other.Thread(t.Context(), id, 100, 100); err == nil {
		t.Fatal("another session read private conversation")
	}
	if _, err := other.ThreadEvents(t.Context(), id, 0, 100); err == nil {
		t.Fatal("another session read private events")
	}
	own := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpRead, AsksIn: id})
	if d, err := own.Thread(t.Context(), id, 100, 100); err != nil || d.Title != "private title and text" {
		t.Fatalf("own detail %+v, %v", d, err)
	}
	// A separate person-facing connection may read it: it is shared with the scope.
	if d, err := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpRead}).Thread(t.Context(), id, 100, 100); err != nil || !strings.Contains(d.Title, "private title") {
		t.Fatalf("person detail %+v, %v", d, err)
	}
}

func TestMentionRequiredQuestionAcceptsOnlyItsReplyCallOrButton(t *testing.T) {
	for _, answer := range []string{"reply", "call", "button"} {
		t.Run(answer, func(t *testing.T) {
			f := conversationsFront(t)
			conv := surface.Conversation{Channel: channel, Thread: "existing"}
			if err := f.fe.handle(callMessage(conv, "start", fake.Person(owner), "hello")); err != nil {
				t.Fatal(err)
			}
			launch := f.runner.all()[0]
			if err := f.core.Machine.Apply(t.Context(), launch.Session, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 1, Kind: agent.SessionReady, SessionID: "chat"}}); err != nil {
				t.Fatal(err)
			}
			if err := f.fe.handle(callMessage(conv, "prime", fake.Person(owner), "prime")); err != nil {
				t.Fatal(err)
			}
			if err := f.core.Machine.Apply(t.Context(), launch.Session, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 2, Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "which?", Choices: []string{"blue", "red"}}}}); err != nil {
				t.Fatal(err)
			}
			f.showing(t)
			var question surface.MessageRef
			var token string
			waitFor(t, "posted question", func() bool {
				for _, c := range f.driver.Calls(conv) {
					if c.Op == fake.OpPost && strings.Contains(c.Message.Text, "which?") {
						question = c.Ref
						if len(c.Message.Choices) > 0 {
							token = c.Message.Choices[0].Token
						}
						return true
					}
				}
				return false
			})
			for i, ref := range []*surface.MessageRef{nil, {Conv: conv, ID: "unrelated"}, {Conv: chanConv, ID: question.ID}} {
				in := surface.Inbound{Time: time.Now(), Ref: surface.MessageRef{Conv: conv, ID: fmt.Sprintf("ignored-%d", i)}, ReplyTo: ref, Author: fake.Person(owner), Text: "secret unrelated"}
				if err := f.fe.handle(in); err != nil {
					t.Fatal(err)
				}
			}
			if got := f.runner.handed(); len(got) != 1 {
				t.Fatalf("plain/unrelated reply answered: %v", got)
			}
			var count int
			if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM chat_triggers WHERE message LIKE 'ignored-%'`).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if count != 0 {
				t.Fatal("ignored input was stored")
			}
			in := surface.Inbound{Time: time.Now(), Ref: surface.MessageRef{Conv: conv, ID: "answer"}, Author: fake.Person(owner), Text: "blue"}
			switch answer {
			case "reply":
				in.ReplyTo = &question
			case "call":
				in.Call = true
			case "button":
				if token == "" {
					t.Fatal("missing choice token")
				}
				f.fe.Choice(surface.Selection{Ref: question, Author: fake.Person(owner), Token: token})
			}
			if answer != "button" {
				if err := f.fe.handle(in); err != nil {
					t.Fatal(err)
				}
			}
			if got := strings.Join(f.runner.handed(), ";"); got != "deliver prime;answer q1 blue" {
				t.Fatalf("answer: %s", got)
			}
		})
	}
}

func TestPrivateWaitLinkOnlyAppearsInItsOwnConversation(t *testing.T) {
	f := conversationsFront(t)
	p := f.fe.answerPolicy(channel)
	p.PrivateThreads = true
	f.fe.AnswerPolicies = map[string]AnswerPolicy{channel: p}
	conv := surface.Conversation{Channel: channel, Thread: "private"}
	f.driver.SetPrivate(conv, true)
	if err := f.fe.handle(callMessage(conv, "private-first", fake.Person(owner), "private")); err != nil {
		t.Fatal(err)
	}
	id := f.runner.all()[0].Thread
	for _, dest := range []surface.Conversation{conv, {Channel: channel, Thread: "public"}, {Channel: channel}, {Channel: "other", Thread: "elsewhere"}} {
		got, err := f.fe.linkIn(t.Context(), id, dest)
		if err != nil {
			t.Fatal(err)
		}
		if (got != "") != (dest == conv) {
			t.Fatalf("destination %+v got %q", dest, got)
		}
	}
}

// Losing the optional privacy capability must not be interpreted as public,
// even when the operator allows verified private conversations.
func TestPrivateOptInDoesNotAllowUnknownPrivacy(t *testing.T) {
	f := conversationsFront(t)
	p := f.fe.answerPolicy(channel)
	p.PrivateThreads = true
	f.fe.AnswerPolicies = map[string]AnswerPolicy{channel: p}
	f.fe.Driver = struct{ surface.Driver }{f.driver}
	conv := surface.Conversation{Channel: channel, Thread: "unknown"}
	if err := f.fe.handle(callMessage(conv, "unknown-first", fake.Person(owner), "secret")); err != nil {
		t.Fatal(err)
	}
	if len(f.runner.all()) != 0 {
		t.Fatal("unknown privacy was allowed")
	}
}

func TestPrivateConversationEventStreamHidesOtherSessionsText(t *testing.T) {
	f := conversationsFront(t)
	p := f.fe.answerPolicy(channel)
	p.PrivateThreads = true
	f.fe.AnswerPolicies = map[string]AnswerPolicy{channel: p}
	conv := surface.Conversation{Channel: channel, Thread: "private"}
	f.driver.SetPrivate(conv, true)
	if err := f.fe.handle(callMessage(conv, "private-first", fake.Person(owner), "private secret")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	other := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpRead, AsksIn: 999})
	events, err := other.Events(ctx, control.Filter{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for e := range events {
		if e.Kind == control.CaughtUp {
			cancel()
			continue
		}
		if e.Thread == f.runner.all()[0].Thread {
			t.Fatalf("private event: %+v", e)
		}
	}
}

func TestPrivateShowInUsesSourceScopePolicy(t *testing.T) {
	for _, sourceAllows := range []bool{false, true} {
		t.Run(fmt.Sprint(sourceAllows), func(t *testing.T) {
			f := conversationsFront(t)
			public := surface.Conversation{Channel: channel, Thread: "public"}
			if err := f.fe.handle(callMessage(public, "start", fake.Person(owner), "hello")); err != nil {
				t.Fatal(err)
			}
			id := f.runner.all()[0].Thread
			source := f.fe.answerPolicy(channel)
			source.PrivateThreads = sourceAllows
			destination := source
			destination.PrivateThreads = !sourceAllows
			f.fe.AnswerPolicies = map[string]AnswerPolicy{channel: source, "c9": destination}
			conv := surface.Conversation{Channel: "c9", Thread: "private"}
			f.driver.SetPrivate(conv, true)
			api := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpRead | control.OpSend})
			_, err := api.Link(t.Context(), id, control.LinkRef{Client: "chat", Channel: conv.Channel, Thread: conv.Thread})
			if (err == nil) != sourceAllows {
				t.Fatalf("source=%t: %v", sourceAllows, err)
			}
		})
	}
}

type questionRaceDriver struct {
	surface.Driver
	change func()
}

func (d *questionRaceDriver) PrivateThread(ctx context.Context, conv surface.Conversation) (bool, error) {
	if d.change != nil {
		change := d.change
		d.change = nil
		change()
	}
	return d.Driver.(surface.ThreadPrivacy).PrivateThread(ctx, conv)
}

func TestQuestionReplyCannotAnswerReplacementOrBecomeOrdinaryInput(t *testing.T) {
	for _, call := range []bool{false, true} {
		for _, replace := range []bool{false, true} {
			t.Run(fmt.Sprintf("call=%t/replace=%t", call, replace), func(t *testing.T) {
				f := conversationsFront(t)
				conv := surface.Conversation{Channel: channel, Thread: "existing"}
				if err := f.fe.handle(callMessage(conv, "start", fake.Person(owner), "hello")); err != nil {
					t.Fatal(err)
				}
				launch := f.runner.all()[0]
				apply := func(e agent.Event) {
					t.Helper()
					if err := f.core.Machine.Apply(t.Context(), launch.Session, session.Input{Kind: session.AgentEvent, Agent: e}); err != nil {
						t.Fatal(err)
					}
				}
				apply(agent.Event{Seq: 1, Kind: agent.SessionReady, SessionID: "chat"})
				if err := f.fe.handle(callMessage(conv, "prime", fake.Person(owner), "prime")); err != nil {
					t.Fatal(err)
				}
				apply(agent.Event{Seq: 2, Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "question A?"}})
				driver := &questionRaceDriver{Driver: f.driver}
				f.fe.Driver = driver
				f.showing(t)
				var question surface.MessageRef
				waitFor(t, "question A post", func() bool {
					for _, c := range f.driver.Calls(conv) {
						if c.Op == fake.OpPost && strings.Contains(c.Message.Text, "question A?") {
							question = c.Ref
							return true
						}
					}
					return false
				})
				driver.change = func() {
					apply(agent.Event{Seq: 3, Kind: agent.RequestWithdrawn, Request: &agent.RequestInfo{ID: "q1"}})
					if replace {
						apply(agent.Event{Seq: 4, Kind: agent.Request, Request: &agent.RequestInfo{ID: "q2", Text: "question B?"}})
					}
				}
				if err := f.fe.handle(surface.Inbound{Time: time.Now(), Ref: surface.MessageRef{Conv: conv, ID: "reply-A"}, Call: call, ReplyTo: &question, Author: fake.Person(owner), Text: "answer only A"}); err != nil {
					t.Fatal(err)
				}
				if got := strings.Join(f.runner.handed(), ";"); got != "deliver prime" {
					t.Fatalf("stale question reply became input: %s", got)
				}
				var answered int
				if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM requests WHERE state='answered'`).Scan(&answered); err != nil || answered != 0 {
					t.Fatalf("answered=%d, %v", answered, err)
				}
			})
		}
	}
}

func TestQuestionReplyCannotAnswerReopenedHandle(t *testing.T) {
	for _, call := range []bool{false, true} {
		for _, beforeLookup := range []bool{false, true} {
			t.Run(fmt.Sprintf("call=%t/beforeLookup=%t", call, beforeLookup), func(t *testing.T) {
				f := conversationsFront(t)
				conv := surface.Conversation{Channel: channel, Thread: "existing"}
				if err := f.fe.handle(callMessage(conv, "start", fake.Person(owner), "hello")); err != nil {
					t.Fatal(err)
				}
				launch := f.runner.all()[0]
				apply := func(e agent.Event) {
					t.Helper()
					if err := f.core.Machine.Apply(t.Context(), launch.Session, session.Input{Kind: session.AgentEvent, Agent: e}); err != nil {
						t.Fatal(err)
					}
				}
				apply(agent.Event{Seq: 1, Kind: agent.SessionReady, SessionID: "chat"})
				if err := f.fe.handle(callMessage(conv, "prime", fake.Person(owner), "prime")); err != nil {
					t.Fatal(err)
				}
				apply(agent.Event{Seq: 2, Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "question A?"}})
				driver := &questionRaceDriver{Driver: f.driver}
				f.fe.Driver = driver
				f.showing(t)
				var question surface.MessageRef
				waitFor(t, "question A post", func() bool {
					for _, c := range f.driver.Calls(conv) {
						if c.Op == fake.OpPost && strings.Contains(c.Message.Text, "question A?") {
							question = c.Ref
							return true
						}
					}
					return false
				})
				driver.change = func() {
					apply(agent.Event{Seq: 3, Kind: agent.RequestWithdrawn, Request: &agent.RequestInfo{ID: "q1"}})
					apply(agent.Event{Seq: 4, Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "question B?"}})
				}
				if beforeLookup {
					driver.change()
					driver.change = nil
				}
				if err := f.fe.handle(surface.Inbound{Time: time.Now(), Ref: surface.MessageRef{Conv: conv, ID: "reply-A"}, Call: call, ReplyTo: &question, Author: fake.Person(owner), Text: "answer only A"}); err != nil {
					t.Fatal(err)
				}
				if got := strings.Join(f.runner.handed(), ";"); got != "deliver prime" {
					t.Fatalf("stale question reply became input: %s", got)
				}
				var answered int
				if err := f.core.Store.DB.QueryRow(`SELECT count(*) FROM requests WHERE state='answered'`).Scan(&answered); err != nil || answered != 0 {
					t.Fatalf("answered=%d, %v", answered, err)
				}
			})
		}
	}
}

// Typed replies must retain the input gate that Send applied before request binding.
type questionInputGate struct {
	calls   []control.HookCall
	blocked bool
}

func (g *questionInputGate) Run(_ context.Context, c control.HookCall) control.HookResult {
	g.calls = append(g.calls, c)
	return control.HookResult{Text: c.Text, Stopped: g.blocked, By: "policy"}
}
func TestQuestionReplyRunsInputGateBeforeAcceptance(t *testing.T) {
	for _, call := range []bool{false, true} {
		t.Run(fmt.Sprint(call), func(t *testing.T) {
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
			if err := f.core.Machine.Apply(t.Context(), l.Session, session.Input{Kind: session.AgentEvent, Agent: agent.Event{Seq: 2, Kind: agent.Request, Request: &agent.RequestInfo{ID: "q1", Text: "question?"}}}); err != nil {
				t.Fatal(err)
			}
			f.showing(t)
			var question surface.MessageRef
			waitFor(t, "question post", func() bool {
				for _, c := range f.driver.Calls(conv) {
					if c.Op == fake.OpPost && strings.Contains(c.Message.Text, "question?") {
						question = c.Ref
						return true
					}
				}
				return false
			})
			gate := &questionInputGate{blocked: true}
			f.core.Hooks = gate
			in := surface.Inbound{Time: time.Now(), Ref: surface.MessageRef{Conv: conv, ID: "reply"}, Call: call, ReplyTo: &question, Author: fake.Person(owner), Text: "answer"}
			err := f.fe.handle(in)
			if err != nil && !errors.Is(err, control.ErrStopped) {
				t.Fatal(err)
			}
			var state string
			if err := f.core.Store.DB.QueryRow(`SELECT state FROM requests WHERE request='q1'`).Scan(&state); err != nil {
				t.Fatal(err)
			}
			if state != "open" || strings.Join(f.runner.handed(), ";") != "deliver prime" {
				t.Fatalf("blocked reply accepted: state=%s inputs=%v", state, f.runner.handed())
			}
			if len(gate.calls) != 1 || gate.calls[0].Point != core.PointBeforeAgentRun || gate.calls[0].Text != "answer" {
				t.Fatalf("gate calls: %+v", gate.calls)
			}
			gate.blocked = false
			if err := f.fe.handle(in); err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(f.runner.handed(), ";"); got != "deliver prime;answer q1 answer" {
				t.Fatalf("inputs: %s", got)
			}
			if len(gate.calls) != 2 || gate.calls[1].Point != core.PointBeforeAgentRun {
				t.Fatalf("gate calls: %+v", gate.calls)
			}
		})
	}
}
