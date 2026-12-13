package chat

import (
	"context"
	"fmt"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// With no language set anywhere, each reopen line and the Reopen button's
// label are the words they were before the catalog (#1965), byte for byte:
// the catalog's English, not a fallback.
func TestReopenLinesWithoutALanguageAreUnchanged(t *testing.T) {
	f := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true}}}
	for _, c := range []struct{ id, want string }{
		{"thread.reopen.hint", "Reopen it, and this message is sent to the agent."},
		{"thread.reopen.done", "Reopened."},
		{"thread.reopen.restored", "Its directory was taken back from trash."},
		{"thread.reopen.remade", "Its directory was gone and was made again: a new clone, or an empty directory for a supervisor's thread."},
		{"thread.reopen.new_conversation", "The earlier conversation is not there, so the next message starts a new one in the same directory; the agent is told that this chat thread holds the earlier exchange."},
		{"thread.button.reopen", "Reopen"},
	} {
		for _, scope := range []string{channel, "unknown"} {
			if got := f.scopeLine(scope, c.id, "not rendered"); got != c.want {
				t.Errorf("%s in %q: %q, want %q", c.id, scope, got, c.want)
			}
		}
	}
	for _, c := range []struct{ constant, want string }{
		{ReopenLine, "Reopen it, and this message is sent to the agent."},
		{ReopenedLine, "Reopened."},
		{RestoredLine, "Its directory was taken back from trash."},
		{RemadeLine, "Its directory was gone and was made again: a new clone, or an empty directory for a supervisor's thread."},
		{NewConversationLine, "The earlier conversation is not there, so the next message starts a new one in the same directory; the agent is told that this chat thread holds the earlier exchange."},
	} {
		if c.constant != c.want {
			t.Errorf("constant %q, want %q", c.constant, c.want)
		}
	}
	for _, c := range []struct{ workspace, conversation, want string }{
		{control.ReopenKept, control.ReopenResume, ReopenedLine},
		{control.ReopenRestored, control.ReopenResume, ReopenedLine + " " + RestoredLine},
		{control.ReopenRemade, control.ReopenNew, ReopenedLine + " " + RemadeLine + " " + NewConversationLine},
		{control.ReopenKept, control.ReopenNew, ReopenedLine + " " + NewConversationLine},
	} {
		if got := f.reopenedText(channel, c.workspace, c.conversation); got != c.want {
			t.Errorf("reopened %s/%s: %q, want %q", c.workspace, c.conversation, got, c.want)
		}
	}
	if got := f.reopenChoice(channel, 7, "m1"); got != (surface.Choice{Label: "Reopen", Token: "reopen:7#m1"}) {
		t.Errorf("button %+v", got)
	}
}

// reopenFront has two scopes, channel in Japanese and "c2" with no
// language, and shows events.
func reopenFront(t *testing.T) *front {
	t.Helper()
	f := newFront(t, workspaces{}, func(fe *FrontEnd) {
		fe.Scopes = map[string]Scope{channel: {Enabled: true, Language: "ja"}, "c2": {Enabled: true}}
	})
	f.core.Scopes["c2"] = core.Scope{Enabled: true, Owner: "chat"}
	f.showing(t)
	return f
}

// closedIn starts a thread in the channel of conv, closes it as
// CloseThread leaves it, and returns it with its chat thread.
func (f *front) closedIn(t *testing.T, conv surface.Conversation) (control.ThreadID, surface.Conversation) {
	t.Helper()
	before := 0
	for _, c := range f.driver.Calls(conv) {
		if c.Op == fake.OpOpenThread {
			before++
		}
	}
	f.deliver(conv, fake.Person(owner), "!go repo:https://example.com/r.git the prompt")
	var th surface.Conversation
	waitFor(t, "the thread", func() bool {
		n := 0
		for _, c := range f.driver.Calls(conv) {
			if c.Op == fake.OpOpenThread {
				if n == before {
					th = c.Opened
					return true
				}
				n++
			}
		}
		return false
	})
	api := f.fe.API(control.Caller{Principal: "owner", Scopes: []string{conv.Channel}, May: control.OpRead})
	ti, ok, err := f.fe.threadIn(context.Background(), api, th)
	if err != nil || !ok {
		t.Fatalf("no thread in %+v: %v", th, err)
	}
	id := ti.ID
	waitFor(t, "the prompt", func() bool { return len(postsIn(f.driver, th)) >= 1 })
	// Its agent was started once and its directory is there, so that a
	// reopen keeps both.
	db := f.fe.Outbox.Store.DB
	if _, err := db.Exec(`UPDATE sessions SET state = 'closed', spec = '{}' WHERE thread_id = ?`, int64(id)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE threads SET state = 'closed', workspace = ? WHERE id = ?`, t.TempDir(), int64(id)); err != nil {
		t.Fatal(err)
	}
	return id, th
}

// closedReplyIn is the reply, once it is posted, to the owner's message in
// the closed thread th.
func (f *front) closedReplyIn(t *testing.T, th surface.Conversation, in surface.Inbound) fake.Call {
	t.Helper()
	var reply fake.Call
	waitFor(t, "the closed reply", func() bool {
		for _, c := range f.driver.Calls(th) {
			if c.Op == fake.OpPost && c.Message.ReplyTo != nil && c.Message.ReplyTo.ID == in.Ref.ID {
				reply = c
				return true
			}
		}
		return false
	})
	return reply
}

// A thread of a scope whose language is ja gets the reopen lines and the
// Reopen button in Japanese; a thread of a scope with no language gets
// them in English (#1965).
func TestReopenLinesFollowTheThreadsScope(t *testing.T) {
	f := reopenFront(t)
	for _, c := range []struct {
		channel                               string
		closed, hint, label, done, ws, conver string
	}{
		{channel, "このスレッドは閉じています。エージェントには何も送信されていません。",
			"開き直すと、このメッセージをエージェントに送信します。", "開き直す", "開き直しました。",
			"ディレクトリがなくなっていたため、作り直しました。通常のスレッドでは新しくクローンし、スーパーバイザーのスレッドでは空のディレクトリを作成しました。",
			"以前の会話がないため、次のメッセージから同じディレクトリで新しい会話を開始します。以前のやり取りはこのチャットスレッドにあることをエージェントに伝えます。"},
		{"c2", ClosedLine, ReopenLine, "Reopen", ReopenedLine, RemadeLine, NewConversationLine},
	} {
		id, th := f.closedIn(t, surface.Conversation{Channel: c.channel})
		in := f.deliver(th, fake.Person(owner), "are you there")
		reply := f.closedReplyIn(t, th, in)
		if want := c.closed + "\n" + c.hint; reply.Message.Text != want {
			t.Errorf("%s: closed reply %q, want %q", c.channel, reply.Message.Text, want)
		}
		if len(reply.Message.Choices) != 1 || reply.Message.Choices[0].Label != c.label {
			t.Errorf("%s: choices %+v, want one labelled %q", c.channel, reply.Message.Choices, c.label)
		}
		f.event(t, id, "reopened", map[string]any{"workspace": control.ReopenRemade, "conversation": control.ReopenNew})
		want := c.done + " " + c.ws + " " + c.conver
		waitFor(t, "the reopened line in "+c.channel, func() bool { return posts(f.driver, th, want) == 1 })
	}
}

// The Reopen button of a thread in Japanese keeps its token, the reply to
// a message delivered twice is posted once, and a press of a button posted
// before the catalog, which was labelled Reopen, still reopens the thread
// as the owner (#1965). What happens to the held message then is the
// reopen tests' (cmd/hataori).
func TestReopenButtonInJapaneseKeepsItsToken(t *testing.T) {
	f := reopenFront(t)
	id, th := f.closedIn(t, surface.Conversation{Channel: channel})
	in := f.deliver(th, fake.Person(owner), "are you there")
	f.fe.Message(in) // delivered again
	reply := f.closedReplyIn(t, th, in)
	token := fmt.Sprintf("reopen:%d#%s", id, in.Ref.ID) // the token as it was made before
	if len(reply.Message.Choices) != 1 || reply.Message.Choices[0].Token != token {
		t.Fatalf("choices %+v, want the token %q", reply.Message.Choices, token)
	}
	if n := posts(f.driver, th, reply.Message.Text); n != 1 {
		t.Fatalf("the closed reply was posted %d times", n)
	}

	f.fe.Choice(surface.Selection{Ref: reply.Ref, Author: fake.Person(owner), Token: token, Tokens: []string{token}})
	// The thread's agent recorded no conversation here: the next message
	// starts a new one.
	reopened := "開き直しました。 以前の会話がないため、次のメッセージから同じディレクトリで新しい会話を開始します。以前のやり取りはこのチャットスレッドにあることをエージェントに伝えます。"
	waitFor(t, "the reopened line", func() bool { return posts(f.driver, th, reopened) == 1 })
	var principal string
	if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT data->>'principal' FROM events WHERE thread_id = ? AND kind = 'reopened'`,
		int64(id)).Scan(&principal); err != nil || principal != "owner" {
		t.Fatalf("reopened by %q (%v), want the owner", principal, err)
	}
}
