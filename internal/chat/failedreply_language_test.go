package chat

import (
	"context"
	"slices"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface/fake"
)

const (
	failedLineJA    = "エージェントには何も送信されていません。"
	newThreadLineJA = "次の操作: 新しいスレッドで作業を開始してください。"
)

// With no language set anywhere, the two fixed lines of the reply in a
// failed thread are the words they were before the catalog (#2003), byte
// for byte: the catalog's English, not a fallback.
func TestFailedReplyLinesWithoutALanguageAreUnchanged(t *testing.T) {
	f := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true}}}
	for _, c := range []struct{ id, want string }{
		{"thread.start.nothing_sent", "Nothing was sent to the agent."},
		{"thread.start.new_thread", "What to do next: start the work in a new thread."},
	} {
		for _, scope := range []string{channel, "unknown"} {
			if got := f.scopeLine(scope, c.id, "not rendered"); got != c.want {
				t.Errorf("%s in %q: %q, want %q", c.id, scope, got, c.want)
			}
		}
	}
	if FailedLine != "Nothing was sent to the agent." || NewThreadLine != "What to do next: start the work in a new thread." {
		t.Errorf("constants %q, %q", FailedLine, NewThreadLine)
	}
}

// failedReplyLanguages are the language settings of the tests below, with
// the two fixed lines each gives a failed thread in channel.
var failedReplyLanguages = []struct {
	name       string
	opt        func(*FrontEnd)
	head, tail string
}{
	{"no language", func(*FrontEnd) {}, FailedLine, NewThreadLine},
	{"ja scope", func(fe *FrontEnd) { fe.Scopes[channel] = Scope{Enabled: true, Language: "ja"} }, failedLineJA, newThreadLineJA},
	{"ja elsewhere", func(fe *FrontEnd) { fe.Scopes["off"] = Scope{Language: "ja"} }, FailedLine, NewThreadLine},
	{"ja instance, en scope", func(fe *FrontEnd) {
		fe.Language = "ja"
		fe.Scopes[channel] = Scope{Enabled: true, Language: "en"}
	}, FailedLine, NewThreadLine},
	{"ja instance", func(fe *FrontEnd) { fe.Language = "ja" }, failedLineJA, newThreadLineJA},
}

// The reply to a message in a thread that failed at its start has its two
// fixed lines in the language of the thread's scope; the failure's text
// between them, the buttons and their tokens are those of the thread's
// "could not start" message, whatever the language (#2003).
func TestFailedReplyFollowsTheThreadsScope(t *testing.T) {
	for _, lang := range failedReplyLanguages {
		for _, blocked := range []bool{false, true} {
			name := lang.name + "/no choices"
			e := agent.Event{Text: "no such model"}
			if blocked {
				name = lang.name + "/choices"
				e = agent.Event{Text: "the dialog", Trust: []string{".agent/settings.json"}}
			}
			t.Run(name, func(t *testing.T) {
				f := newFront(t, workspaces{}, lang.opt)
				id, msg := failedThread(t, f, e)
				th := f.conv(id)
				in := f.deliver(th, fake.Webhook(hook), "are you there")
				var reply fake.Call
				waitFor(t, "the reply", func() bool {
					for _, c := range f.postsOf(th) {
						if c.Message.ReplyTo != nil && c.Message.ReplyTo.ID == in.Ref.ID {
							reply = c
							return true
						}
					}
					return false
				})
				want := lang.head + " " + msg.Message.Text
				if !blocked {
					want += "\n" + lang.tail
				}
				if reply.Message.Text != want {
					t.Fatalf("reply %q, want %q", reply.Message.Text, want)
				}
				if !slices.Equal(reply.Message.Choices, msg.Message.Choices) || blocked != (len(reply.Message.Choices) == 3) {
					t.Fatalf("choices %+v, want the message's %+v", reply.Message.Choices, msg.Message.Choices)
				}
			})
		}
	}
}

// A failed thread with no recorded failure gets the two fixed lines alone,
// in the language of its scope (#2003).
func TestFailedReplyWithoutARecordedFailureFollowsTheScope(t *testing.T) {
	for _, lang := range failedReplyLanguages {
		t.Run(lang.name, func(t *testing.T) {
			f := newFront(t, workspaces{}, lang.opt)
			id, _ := f.started(t)
			f.showing(t)
			th := f.conv(id)
			waitFor(t, "the prompt", func() bool { return len(f.postsOf(th)) == 1 })
			if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE threads SET state = 'failed' WHERE id = ?`, int64(id)); err != nil {
				t.Fatal(err)
			}
			in := f.driver.Inject(th, fake.Webhook(hook), "are you there")
			if err := f.fe.failedReply(context.Background(), in, control.ThreadInfo{ID: id, Scope: channel, State: control.Failed}); err != nil {
				t.Fatal(err)
			}
			want := lang.head + " " + lang.tail
			waitFor(t, "the reply", func() bool { return len(f.postsOf(th)) == 2 })
			reply := f.postsOf(th)[1]
			if reply.Message.Text != want || len(reply.Message.Choices) != 0 {
				t.Fatalf("reply %q with %+v, want %q", reply.Message.Text, reply.Message.Choices, want)
			}
			if r := reply.Message.ReplyTo; r == nil || r.ID != in.Ref.ID {
				t.Fatalf("the reply is to %v, want %s", r, in.Ref.ID)
			}
		})
	}
}

// The fixed lines follow the scope of the failed thread, not the front
// end's other scopes: the same failure shown for a scope in Japanese and
// for one without a language (#2003).
func TestFailedReplyMessageUsesTheFailuresScope(t *testing.T) {
	f := &FrontEnd{Scopes: map[string]Scope{channel: {Enabled: true, Language: "ja"}, "c2": {Enabled: true}}}
	for _, c := range []struct{ scope, head, tail string }{
		{channel, failedLineJA, newThreadLineJA},
		{"c2", FailedLine, NewThreadLine},
	} {
		sf := startFailed{pos: 3, thread: 1, scope: c.scope, session: 1, reason: "no such model"}
		m := f.failedReplyMessage(sf, "", true)
		body := f.failedMessage(sf, "", true)
		if want := c.head + " " + body.Text + "\n" + c.tail; m.Text != want {
			t.Errorf("%s: %q, want %q", c.scope, m.Text, want)
		}
		if !slices.Equal(m.Choices, body.Choices) {
			t.Errorf("%s: choices %+v, want %+v", c.scope, m.Choices, body.Choices)
		}
	}
}
