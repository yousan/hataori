package chat

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

func TestMachineStartTransientFailureIsCaughtUp(t *testing.T) {
	for _, call := range []bool{false, true} {
		t.Run(map[bool]string{false: "trigger", true: "called channel trigger"}[call], func(t *testing.T) {
			f := conversationsFront(t)
			// Establish the channel cursor before the message arrives.
			f.fe.catchUp(context.Background(), chanConv)
			in := f.driver.Inject(chanConv, fake.Person(owner), "!go machine:local repo:https://example.com/r.git do it")
			if call {
				in.Call = true
			}
			f.driver.Fail(fake.OpOpenThread, 1, errors.New("503 service unavailable"))
			f.fe.Message(in)
			if !f.fe.inboundState().isBehind(chanConv) || f.storedCursor(chanConv) == in.Cursor {
				t.Fatal("transient start failure was handled instead of left for catch-up")
			}
			var rows int
			if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM chat_outbox`).Scan(&rows); err != nil {
				t.Fatal(err)
			}
			if rows != 0 || len(f.threads()) != 0 || len(f.runner.all()) != 0 {
				t.Fatalf("failed start queued %d rows, opened %d threads, launched %d agents", rows, len(f.threads()), len(f.runner.all()))
			}
			f.fe.catchUp(context.Background(), chanConv)
			f.fe.Message(in)
			f.fe.catchUp(context.Background(), chanConv)
			if f.fe.inboundState().isBehind(chanConv) || f.storedCursor(chanConv) != in.Cursor {
				t.Fatal("successful catch-up did not handle the message")
			}
			launches := f.runner.all()
			if len(f.threads()) != 1 || len(launches) != 1 || launches[0].Key != in.Ref.ID || launches[0].Input.Text != "do it" {
				t.Fatalf("catch-up opened %d threads and launched %+v", len(f.threads()), launches)
			}
		})
	}
}

func TestMachineNewCommandReturnsTransientFailure(t *testing.T) {
	f := newFront(t, workspaces{})
	c := surface.Command{Conv: chanConv, Author: fake.Person(owner), ID: "new-machine", Name: newCommand,
		Args: append(newArgs("do it"), surface.Arg{Name: "machine", Value: "local"})}
	failure := errors.New("503 service unavailable")
	f.driver.Fail(fake.OpOpenThread, 1, failure)
	if err := f.fe.command(context.Background(), c); !errors.Is(err, failure) {
		t.Fatalf("new returned %v, want the transient failure", err)
	}
	var rows int
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM chat_outbox`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("failed command queued %d rows: %v", rows, err)
	}
	for range 2 {
		if err := f.fe.command(context.Background(), c); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.threads()) != 1 || len(f.runner.all()) != 1 {
		t.Fatalf("retried command opened %d threads and launched %d agents", len(f.threads()), len(f.runner.all()))
	}
}

func TestMachineConversationOrderReturnsTransientFailure(t *testing.T) {
	f := conversationsFront(t)
	in := callMessage(chanConv, "machine-order", fake.Person(owner), "!go machine:local repo:https://example.com/r.git do it")
	failure := errors.New("503 service unavailable")
	f.driver.Fail(fake.OpOpenThread, 1, failure)
	if err := f.fe.call(in); !errors.Is(err, failure) {
		t.Fatalf("conversation order returned %v, want the transient failure", err)
	}
	var rows int
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM chat_outbox`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("failed conversation order queued %d rows: %v", rows, err)
	}
	for range 2 {
		if err := f.fe.call(in); err != nil {
			t.Fatal(err)
		}
	}
	if len(f.threads()) != 1 || len(f.runner.all()) != 1 {
		t.Fatalf("retried conversation order opened %d threads and launched %d agents", len(f.threads()), len(f.runner.all()))
	}
}

func TestMachineStartPlacementRefusalIsHandledOnce(t *testing.T) {
	for _, entry := range []string{"trigger", "conversation order", "new command"} {
		t.Run(entry, func(t *testing.T) {
			f := conversationsFront(t)
			if entry == "new command" {
				c := surface.Command{Conv: chanConv, Author: fake.Person(owner), ID: "new-machine", Name: newCommand,
					Args: append(newArgs("do it"), surface.Arg{Name: "machine", Value: "unknown"})}
				for range 2 {
					if err := f.fe.command(context.Background(), c); err != nil {
						t.Fatal(err)
					}
				}
			} else if entry == "conversation order" {
				in := callMessage(chanConv, "machine-order", fake.Person(owner), "!go machine:unknown repo:https://example.com/r.git do it")
				for range 2 {
					if err := f.fe.call(in); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				in := f.driver.Inject(chanConv, fake.Person(owner), "!go machine:unknown repo:https://example.com/r.git do it")
				in.Call = entry == "conversation order"
				f.fe.Message(in)
				f.fe.Message(in)
				if f.fe.inboundState().isBehind(chanConv) || f.storedCursor(chanConv) != in.Cursor {
					t.Fatal("placement refusal was left unhandled")
				}
			}
			f.settled(t, chanConv)
			posts := postsIn(f.driver, chanConv)
			if len(posts) != 2 || !strings.HasPrefix(posts[0], "Nothing was started: ") || posts[1] != "marker" {
				t.Fatalf("placement refusal posts %q, want one refusal and marker", posts)
			}
			if len(f.threads()) != 0 || len(f.runner.all()) != 0 {
				t.Fatal("placement refusal started work")
			}
		})
	}
}

func TestMachineStartServiceRefusalIsHandledOnce(t *testing.T) {
	f := newFront(t, workspaces{})
	f.driver.Fail(fake.OpOpenThread, 1, surface.ErrRefused)
	in := f.deliver(chanConv, fake.Person(owner), "!go machine:local repo:https://example.com/r.git do it")
	f.fe.catchUp(context.Background(), chanConv)
	if f.fe.inboundState().isBehind(chanConv) || f.storedCursor(chanConv) != in.Cursor {
		t.Fatal("permanent service refusal was left unhandled")
	}
	f.settled(t, chanConv)
	posts := postsIn(f.driver, chanConv)
	if len(posts) != 2 || !strings.HasPrefix(posts[0], "Nothing was started: ") || posts[1] != "marker" {
		t.Fatalf("service refusal posts %q, want one refusal and marker", posts)
	}
	if len(f.threads()) != 0 || len(f.runner.all()) != 0 {
		t.Fatal("replayed service refusal started work")
	}
}

// So is a refusal of a start that names no machine, as when the driver's
// account may not open a thread: the channel shows it, and the log (#3053).
func TestStartServiceRefusalIsAnswered(t *testing.T) {
	f := newFront(t, workspaces{})
	f.driver.Fail(fake.OpOpenThread, 1, surface.ErrRefused)
	in := f.deliver(chanConv, fake.Person(owner), "!go repo:https://example.com/r.git do it")
	f.fe.catchUp(context.Background(), chanConv)
	if f.fe.inboundState().isBehind(chanConv) || f.storedCursor(chanConv) != in.Cursor {
		t.Fatal("the refusal was left unhandled")
	}
	f.settled(t, chanConv)
	posts := postsIn(f.driver, chanConv)
	if len(posts) != 2 || !strings.HasPrefix(posts[0], "Nothing was started: ") || posts[1] != "marker" {
		t.Fatalf("posts %q, want one refusal and marker", posts)
	}
	if n := strings.Count(strings.Join(f.log.lines(), "\n"), "the chat service refused the start"); n != 1 {
		t.Fatalf("the refusal was logged %d times:\n%s", n, strings.Join(f.log.lines(), "\n"))
	}
}

// A start on an agent that local's machines[].agents forbids is still
// answered in the channel when it names a machine (#2195).
func TestMachineStartOnLocallyForbiddenAgentIsAnswered(t *testing.T) {
	f := newFront(t, workspaces{})
	f.core.LocalAgents = []string{"other"}
	in := f.deliver(chanConv, fake.Person(owner), "!go machine:local repo:https://example.com/r.git do it")
	f.fe.catchUp(context.Background(), chanConv)
	if f.fe.inboundState().isBehind(chanConv) || f.storedCursor(chanConv) != in.Cursor {
		t.Fatal("the refusal was left unhandled")
	}
	f.settled(t, chanConv)
	posts := postsIn(f.driver, chanConv)
	if len(posts) != 2 || !strings.HasPrefix(posts[0], "Nothing was started: ") || !strings.Contains(posts[0], "machines[].agents") || posts[1] != "marker" {
		t.Fatalf("posts %q, want one refusal and marker", posts)
	}
	if len(f.threads()) != 0 || len(f.runner.all()) != 0 {
		t.Fatal("the refused start started work")
	}
}
