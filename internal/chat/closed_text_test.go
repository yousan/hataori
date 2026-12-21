package chat

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// With no language set anywhere, the closed line and the supervisor's
// current-thread line, with and without a link, are the words they were
// before the catalog (#1999), byte for byte: the catalog's English, not a
// fallback.
func TestClosedTextWithoutALanguageIsUnchanged(t *testing.T) {
	f := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true}}}
	if ClosedLine != "This thread is closed: nothing was sent to the agent." {
		t.Errorf("constant %q", ClosedLine)
	}
	for _, scope := range []string{channel, "unknown"} {
		for _, c := range []struct {
			id     string
			values map[string]string
			want   string
		}{
			{"thread.closed", nil, "This thread is closed: nothing was sent to the agent."},
			{"delivery.supervisor_now", map[string]string{"thread": "42"}, "The supervisor is now in thread 42."},
			{"delivery.supervisor_now_link", map[string]string{"thread": "42", "link": "[link to c/t]"},
				"The supervisor is now in thread 42: [link to c/t]."},
		} {
			if got := f.scopeText(scope, c.id, "not rendered", c.values); got != c.want {
				t.Errorf("%s in %q: %q, want %q", c.id, scope, got, c.want)
			}
		}
		for _, c := range []struct{ link, want string }{
			{"", "The supervisor is now in thread 42."},
			{"[link to c/t]", "The supervisor is now in thread 42: [link to c/t]."},
		} {
			if got := f.supervisorNowText(scope, 42, c.link); got != c.want || got != supervisorNow(42, c.link) {
				t.Errorf("supervisor line in %q: %q, want %q", scope, got, c.want)
			}
		}
	}
}

// closedFront is reopenFront whose scopes' supervisor is in the thread
// *now, open.
func closedFront(t *testing.T, now *atomic.Int64) *front {
	t.Helper()
	f := newFront(t, workspaces{}, func(fe *FrontEnd) {
		fe.Scopes = map[string]Scope{channel: {Enabled: true, Language: "ja"}, "c2": {Enabled: true}}
		fe.Supervisor = func(context.Context, string) (control.ThreadID, control.State, error) {
			return control.ThreadID(now.Load()), control.Idle, nil
		}
	})
	f.core.Scopes["c2"] = core.Scope{Enabled: true, Owner: "chat"}
	f.showing(t)
	return f
}

// The reply to a message in a closed supervisor's thread, and the line
// that names the supervisor's thread now, are in the language of the
// closed thread's scope: Japanese in a scope whose language is ja, English
// in one with none. The thread number and the link are passed through as
// they are (#1999).
func TestClosedTextFollowsTheThreadsScope(t *testing.T) {
	var now atomic.Int64
	f := closedFront(t, &now)
	for _, c := range []struct {
		channel, closed, line, linked, hint string
	}{
		{channel, "このスレッドは閉じています。エージェントには何も送信されていません。",
			"スーパーバイザーは現在スレッド %d にいます。", "スーパーバイザーは現在スレッド %d にいます: %s。",
			"開き直すと、このメッセージをエージェントに送信します。"},
		{"c2", "This thread is closed: nothing was sent to the agent.",
			"The supervisor is now in thread %d.", "The supervisor is now in thread %d: %s.", ReopenLine},
	} {
		live, liveTh := f.closedIn(t, surface.Conversation{Channel: c.channel})
		id, th := f.closedIn(t, surface.Conversation{Channel: c.channel})
		f.setKind(t, id, control.KindSupervisor)
		for _, w := range []struct {
			now  control.ThreadID
			want string
		}{
			{99, c.closed + "\n" + fmt.Sprintf(c.line, 99)}, // nothing here links to thread 99
			{live, c.closed + "\n" + fmt.Sprintf(c.linked, live, f.driver.Link(liveTh))},
		} {
			now.Store(int64(w.now))
			// The owner's message is held, and its reply ends with the
			// Reopen hint.
			in := f.deliver(th, fake.Person(owner), "are you there")
			if got := f.closedReplyIn(t, th, in).Message.Text; got != w.want+"\n"+c.hint {
				t.Errorf("%s, supervisor in %d: reply %q, want %q", c.channel, w.now, got, w.want+"\n"+c.hint)
			}
			if c.channel != channel {
				continue
			}
			// Anyone else's gets the closed text alone.
			in = f.deliver(th, fake.Person(hook), "are you there")
			if got := f.closedReplyIn(t, th, in).Message.Text; got != w.want {
				t.Errorf("%s, supervisor in %d: reply to the hook %q, want %q", c.channel, w.now, got, w.want)
			}
		}
		// A thread that is not a supervisor's gets the closed line alone.
		f.setKind(t, id, control.KindOrdinary)
		in := f.deliver(th, fake.Person(owner), "are you there")
		if got := f.closedReplyIn(t, th, in).Message.Text; got != c.closed+"\n"+c.hint {
			t.Errorf("%s, ordinary thread: reply %q, want %q", c.channel, got, c.closed+"\n"+c.hint)
		}
	}
}
