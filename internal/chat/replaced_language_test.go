package chat

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// With no language set anywhere, the two lines a session_replaced event gets
// are the English they were before the catalog (#3006), byte for byte: the
// catalog's English, not a fallback.
func TestReplacedLinesWithoutALanguageAreUnchanged(t *testing.T) {
	f := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true}}}
	for _, c := range []struct{ id, want, constant string }{
		{"thread.reopen.replaced_conversation",
			"The agent no longer has this thread's conversation, so a new one starts in the same directory; the agent is told that this chat thread holds the earlier exchange.",
			ReplacedLine},
		{"thread.reopen.started_again",
			"The thread starts again in a new conversation, in the same directory.",
			StartedAgainLine},
	} {
		for _, scope := range []string{channel, "unknown"} {
			if got := f.scopeLine(scope, c.id, "not rendered"); got != c.want {
				t.Errorf("%s in %q: %q, want %q", c.id, scope, got, c.want)
			}
		}
		if c.constant != c.want {
			t.Errorf("constant %q, want %q", c.constant, c.want)
		}
	}
}

// startIn delivers a trigger in conv and returns the thread it opens.
func startIn(t *testing.T, f *front, conv surface.Conversation) control.ThreadID {
	t.Helper()
	before := 0
	for _, c := range f.driver.Calls(conv) {
		if c.Op == fake.OpOpenThread {
			before++
		}
	}
	f.deliver(conv, fake.Person(owner), "!go repo:https://example.com/r.git the prompt")
	var th surface.Conversation
	waitFor(t, "the thread in "+conv.Channel, func() bool {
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
	return ti.ID
}

// TestReplacedLinesFollowTheScopeLanguage (#3006): the two lines a
// session_replaced event gets are shown in the language of the thread's
// scope. In the scope whose language is ja they are the catalog's Japanese;
// in a scope with no language set they stay the English constants. Each case
// replacedLine decides -- no line, the replaced line, the started-again line
// -- is the case it decided before.
func TestReplacedLinesFollowTheScopeLanguage(t *testing.T) {
	f := reopenFront(t) // c1 is ja, c2 has no language
	for _, c := range []struct {
		channel                      string
		done, replaced, startedAgain string
	}{
		{channel, "開き直しました。",
			"エージェントにこのスレッドの会話が残っていないため、同じディレクトリで新しい会話を開始します。以前のやり取りはこのチャットスレッドにあることをエージェントに伝えます。",
			"同じディレクトリで新しい会話を開始し、スレッドを再開します。"},
		{"c2", ReopenedLine, ReplacedLine, StartedAgainLine},
	} {
		id := startIn(t, f, surface.Conversation{Channel: c.channel})
		conv := f.conv(id)
		replaced := func(old int, reason string) {
			t.Helper()
			b, _ := json.Marshal(map[string]any{"session": old, "new_session": old + 1, "reason": reason})
			if err := f.fe.Outbox.Store.Update(context.Background(), func(tx *store.Tx) error {
				_, err := tx.Append(context.Background(), control.Event{Thread: id, Kind: "session_replaced", Data: b})
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}
		// A choice's start that was blocked before any turn: no line. The
		// reopened line after it shows the reader is past the event.
		replaced(1, "trusted")
		f.event(t, id, "reopened", map[string]any{"workspace": control.ReopenKept, "conversation": control.ReopenResume})
		waitFor(t, "the reopened line in "+c.channel, func() bool { return posts(f.driver, conv, c.done) == 1 })
		if n := posts(f.driver, conv, c.replaced) + posts(f.driver, conv, c.startedAgain); n != 0 {
			t.Errorf("%s: a blocked start before a turn posted %d of the replaced lines, want none", c.channel, n)
		}
		// A choice's start that was blocked after a turn ran: the
		// started-again line (#590).
		turn(f, t, id, 1, "k")
		ended(f, t, id, 1, "success", "")
		replaced(1, "trusted")
		waitFor(t, "the started-again line in "+c.channel, func() bool { return posts(f.driver, conv, c.startedAgain) == 1 })
		// A reason that is no choice: the replaced line.
		replaced(9, "cannot resume")
		waitFor(t, "the replaced line in "+c.channel, func() bool { return posts(f.driver, conv, c.replaced) == 1 })
	}
}
