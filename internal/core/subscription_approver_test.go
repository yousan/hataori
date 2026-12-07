package core

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
)

// The login of a thread whose agent runs on an API key is shared; any other,
// the default login included, is the owner's subscription.
const sharedLogin = "/fixture/api-login"

// approverFixture is a fixture whose scope s has a person who is not the
// owner, and the automation principals exempt from the subscription check,
// with a running thread asksIn and an idle thread target. Logins are as
// sharedLogin says, both threads' shared unless a test says otherwise.
func approverFixture(t *testing.T) (*fixture, control.ThreadID, control.ThreadID) {
	t.Helper()
	ctx := context.Background()
	f := newFixture(t, fakeOwner{key: "chat"})
	subscriptionPeople(f)
	asksIn, _ := f.running(t, "asker")
	target, err := f.owner.Start(ctx, control.StartRequest{Key: "target", Scope: "s", Thread: "target", Input: control.Input{Text: "go"}})
	if err != nil {
		t.Fatal(err)
	}
	sid, _, err := f.core.current(ctx, f.core.Store.DB, target)
	if err != nil {
		t.Fatal(err)
	}
	f.agentEvent(t, sid, 1, agent.Event{Kind: agent.SessionReady})
	login(t, f, asksIn, sharedLogin)
	login(t, f, target, sharedLogin)
	f.core.Subscriptions = &Subscriptions{Probe: func(_ context.Context, l LoginAccount) bool { return l.ConfigDir == sharedLogin }}
	return f, asksIn, target
}

// login makes dir the login of thread id's current session.
func login(t *testing.T, f *fixture, id control.ThreadID, dir string) {
	t.Helper()
	sid, _, err := f.core.current(context.Background(), f.core.Store.DB, id)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(struct{ Spec agent.Spec }{agent.Spec{ConfigDir: dir}})
	if _, err := f.core.Store.DB.Exec(`UPDATE sessions SET spec = ? WHERE id = ?`, string(raw), sid); err != nil {
		t.Fatal(err)
	}
}

// member is the scope's person who is not the owner, allowed ops.
func member(f *fixture, ops control.Ops) control.API {
	return f.core.As(control.Caller{From: "chat:human", Scopes: []string{"s"}, May: ops})
}

func refusedForSubscription(t *testing.T, what string, err error) {
	t.Helper()
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("%s: %v; want ErrForbidden", what, err)
	}
	if !strings.Contains(err.Error(), SubscriptionReason) {
		t.Fatalf("%s: %v; want the subscription refusal", what, err)
	}
}

// A supervisor may ask without the subscription check, so the person who
// approves its request to interrupt is the one checked: a person who is not
// the owner may not approve it when the thread it is asked in, or the thread
// it interrupts, runs on the owner's subscription. Nothing is interrupted or
// sent, and the request stays open for the owner (#1832).
func TestSubscriptionApproverOfAnInterrupt(t *testing.T) {
	for _, on := range []string{"asks-in", "target"} {
		t.Run(on, func(t *testing.T) {
			ctx := context.Background()
			f, asksIn, target := approverFixture(t)
			if err := f.owner.Send(ctx, target, "busy", control.Input{Text: "work"}, control.Refuse); err != nil {
				t.Fatal(err)
			}
			asker := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpAsk, AsksIn: asksIn, Mark: "supervisor"})
			req, err := asker.AskInterrupt(ctx, target, "key", "urgent")
			if err != nil {
				t.Fatal(err)
			}
			login(t, f, map[string]control.ThreadID{"asks-in": asksIn, "target": target}[on], "")
			calls := f.runner.Calls()
			refusedForSubscription(t, "a member's approval", member(f, control.OpAnswer).Answer(ctx, req, control.Answer{Allow: true}))
			if got := f.runner.Calls(); got != calls {
				t.Fatalf("the member's approval reached the runner: %s", strings.TrimPrefix(got, calls))
			}
			if ev := eventsOf(t, f, asksIn, "approval_answered"); len(ev) != 0 {
				t.Fatalf("approval_answered: %v", ev)
			}
			if err := f.owner.Answer(ctx, req, control.Answer{Allow: true}); err != nil {
				t.Fatalf("the owner's approval: %v", err)
			}
			if got := f.runner.Calls(); !strings.Contains(strings.TrimPrefix(got, calls), "deliver supervisor\nurgent") {
				t.Fatalf("the owner's approval sent nothing: %s", strings.TrimPrefix(got, calls))
			}
		})
	}
}

// So is the person who approves a supervisor's proposal: a send, refused
// when the thread it is proposed in or the thread it sends to runs on the
// owner's subscription, and a start, refused when the agent it would start
// would run on it. The proposal is not carried out and stays open (#1832).
func TestSubscriptionApproverOfAProposal(t *testing.T) {
	for _, on := range []string{"asks-in", "target", "start"} {
		t.Run(on, func(t *testing.T) {
			ctx := context.Background()
			f, asksIn, target := approverFixture(t)
			proposer := f.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: control.OpSend | control.OpStart,
				AsksIn: asksIn, Mark: "supervisor", RefuseBusy: true, Propose: true})
			if on == "start" {
				_, err := proposer.Start(ctx, control.StartRequest{Key: "k", Scope: "s", Repo: "repo", Input: control.Input{Text: "build it"}})
				proposalOf(t, err)
			} else {
				proposalOf(t, proposer.Send(ctx, target, "k", control.Input{Text: "build it"}, control.Refuse))
				login(t, f, map[string]control.ThreadID{"asks-in": asksIn, "target": target}[on], "")
			}
			d, err := f.owner.Thread(ctx, asksIn, 0, 0)
			if err != nil || len(d.Requests) != 1 || d.Requests[0].Kind != control.Approval {
				t.Fatalf("requests: %+v %v", d.Requests, err)
			}
			req := d.Requests[0].ID
			threads := count(t, f.core.Store, "threads")
			refusedForSubscription(t, "a member's approval", member(f, control.OpAnswer).Answer(ctx, req, control.Answer{Choices: []string{"approve"}}))
			if calls := f.runner.Calls(); strings.Contains(calls, "build it") {
				t.Fatalf("the member's approval reached the runner: %s", calls)
			}
			if got := count(t, f.core.Store, "threads"); got != threads {
				t.Fatalf("%d threads after the member's approval, want %d", got, threads)
			}
			if ev := eventsOf(t, f, asksIn, "proposal_answered"); len(ev) != 0 {
				t.Fatalf("proposal_answered: %v", ev)
			}
			if err := f.owner.Answer(ctx, req, control.Answer{Choices: []string{"approve"}}); err != nil {
				t.Fatalf("the owner's approval: %v", err)
			}
			if ev := eventsOf(t, f, asksIn, "proposal_answered"); len(ev) != 1 || !strings.Contains(ev[0], `"outcome":"run"`) {
				t.Fatalf("proposal_answered after the owner's approval: %v", ev)
			}
		})
	}
}

// A person who is not the owner may not link a thread that runs on the
// owner's subscription to a conversation: it would take that conversation's
// messages as input (#1832).
func TestSubscriptionLinkRefused(t *testing.T) {
	ctx := context.Background()
	f, _, target := approverFixture(t)
	login(t, f, target, "")
	l := control.LinkRef{Client: "chat", Channel: "s", Thread: "c-extra"}
	_, err := member(f, control.OpSend).Link(ctx, target, l)
	refusedForSubscription(t, "a member's Link", err)
	if n := len(links(t, f, target)); n != 1 {
		t.Fatalf("%d links after the member's Link, want the thread's own", n)
	}
	if _, err := f.owner.Link(ctx, target, l); err != nil {
		t.Fatalf("the owner's Link: %v", err)
	}
}

// Nor may such a person propose a send to it: a person deciding the
// proposal would send it as the one who proposed it (#1832).
func TestSubscriptionProposedSendRefused(t *testing.T) {
	ctx := context.Background()
	f, asksIn, target := approverFixture(t)
	login(t, f, target, "")
	proposer := f.core.As(control.Caller{From: "chat:human", Scopes: []string{"s"}, May: control.OpSend, AsksIn: asksIn, Propose: true})
	refusedForSubscription(t, "a member's proposed send", proposer.Send(ctx, target, "k", control.Input{Text: "build it"}, control.Refuse))
	if n := count(t, f.core.Store, "proposals"); n != 0 {
		t.Fatalf("%d proposals after the member's proposed send", n)
	}
	login(t, f, target, sharedLogin)
	proposalOf(t, proposer.Send(ctx, target, "k", control.Input{Text: "build it"}, control.Refuse))
}
