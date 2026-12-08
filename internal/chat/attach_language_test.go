package chat

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// linkAs is the core as one caller, with Link refused with err when set,
// and a link that reports channel, when set, as the one it is shown in.
type linkAs struct {
	control.API
	err     error
	channel string
}

func (a linkAs) Link(ctx context.Context, id control.ThreadID, l control.LinkRef) (control.LinkRef, error) {
	if a.err != nil {
		return control.LinkRef{}, a.err
	}
	r, err := a.API.Link(ctx, id, l)
	if a.channel != "" {
		r.Channel = a.channel
	}
	return r, err
}

// withLink makes the front end's core link as a does, with a.API the real one.
func (f *front) withLink(a linkAs) func() {
	real := f.fe.API
	f.fe.API = func(c control.Caller) control.API { a.API = real(c); return a }
	return func() { f.fe.API = real }
}

// attachReply has the owner attach arg in conv, keyed by key, and returns
// the one reply posted there for it.
func (f *front) attachReply(t *testing.T, conv surface.Conversation, key, arg string) string {
	t.Helper()
	before := len(postsIn(f.driver, conv))
	reply := &surface.MessageRef{Conv: conv, ID: key}
	f.fe.attach(context.Background(), conv, fake.Person(owner), arg, key, reply)
	waitFor(t, "the reply", func() bool { return len(postsIn(f.driver, conv)) > before })
	return postsIn(f.driver, conv)[before]
}

// openedIn returns the chat threads opened in channel ch.
func (f *front) openedIn(ch string) []surface.Conversation {
	var out []surface.Conversation
	for _, c := range f.driver.Calls(surface.Conversation{Channel: ch}) {
		if c.Op == fake.OpOpenThread {
			out = append(out, c.Opened)
		}
	}
	return out
}

// firstPost waits for the first message posted in conv and returns it.
func (f *front) firstPost(t *testing.T, conv surface.Conversation) string {
	t.Helper()
	waitFor(t, "a post in "+conv.Thread, func() bool { return len(postsIn(f.driver, conv)) > 0 })
	return postsIn(f.driver, conv)[0]
}

// attachReplies returns every /attach reply, by catalog entry, for a
// thread of the channel's scope: those of a refused attach in the channel,
// and those of an attach in c9, which the scope shows its threads in.
func attachReplies(t *testing.T, f *front) map[string]string {
	t.Helper()
	id, _ := f.started(t)
	n := strconv.FormatInt(int64(id), 10)
	got := map[string]string{}
	got["usage"] = f.attachReply(t, chanConv, "k-usage", "seven")
	got["not_found"] = f.attachReply(t, chanConv, "k-missing", "999")
	for _, c := range []struct {
		name string
		err  error
	}{
		{"forbidden", fmt.Errorf("refused: %w", control.ErrForbidden)},
		{"elsewhere", fmt.Errorf("refused: %w", control.ErrLinkedElsewhere)},
		{"error", errors.New("the store is gone")},
	} {
		restore := f.withLink(linkAs{err: c.err})
		got[c.name] = f.attachReply(t, chanConv, "k-"+c.name, n)
		restore()
	}
	// Shown in c9 as a new chat thread, which is told so; then again,
	// which changes nothing.
	c9 := surface.Conversation{Channel: "c9"}
	got["shown"] = f.attachReply(t, c9, "k-shown", "#"+n)
	opened := f.openedIn("c9")
	if len(opened) != 1 {
		t.Fatalf("opened %+v in c9, want one chat thread", opened)
	}
	got["too"] = f.firstPost(t, opened[0])
	got["already"] = f.attachReply(t, c9, "k-again", n)
	if posts := postsIn(f.driver, opened[0]); len(posts) != 1 {
		t.Fatalf("the attached chat thread shows %q, want the notice once", posts)
	}
	return got
}

func attachEnglish(n control.ThreadID) map[string]string {
	return map[string]string{
		"usage":     "Usage: /attach <number>, the number of a hataori thread.",
		"not_found": "Not attached: there is no thread #999.",
		"forbidden": fmt.Sprintf("Not attached: thread #%d cannot be shown here by you.", n),
		"elsewhere": "Not attached: this conversation shows another thread.",
		"error":     "Not attached: an error, which is in the log.",
		"shown":     fmt.Sprintf("Thread #%d is shown here.", n),
		"too":       fmt.Sprintf("Thread #%d is shown here too.", n),
		"already":   fmt.Sprintf("Thread #%d is shown here already.", n),
	}
}

func attachJapanese(n control.ThreadID) map[string]string {
	return map[string]string{
		"usage":     "使い方: /attach <number>（hataori のスレッド番号を指定）。",
		"not_found": "接続していません。スレッド #999 は存在しません。",
		"forbidden": fmt.Sprintf("接続していません。スレッド #%d をここに表示する権限がありません。", n),
		"elsewhere": "接続していません。この会話には別のスレッドが表示されています。",
		"error":     "接続していません。エラーの詳細はログに記録されています。",
		"shown":     fmt.Sprintf("スレッド #%d をここに表示しました。", n),
		"too":       fmt.Sprintf("スレッド #%d をここにも表示しました。", n),
		"already":   fmt.Sprintf("スレッド #%d はすでにここに表示されています。", n),
	}
}

func checkReplies(t *testing.T, got, want map[string]string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("replies %q, want %q", got, want)
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s: %q, want %q", k, got[k], w)
		}
	}
}

// With no language set anywhere, every /attach reply is the English it
// was before the catalog.
func TestAttachRepliesWithoutLanguageAreUnchanged(t *testing.T) {
	f := newFront(t, workspaces{})
	got := attachReplies(t, f)
	checkReplies(t, got, attachEnglish(f.threadAt(t, f.threads()[0].Opened)))
}

// With ja on the channel's scope, or on the instance, every reply there
// is Japanese; the same command in a channel of another scope stays
// English.
func TestAttachRepliesFollowTheChannelsLanguage(t *testing.T) {
	t.Run("scope", func(t *testing.T) {
		f := newFront(t, workspaces{}, func(fe *FrontEnd) {
			fe.Scopes[channel] = Scope{Enabled: true, Language: "ja"}
			fe.Scopes["c9"] = Scope{Enabled: true, Language: "ja"}
			fe.Scopes["c2"] = Scope{Enabled: true}
		})
		got := attachReplies(t, f)
		checkReplies(t, got, attachJapanese(f.threadAt(t, f.threads()[0].Opened)))
		other := surface.Conversation{Channel: "c2"}
		if got := f.attachReply(t, other, "k2-usage", "seven"); got != attachEnglish(0)["usage"] {
			t.Errorf("usage in another scope: %q", got)
		}
		if got := f.attachReply(t, other, "k2-missing", "999"); got != attachEnglish(0)["not_found"] {
			t.Errorf("no such thread in another scope: %q", got)
		}
	})
	t.Run("instance", func(t *testing.T) {
		f := newFront(t, workspaces{}, func(fe *FrontEnd) {
			fe.Language = "ja"
			fe.Scopes["c2"] = Scope{Enabled: true, Language: "en"}
		})
		got := attachReplies(t, f)
		checkReplies(t, got, attachJapanese(f.threadAt(t, f.threads()[0].Opened)))
		// A channel that is no scope gets the instance's language.
		if got := f.attachReply(t, surface.Conversation{Channel: "c9"}, "k9-usage", "seven"); got != attachJapanese(0)["usage"] {
			t.Errorf("usage in a channel of no scope: %q", got)
		}
		if got := f.attachReply(t, surface.Conversation{Channel: "c2"}, "k2-usage", "seven"); got != attachEnglish(0)["usage"] {
			t.Errorf("usage in an en scope: %q", got)
		}
	})
}

// "Shown here too" is in the language of the channel it is posted in; the
// reply to the command, in the command's. The core reports the link in c2
// here, so that the two channels differ.
func TestAttachNoticeFollowsTheChannelItIsPostedIn(t *testing.T) {
	for _, c := range []struct {
		name          string
		here, there   string
		reply, notice func(control.ThreadID) map[string]string
	}{
		{"ja there", "", "ja", attachEnglish, attachJapanese},
		{"ja here", "ja", "en", attachJapanese, attachEnglish},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFront(t, workspaces{}, func(fe *FrontEnd) {
				fe.Scopes["c9"] = Scope{Enabled: true, Language: c.here}
				fe.Scopes["c2"] = Scope{Enabled: true, Language: c.there}
			})
			id, _ := f.started(t)
			defer f.withLink(linkAs{channel: "c2"})()
			c9 := surface.Conversation{Channel: "c9"}
			reply := f.attachReply(t, c9, "k-shown", strconv.FormatInt(int64(id), 10))
			if want := c.reply(id)["shown"]; reply != want {
				t.Errorf("the reply is %q, want %q", reply, want)
			}
			opened := f.openedIn("c9")
			if len(opened) != 1 {
				t.Fatalf("opened %+v in c9", opened)
			}
			there := surface.Conversation{Channel: "c2", Thread: opened[0].Thread}
			if got, want := f.firstPost(t, there), c.notice(id)["too"]; got != want {
				t.Fatalf("the notice there is %q, want %q", got, want)
			}
		})
	}
}
