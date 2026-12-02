package chat

import (
	"strings"
	"testing"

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
		})
	}
}
