package chat

import (
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface/fake"
)

// pingOutbox waits for the ping of the turn_ended event at pos to be posted
// and returns its outbox row's failures and stored message.
func (f *front) pingOutbox(t *testing.T, id control.ThreadID, pos uint64, text string) (failures int, message string) {
	t.Helper()
	f.postedUntil(t, id, text)
	err := f.fe.Outbox.Store.DB.QueryRow(`SELECT failures, message FROM chat_outbox WHERE event = ? AND part = ?`, pos, pingPart).Scan(&failures, &message)
	if err != nil {
		t.Fatal(err)
	}
	return failures, message
}

// A conversation that a call in the channel opened never gets a prompt row:
// the ping of a turn that fails or blocks replies to nothing and is posted
// at once, rather than waiting for that row through the outbox's retries
// and arriving after later output (#2015).
func TestAConversationsPingDoesNotWaitForAPrompt(t *testing.T) {
	for _, c := range []struct{ outcome, text string }{
		{"blocked", "Waiting for your answer."},
		{"failure", "The turn failed."},
	} {
		t.Run(c.outcome, func(t *testing.T) {
			f := conversationsFront(t)
			call := callMessage(chanConv, "channel-call", fake.Person(owner), "hello")
			if err := f.fe.handle(call); err != nil {
				t.Fatal(err)
			}
			ths := f.threads()
			if len(ths) != 1 {
				t.Fatalf("%d threads", len(ths))
			}
			id := f.threadAt(t, ths[0].Opened)
			f.showing(t)
			f.event(t, id, "turn_started", map[string]any{"turn": 1, "by": "caller", "key": call.Ref.ID, "from": "chat:" + owner})
			pos := f.event(t, id, "turn_ended", map[string]any{"turn": 1, "by": "caller", "outcome": c.outcome, "background": 0})
			failures, message := f.pingOutbox(t, id, pos, c.text)
			if failures != 0 || strings.Contains(message, "reply_row") {
				t.Fatalf("the ping's row took %d retries and reads %s, want none and no reply row", failures, message)
			}
		})
	}
}

// A worker thread is started with a prompt row: when the sender's message
// is in the channel, the ping still replies to that prompt.
func TestAWorkersPingRepliesToItsPrompt(t *testing.T) {
	f := newFront(t, workspaces{})
	in := f.deliver(chanConv, fake.Person(owner), "!go repo:https://example.com/r.git the prompt")
	ths := f.threads()
	if len(ths) != 1 {
		t.Fatalf("%d threads", len(ths))
	}
	id := f.threadAt(t, ths[0].Opened)
	f.showing(t)
	f.event(t, id, "turn_started", map[string]any{"turn": 1, "by": "caller", "key": in.Ref.ID, "from": "chat:" + owner})
	pos := f.event(t, id, "turn_ended", map[string]any{"turn": 1, "by": "caller", "outcome": "blocked", "background": 0})
	_, message := f.pingOutbox(t, id, pos, "Waiting for your answer.")
	if !strings.Contains(message, `"reply_row":{"event":`) {
		t.Fatalf("the worker's ping reads %s, want a reply to its prompt row", message)
	}
}
