package core

import (
	"context"
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
)

// A wake's conversation whose turn left a non-blocking question open stays
// awake, set aside from the thread's own (#1111). The next fresh caller's
// Send goes into it as ordinary input, in a new turn, since only a new turn
// withdraws the question; a NoAnswer Send meant for the thread's own
// conversation is still refused while it is there. A thread idle in its own
// conversation with such a question open is still ErrAwake to a fresh
// caller (#2031).
func TestAFreshSendContinuesAWakesConversationAQuestionKeptAwake(t *testing.T) {
	ctx := context.Background()
	k := newTalks(t, 2)
	fresh := k.core.AsFresh(control.Caller{Principal: "owner", Scopes: []string{"s"}, May: all, NoAnswer: true})
	asks := func(id control.ThreadID) {
		t.Helper()
		k.event(t, id, agent.Event{Kind: agent.Request, Request: &agent.RequestInfo{ID: "colour", Text: "Which colour?", NonBlocking: true}})
		k.ends(t, id)
		if s := k.state(t, k.session(t, id)); s != control.Idle {
			t.Fatalf("thread %d is %s after its turn left a non-blocking question open, want idle", id, s)
		}
	}

	a := k.idles(t, "a")
	k.sleeps(t, a)
	if err := fresh.Send(ctx, a, "w1", control.Input{Text: "w1"}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	k.ready(t, a)
	asks(a)
	if err := k.sayAs(control.Caller{NoAnswer: true}, a, "m", control.Refuse); !errors.Is(err, ErrBusy) {
		t.Fatalf("a NoAnswer send to the wake's conversation: %v, want ErrBusy", err)
	}
	if err := fresh.Send(ctx, a, "w2", control.Input{Text: "w2"}, control.Refuse); err != nil {
		t.Fatalf("the next wake into the wake's conversation: %v", err)
	}
	if s := k.state(t, k.session(t, a)); s != control.Running {
		t.Fatalf("thread %d is %s after the next wake, want running", a, s)
	}
	want(t, "inputs", k.inputs(t, a), "a w1 w2")
	var aside int
	if err := k.core.Store.DB.QueryRow(`SELECT aside FROM turns WHERE session_id = ? ORDER BY id DESC LIMIT 1`, k.session(t, a)).Scan(&aside); err != nil || aside != 1 {
		t.Fatalf("the next wake's turn: aside %d, %v; want it in the wake's conversation", aside, err)
	}

	b := k.runs(t, "b")
	asks(b)
	if err := fresh.Send(ctx, b, "w", control.Input{Text: "w"}, control.Refuse); !errors.Is(err, ErrAwake) {
		t.Fatalf("a fresh send to a thread idle in its own conversation: %v, want ErrAwake", err)
	}
}
