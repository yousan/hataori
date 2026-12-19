package chat

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// injectCall stores a call by the owner in conv, written at at, which a
// connected driver delivers at once.
func (f *front) injectCall(conv surface.Conversation, text string, at time.Time) surface.Inbound {
	const mention = "<@self>"
	return f.driver.InjectWith(conv, fake.Person(owner), mention+" "+text, func(in *surface.Inbound) {
		in.Time = at
		in.Call = true
		in.OwnMentions = []surface.Span{{Start: 0, End: len(mention)}}
	})
}

// readyConversation makes the conversation the first call started ready,
// with one input handed over, and returns its thread.
func (f *front) readyConversation(t *testing.T) control.ThreadID {
	t.Helper()
	ctx := context.Background()
	launches := f.runner.all()
	if len(launches) != 1 {
		t.Fatalf("launches %+v, want the first call's", launches)
	}
	if err := f.core.Machine.Apply(ctx, launches[0].Session, session.Input{Kind: session.AgentEvent,
		Agent: agent.Event{Seq: 1, Kind: agent.SessionReady}}); err != nil {
		t.Fatal(err)
	}
	api := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpSend})
	if err := api.Send(ctx, launches[0].Thread, "ready", control.Input{Text: "ready"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	return launches[0].Thread
}

// A call in a chat thread that hataori did not open links it with the
// call's own time as its input boundary (#1414): what the person wrote
// after the call, before the link was committed, is input once handled;
// what was written before the call is not.
func TestMessagesAfterTheTriggerBeforeItsLinkAreInput(t *testing.T) {
	t.Run("live", func(t *testing.T) {
		f := conversationsFront(t)
		conv := surface.Conversation{Channel: channel, Thread: "persons-thread"}
		now := time.Now()
		first := f.injectCall(conv, "first", now.Add(-2*time.Second))
		f.fe.Message(first)
		f.readyConversation(t)
		var since int64
		if err := f.core.Store.DB.QueryRow(`SELECT since FROM links WHERE thread = ?`, conv.Thread).Scan(&since); err != nil {
			t.Fatal(err)
		}
		if since != first.Time.UnixMilli() {
			t.Errorf("the link counts from %d, want the call's time %d", since, first.Time.UnixMilli())
		}
		// Written while the first call was handled, delivered after its link.
		f.fe.Message(f.injectCall(conv, "second", now.Add(-time.Second)))
		// Queued from before the first call: still no input.
		f.fe.Message(f.injectCall(conv, "earlier", now.Add(-3*time.Second)))
		if got, want := f.runner.handed(), []string{"deliver ready", "deliver second"}; !slices.Equal(got, want) {
			t.Fatalf("handed over %q, want %q", got, want)
		}
		if f.fe.inboundState().isBehind(conv) {
			t.Fatal("the conversation is behind")
		}
	})
	t.Run("caught up after a restart", func(t *testing.T) {
		f := conversationsFront(t)
		conv := surface.Conversation{Channel: channel, Thread: "persons-thread"}
		now := time.Now()
		f.fe.Message(f.injectCall(conv, "first", now.Add(-2*time.Second)))
		f.readyConversation(t)
		// Written while the first call was handled; the daemon went down
		// before it was delivered, so only the catch-up reads it.
		f.injectCall(conv, "second", now.Add(-time.Second))
		f.connect(t)
		want := []string{"deliver ready", "deliver second"}
		waitWhileBusy(t, "the message written before the link", f.busy, func() bool { return len(f.runner.handed()) >= len(want) })
		f.caughtUp(t, conv)
		if got := f.runner.handed(); !slices.Equal(got, want) {
			t.Fatalf("handed over %q, want %q", got, want)
		}
	})
}

// An order on a call in a chat thread that hataori did not open starts an
// ordinary thread whose link counts from the order's own time (#1414): what
// was written after the order is input, what was written before is not,
// and the order itself, delivered again after its link, as a catch-up
// reads it after a start that failed once committed, is not given again.
func TestAnOrderInAThreadCountsFromItsOwnTime(t *testing.T) {
	f := conversationsFront(t)
	conv := surface.Conversation{Channel: channel, Thread: "persons-thread"}
	now := time.Now()
	order := callMessage(conv, "order", fake.Person(owner), "!go repo:https://example.com/r.git do the work")
	order.Time = now.Add(-2 * time.Second)
	if err := f.fe.handle(order); err != nil {
		t.Fatal(err)
	}
	if got := f.runner.all(); len(got) != 1 || got[0].Confined {
		t.Fatalf("launches %+v, want one ordinary thread", got)
	}
	f.readyConversation(t)
	var since int64
	if err := f.core.Store.DB.QueryRow(`SELECT since FROM links WHERE thread = ?`, conv.Thread).Scan(&since); err != nil {
		t.Fatal(err)
	}
	if since != order.Time.UnixMilli() {
		t.Errorf("the link counts from %d, want the order's time %d", since, order.Time.UnixMilli())
	}
	for _, in := range []surface.Inbound{
		order, // delivered again
		{Time: now.Add(-3 * time.Second), Ref: surface.MessageRef{Conv: conv, ID: "earlier"}, Author: fake.Person(owner), Text: "earlier"},
		{Time: now.Add(-time.Second), Ref: surface.MessageRef{Conv: conv, ID: "second"}, Author: fake.Person(owner), Text: "second"},
	} {
		if err := f.fe.handle(in); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := f.runner.handed(), []string{"deliver ready", "deliver second"}; !slices.Equal(got, want) {
		t.Fatalf("handed over %q, want %q", got, want)
	}
}
