package core

import (
	"context"
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
)

func TestWorkerHomeFollowsAcceptedConfinedInput(t *testing.T) {
	ctx := context.Background()
	k := newKinds(t)
	talk := k.start(t, control.KindConversation, "talk")
	own := k.start(t, control.KindSupervisor, "own")
	a := k.as(talk, false)
	w, err := a.Start(ctx, control.StartRequest{Scope: "s", Key: "worker", Thread: "worker", Input: control.Input{Text: "go"}})
	if err != nil {
		t.Fatal(err)
	}
	sid := k.session(t, w)
	k.agentEvent(t, sid, 1, agent.Event{Kind: agent.SessionReady})
	home := func(want control.ThreadID, count int) {
		t.Helper()
		var got control.ThreadID
		var n int
		if err := k.core.Store.DB.QueryRow(`SELECT home FROM thread_homes WHERE thread = ? ORDER BY after DESC LIMIT 1`, w).Scan(&got); err != nil {
			t.Fatal(err)
		}
		k.core.Store.DB.QueryRow(`SELECT count(*) FROM thread_homes WHERE thread = ?`, w).Scan(&n)
		if got != want || n != count {
			t.Fatalf("home %d, %d assignments; want %d, %d", got, n, want, count)
		}
	}
	home(talk, 1)
	person := k.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all})
	if err := person.Send(ctx, w, "person", control.Input{Text: "hello"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	home(talk, 1)
	k.agentEvent(t, sid, 2, agent.Event{Kind: agent.TurnEnded, Status: agent.Completed})
	if err := k.as(own, false).Send(ctx, w, "own-send", control.Input{Text: "next"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	home(own, 2)
	// Replaying a formerly accepted call must not take the worker back.
	if _, err := a.Start(ctx, control.StartRequest{Scope: "s", Key: "worker", Thread: "worker", Input: control.Input{Text: "go"}}); err != nil {
		t.Fatal(err)
	}
	home(own, 2)

	if err := a.Send(ctx, w, "busy", control.Input{Text: "no"}, control.Refuse); !errors.Is(err, ErrBusy) {
		t.Fatalf("busy send: %v", err)
	}
	home(own, 2)
}

func TestPersonCreatedWorkersFailedResumeKeepsAcceptedHome(t *testing.T) {
	ctx := context.Background()
	k := newKinds(t)
	talk := k.start(t, control.KindConversation, "talk")
	person := k.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all})
	w, err := person.Start(ctx, control.StartRequest{Scope: "s", Key: "person-worker", Thread: "person-worker", Input: control.Input{Text: "go"}})
	if err != nil {
		t.Fatal(err)
	}
	sid := k.session(t, w)
	k.agentEvent(t, sid, 1, agent.Event{Kind: agent.SessionReady, SessionID: "person-conversation"})
	if err := k.core.Machine.Apply(ctx, sid, session.Input{Kind: session.IdleTimeout}); err != nil {
		t.Fatal(err)
	}
	if err := k.as(talk, false).Send(ctx, w, "home-resume", control.Input{Text: "continue"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	// The fake runner accepted the resume but has not produced SessionReady.
	// Its process exits while creating, as a real failed resume does.
	if err := k.core.Machine.Apply(ctx, sid, session.Input{Kind: session.Exit, Reason: "resume: cannot start"}); err != nil {
		t.Fatal(err)
	}
	var home control.ThreadID
	var beforeFailure bool
	if err := k.core.Store.DB.QueryRow(`SELECT home, after < (SELECT max(pos) FROM events WHERE thread_id=? AND kind='state' AND json_extract(data,'$.from')='creating' AND json_extract(data,'$.to')='failed') FROM thread_homes WHERE thread=?`, w, w).Scan(&home, &beforeFailure); err != nil || home != talk || !beforeFailure {
		t.Fatalf("failed person worker home=%d, before failure=%v, %v", home, beforeFailure, err)
	}
}

func TestApprovedProposalKeepsItsConfinedOrigin(t *testing.T) {
	ctx := context.Background()
	k := newKinds(t)
	k.core.Owners["chat"] = fakeOwner{key: "proposed-worker"}
	talk := k.start(t, control.KindConversation, "talk")
	k.core.People = people.New([]people.Person{{Name: "sv", IDs: []string{"supervisor:s"}}}, "owner", map[string][]string{"s": {"sv"}})
	proposer := k.core.As(control.Caller{From: "supervisor:s", Scopes: []string{"s"}, May: all, AsksIn: talk, Propose: true, OrdinaryOnly: true})
	_, err := proposer.Start(ctx, control.StartRequest{Scope: "s", Key: "proposed", Thread: "proposed", Input: control.Input{Text: "go"}})
	var p *control.Proposed
	if !errors.As(err, &p) {
		t.Fatalf("proposing: %v", err)
	}
	var handle string
	if err := k.core.Store.DB.QueryRow(`SELECT handle FROM proposals WHERE id = ?`, p.Number).Scan(&handle); err != nil {
		t.Fatal(err)
	}
	person := k.core.As(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all})
	if err := person.Answer(ctx, control.RequestID(handle), control.Answer{Allow: true}); err != nil {
		t.Fatal(err)
	}
	var home control.ThreadID
	if err := k.core.Store.DB.QueryRow(`SELECT home FROM thread_homes`).Scan(&home); err != nil || home != talk {
		t.Fatalf("approved start home %d: %v", home, err)
	}
}

// A durable deferred instruction changes the home when dispatched and accepted,
// not when queued or retried while its target is busy.
func TestDeferredSendHomeMovesOnlyOnAcceptance(t *testing.T) {
	ctx := context.Background()
	x := newDeferredFixture(t)
	r := x.queue(t)
	for range 2 {
		x.reconstruct()
		x.d.DispatchOnce(ctx)
	}
	if n := count(t, x.core.Store, "thread_homes"); n != 0 {
		t.Fatalf("queued input moved home: %d", n)
	}
	x.idle(t)
	x.reconstruct()
	x.d.DispatchOnce(ctx)
	var home control.ThreadID
	if err := x.core.Store.DB.QueryRow(`SELECT home FROM thread_homes WHERE thread=?`, x.target).Scan(&home); err != nil || home != 10 {
		t.Fatalf("accepted deferred home=%d, %v; want issuer 10", home, err)
	}
	if got := x.receipt(t, r.Number).State; got != "accepted" {
		t.Fatalf("receipt state=%s", got)
	}
	x.reconstruct()
	x.d.DispatchOnce(ctx)
	if n := count(t, x.core.Store, "thread_homes"); n != 1 {
		t.Fatalf("dispatch retry changed home history: %d", n)
	}
}
