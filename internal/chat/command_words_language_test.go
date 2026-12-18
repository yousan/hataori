package chat

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// The words form of the commands, `<trigger> stop`, `<trigger> status` and
// `<trigger> attach <number>`, on the fake surface, which has no commands:
// each answer is in the language of the channel it is posted in, as the
// command's is.

// drainedEvent numbers drained's markers: settled reuses its own.
var drainedEvent atomic.Uint64

// drained writes a fresh marker row in each of convs and waits until it is
// posted, so that everything written before it is posted too.
func (f *front) drained(t *testing.T, convs ...surface.Conversation) {
	t.Helper()
	for _, conv := range convs {
		ev := 1<<41 + drainedEvent.Add(1)
		if err := f.fe.Outbox.Write(context.Background(), row(ev, 0, conv, "marker")); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the marker", func() bool { _, ok, _ := f.fe.Outbox.Sent(context.Background(), ev, 0); return ok })
	}
}

// withoutMarkers is posts without drained's markers.
func withoutMarkers(posts []string) []string {
	var out []string
	for _, p := range posts {
		if p != "marker" {
			out = append(out, p)
		}
	}
	return out
}

// wordsReplies has author post text in conv and returns the replies to
// that post, once everything written for it is posted.
func (f *front) wordsReplies(t *testing.T, conv surface.Conversation, author surface.Author, text string) []string {
	t.Helper()
	if f.driver.Limits().Commands {
		t.Fatal("the fake surface has commands")
	}
	in := f.deliver(conv, author, text)
	f.drained(t, conv)
	var replies []string
	for _, c := range f.driver.Calls(conv) {
		if c.Op == fake.OpPost && c.Message.ReplyTo != nil && c.Message.ReplyTo.ID == in.Ref.ID {
			replies = append(replies, c.Message.Text)
		}
	}
	return replies
}

// wordsReply is the one reply to text posted by the owner in conv.
func (f *front) wordsReply(t *testing.T, conv surface.Conversation, text string) string {
	t.Helper()
	replies := f.wordsReplies(t, conv, fake.Person(owner), text)
	if len(replies) != 1 {
		t.Fatalf("replies to %q in %+v: %q, want one", text, conv, replies)
	}
	return replies[0]
}

// stopWordsReplies returns the reply to `!go stop` for each of its
// outcomes, by catalog entry, as stopNewReplies does for /stop.
func stopWordsReplies(t *testing.T, f *front) (control.ThreadID, map[string]string) {
	t.Helper()
	id, _ := f.started(t)
	th := f.threads()[0].Opened
	got := map[string]string{}
	got["not_thread"] = f.wordsReply(t, chanConv, "!go stop")
	for _, c := range []struct {
		name  string
		state control.State
		err   error
	}{
		{"pending", control.Running, fmt.Errorf("held: %w", control.ErrActionHeld)},
		{"not_interrupted", control.Running, fmt.Errorf("copy mode: %w", control.ErrNotInterrupted)},
		{"stopped", control.Running, nil},
		{"not_running", control.Idle, nil},
		{"unknown_state", "dreaming", nil},
		// Last: the failed stop leaves the thread's conversation to be
		// caught up, which holds back the words that follow it there.
		{"error", control.Running, errors.New("the store is gone")},
	} {
		restore := f.withStop(c.state, c.err)
		got[c.name] = f.wordsReply(t, th, "!go stop")
		restore()
	}
	return id, got
}

// stopWordsWant is want, the /stop replies of stopNewReplies, without
// /new's: `<trigger> new` posts no reply.
func stopWordsWant(want map[string]string) map[string]string {
	delete(want, "started")
	return want
}

// statusWordsReplies returns the reply to `!go status` in each place
// statusReplies uses /status in.
func statusWordsReplies(t *testing.T, f *front) map[string]string {
	t.Helper()
	f.startedIn(t, chanConv)
	return map[string]string{
		"thread":           f.wordsReply(t, f.threads()[0].Opened, "!go status"),
		"not_thread":       f.wordsReply(t, surface.Conversation{Channel: channel, Thread: "no-such-thread"}, "!go status"),
		"channel":          f.wordsReply(t, chanConv, "!go status"),
		"no_scope_threads": f.wordsReply(t, surface.Conversation{Channel: "c9"}, "!go status"),
	}
}

// languageCases are the ways the channel's language is set: ja on its
// scope, ja on the instance, and en on its scope under a ja instance.
var languageCases = []struct {
	name     string
	instance string
	scope    string
	want     string
}{
	{"scope ja", "", "ja", "ja"},
	{"instance ja", "ja", "", "ja"},
	{"scope en under instance ja", "ja", "en", "en"},
}

// withLanguage sets the instance's language, and that of the channel's
// scope and of c9.
func withLanguage(instance, scope string) func(*FrontEnd) {
	return func(fe *FrontEnd) {
		fe.Language = instance
		sc := fe.Scopes[channel]
		sc.Language = scope
		fe.Scopes[channel] = sc
		if scope != "" {
			fe.Languages = map[string]string{"c9": scope}
		}
	}
}

// `!go stop` answers in the channel's language, with the texts /stop has.
func TestStopWordsFollowTheChannelsLanguage(t *testing.T) {
	for _, c := range languageCases {
		t.Run(c.name, func(t *testing.T) {
			f := newFront(t, workspaces{}, withLanguage(c.instance, c.scope))
			id, got := stopWordsReplies(t, f)
			want := stopNewEnglish
			if c.want == "ja" {
				want = stopNewJapanese
			}
			checkReplies(t, got, stopWordsWant(want(id)))
		})
	}
}

// `!go status` answers in the channel's language, with the texts /status
// has, in a thread, in a chat thread that is no hataori thread, in the
// channel and in c9, which is no scope of this front end.
func TestStatusWordsFollowTheChannelsLanguage(t *testing.T) {
	for _, c := range languageCases {
		t.Run(c.name, func(t *testing.T) {
			f := newFront(t, workspaces{}, withLanguage(c.instance, c.scope), showsIn)
			got := statusWordsReplies(t, f)
			checkReplies(t, got, statusWant(t, f, c.want))
		})
	}
}

// `!go attach N` answers nothing where it is written: a refused one posts
// nothing at all, and one that attaches posts only the "shown here too"
// notice, in the language of the channel the thread is now shown in. The
// core reports the link in c2, so that the channel of the post and that of
// the notice differ.
func TestAttachWordsPostOnlyTheNoticeInItsChannelsLanguage(t *testing.T) {
	for _, c := range []struct {
		name        string
		instance    string
		here, there string
		notice      func(control.ThreadID) map[string]string
	}{
		{"ja there", "", "", "ja", attachJapanese},
		{"ja on the instance", "ja", "", "", attachJapanese},
		{"ja here, en there", "", "ja", "en", attachEnglish},
		{"en there under instance ja", "ja", "", "en", attachEnglish},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFront(t, workspaces{}, func(fe *FrontEnd) {
				fe.Language = c.instance
				fe.Scopes["c9"] = Scope{Enabled: true, Language: c.here}
				fe.Scopes["c2"] = Scope{Enabled: true, Language: c.there}
			})
			id, _ := f.started(t)
			n := strconv.FormatInt(int64(id), 10)
			c9 := surface.Conversation{Channel: "c9"}
			refused := func(text string) {
				t.Helper()
				if got := f.wordsReplies(t, c9, fake.Person(owner), text); len(got) != 0 {
					t.Errorf("replies to %q: %q, want none", text, got)
				}
			}
			refused("!go attach seven")
			refused("!go attach 999")
			restore := f.withLink(linkAs{err: fmt.Errorf("refused: %w", control.ErrForbidden)})
			refused("!go attach " + n)
			restore()
			if opened := f.openedIn("c9"); len(opened) != 0 {
				t.Fatalf("a refused attach opened %+v in c9", opened)
			}
			defer f.withLink(linkAs{channel: "c2"})()
			if got := f.wordsReplies(t, c9, fake.Person(owner), "!go attach "+n); len(got) != 0 {
				t.Errorf("replies where attach was written: %q, want none", got)
			}
			opened := f.openedIn("c9")
			if len(opened) != 1 {
				t.Fatalf("opened %+v in c9, want one chat thread", opened)
			}
			there := surface.Conversation{Channel: "c2", Thread: opened[0].Thread}
			if got, want := f.firstPost(t, there), c.notice(id)["too"]; got != want {
				t.Fatalf("the notice there is %q, want %q", got, want)
			}
			f.drained(t, there, opened[0], c9)
			if posts := withoutMarkers(postsIn(f.driver, there)); len(posts) != 1 {
				t.Errorf("posted where the thread is shown: %q, want the notice once", posts)
			}
			if posts := withoutMarkers(postsIn(f.driver, opened[0])); len(posts) != 0 {
				t.Errorf("posted in the chat thread opened in c9: %q, want nothing", posts)
			}
			if posts := withoutMarkers(postsIn(f.driver, c9)); len(posts) != 0 {
				t.Errorf("posted in c9: %q, want nothing", posts)
			}
		})
	}
}

// A words command written by a bot account gets no answer, in a channel
// with a language as in one without; the same words of a person, after
// them, are answered in the channel's language.
func TestWordsCommandsOfABotGetNoAnswer(t *testing.T) {
	for _, c := range languageCases {
		t.Run(c.name, func(t *testing.T) {
			f := newFront(t, workspaces{}, withLanguage(c.instance, c.scope), showsIn)
			id, _ := f.started(t)
			th := f.threads()[0].Opened
			for _, w := range []struct {
				conv surface.Conversation
				text string
			}{
				{chanConv, "!go stop"},
				{th, "!go stop"},
				{chanConv, "!go status"},
				{th, "!go status"},
				{surface.Conversation{Channel: "c9"}, "!go attach " + strconv.FormatInt(int64(id), 10)},
			} {
				if got := f.wordsReplies(t, w.conv, fake.Bot(owner), w.text); len(got) != 0 {
					t.Errorf("replies to a bot's %q in %+v: %q, want none", w.text, w.conv, got)
				}
			}
			if opened := f.openedIn("c9"); len(opened) != 0 {
				t.Errorf("a bot's attach opened %+v in c9", opened)
			}
			want := statusWant(t, f, c.want)["thread"]
			if got := f.wordsReply(t, th, "!go status"); got != want {
				t.Errorf("a person's status after the bot's: %q, want %q", got, want)
			}
		})
	}
}
