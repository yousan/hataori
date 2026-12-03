package chat

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// The actual supervisor client must tell a newly called conversation when
// neither the call nor its chat thread supplied a topic. Its answer still
// belongs to the chat thread that called it.
func TestEmptyConversationCallStatesMissingContextAndRoutesReply(t *testing.T) {
	for _, text := range []string{"", " \t\n", "Check the release issue"} {
		t.Run(text, func(t *testing.T) {
			f := conversationsFront(t)
			conv := surface.Conversation{Channel: channel, Thread: "existing-empty-thread"}
			in := callMessage(conv, "empty-call", fake.Person(owner), text)
			for range 2 {
				if err := f.fe.handle(in); err != nil {
					t.Fatal(err)
				}
			}
			launches := f.runner.all()
			if len(launches) != 1 || !launches[0].Confined {
				t.Fatalf("conversation launches: %+v", launches)
			}
			got := launches[0].Input.Text
			if strings.TrimSpace(text) == "" {
				if !strings.Contains(got, "calling message has no text") || !strings.Contains(got, "no earlier messages from this chat thread were supplied") {
					t.Fatalf("first input does not state missing context: %q", got)
				}
			} else if got != text {
				t.Fatalf("nonempty call changed: %q, want %q", got, text)
			}
			if len(f.threads()) != 0 {
				t.Fatal("opened a new chat thread instead of using the calling thread")
			}
			f.showing(t)
			const reply = "I cannot see what this thread is about; what would you like me to do?"
			f.event(t, launches[0].Thread, "text", map[string]any{"text": reply, "final": true})
			waitWhileBusy(t, "the reply in the calling thread", f.busy, func() bool {
				return posts(f.driver, conv, reply) == 1
			})
			if posts(f.driver, chanConv, reply) != 0 {
				t.Fatal("reply escaped to the parent channel")
			}
			if err := f.core.Machine.Apply(context.Background(), launches[0].Session, session.Input{Kind: session.AgentEvent,
				Agent: agent.Event{Seq: 1, Kind: agent.SessionReady, SessionID: "conversation"}}); err != nil {
				t.Fatal(err)
			}
			if err := f.fe.handle(callMessage(conv, "follow-up", fake.Person(owner), "")); err != nil {
				t.Fatal(err)
			}
			if got := f.runner.handed(); len(got) != 1 || got[0] != "deliver " {
				t.Fatalf("blank follow-up changed: %v", got)
			}
		})
	}
}

func TestEmptyConversationRetryStatesMissingContext(t *testing.T) {
	for _, path := range []string{"front end", "supervisor client"} {
		t.Run(path, func(t *testing.T) {
			f := conversationsFront(t)
			conv := surface.Conversation{Channel: channel, Thread: "failed-conversation"}
			if err := f.fe.handle(callMessage(conv, "first", fake.Person(owner), "original topic")); err != nil {
				t.Fatal(err)
			}
			old := f.runner.all()[0]
			if err := f.core.Machine.Apply(context.Background(), old.Session, session.Input{Kind: session.Exit, Reason: "start: could not confine"}); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				var err error
				if path == "front end" {
					err = f.fe.handle(callMessage(conv, "retry", fake.Person(owner), ""))
				} else {
					_, err = f.fe.Converse(context.Background(), channel, conv.Thread, "retry", "chat:"+owner, "", time.Now())
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			got := f.runner.all()
			if len(got) != 2 || got[0].Thread != got[1].Thread || got[0].Session == got[1].Session ||
				!strings.Contains(got[1].Input.Text, "calling message has no text") {
				t.Fatalf("replacement first input: %+v", got)
			}
		})
	}
}

func TestEmptyConversationInChannelUsesShortTitle(t *testing.T) {
	f := conversationsFront(t)
	if err := f.fe.handle(callMessage(chanConv, "channel-empty-call", fake.Person(owner), "")); err != nil {
		t.Fatal(err)
	}
	threads := f.threads()
	if len(threads) != 1 || threads[0].Title != "Conversation without context" {
		t.Fatalf("opened chat thread: %+v", threads)
	}
	var title string
	if err := f.core.Store.DB.QueryRow(`SELECT title FROM threads WHERE id = ?`, int64(f.runner.all()[0].Thread)).Scan(&title); err != nil {
		t.Fatal(err)
	}
	if title != "Conversation without context" {
		t.Fatalf("stored conversation title: %q", title)
	}
}
