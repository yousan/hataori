package chat

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// statusIn has the owner use /status in conv, keyed by key, and returns
// the one reply posted for it.
func (f *front) statusIn(t *testing.T, conv surface.Conversation, key string) string {
	t.Helper()
	f.command(conv, fake.Person(owner), key, statusCommand)
	var replies []string
	waitFor(t, "the status reply", func() bool {
		replies = nil
		for _, c := range f.driver.Calls(conv) {
			if c.Op == fake.OpPost && c.Message.ReplyTo != nil && c.Message.ReplyTo.ID == key {
				replies = append(replies, c.Message.Text)
			}
		}
		return len(replies) > 0
	})
	if len(replies) != 1 {
		t.Fatalf("replies %q to %s, want one", replies, key)
	}
	return replies[0]
}

// statusReplies returns every /status reply, by catalog entry: in a
// thread, in a chat thread that is no hataori thread, in the channel,
// and in c9, which is no scope of this front end.
func statusReplies(t *testing.T, f *front) map[string]string {
	t.Helper()
	f.startedIn(t, chanConv)
	return map[string]string{
		"thread":           f.statusIn(t, f.threads()[0].Opened, "s-thread"),
		"not_thread":       f.statusIn(t, surface.Conversation{Channel: channel, Thread: "no-such-thread"}, "s-none"),
		"channel":          f.statusIn(t, chanConv, "s-channel"),
		"no_scope_threads": f.statusIn(t, surface.Conversation{Channel: "c9"}, "s-c9"),
	}
}

// showsIn makes c9 a channel that shows the channel's threads and is no
// scope of its own.
func showsIn(fe *FrontEnd) { fe.ShowIn = map[string][]string{"c9": {channel}} }

// statusWant is what every /status reply of statusReplies is in language,
// from the thread and the channel's threads as the core has them now.
func statusWant(t *testing.T, f *front, language string) map[string]string {
	t.Helper()
	ctx := context.Background()
	api := f.fe.API(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpRead})
	d, err := api.Thread(ctx, f.threadAt(t, f.threads()[0].Opened), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	ts, err := api.Threads(ctx, control.Filter{Scope: channel})
	if err != nil {
		t.Fatal(err)
	}
	if language == "en" {
		return map[string]string{
			"thread":           threadStatus(d.ThreadInfo),
			"not_thread":       "This is no hataori thread.",
			"channel":          channelStatus(ts),
			"no_scope_threads": "This channel has no hataori threads of its own.",
		}
	}
	thread, err := renderThreadStatus(language, d.ThreadInfo)
	if err != nil {
		t.Fatal(err)
	}
	list, err := renderChannelStatus(language, ts)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"thread":           thread,
		"not_thread":       "ここは hataori のスレッドではありません。",
		"channel":          list,
		"no_scope_threads": "このチャンネル自身の hataori スレッドはありません。",
	}
}

// With no language set anywhere, every /status reply is the English it
// was before the catalog, and nothing is logged about the language.
func TestStatusRepliesWithoutLanguageAreUnchanged(t *testing.T) {
	f := newFront(t, workspaces{}, showsIn)
	got := statusReplies(t, f)
	checkReplies(t, got, statusWant(t, f, "en"))
	if !strings.HasPrefix(got["thread"], "Thread #") || !strings.HasPrefix(got["channel"], "Threads here:") {
		t.Errorf("English replies %q", got)
	}
	for _, l := range f.log.lines() {
		if strings.Contains(l, "replied in English") {
			t.Errorf("logged %q", l)
		}
	}
}

// With ja on the channel's scope, every /status reply there is Japanese;
// c9, no scope of this front end, follows the language configured for it.
func TestStatusRepliesFollowTheChannelsLanguage(t *testing.T) {
	f := newFront(t, workspaces{}, func(fe *FrontEnd) {
		fe.Scopes[channel] = Scope{Enabled: true, Language: "ja"}
		fe.Languages = map[string]string{"c9": "ja"}
	}, showsIn)
	got := statusReplies(t, f)
	checkReplies(t, got, statusWant(t, f, "ja"))
	if !strings.HasPrefix(got["thread"], "スレッド #") || !strings.HasPrefix(got["channel"], "ここのスレッド:") {
		t.Errorf("Japanese replies %q", got)
	}
}

// A language that cannot be used gives the English reply, and the failure
// is logged once for each reply.
func TestStatusFallsBackToEnglishWhenTheLanguageFails(t *testing.T) {
	f := newFront(t, workspaces{}, func(fe *FrontEnd) {
		fe.Scopes[channel] = Scope{Enabled: true, Language: "fr"}
		fe.Languages = map[string]string{"c9": "fr"}
	}, showsIn)
	got := statusReplies(t, f)
	checkReplies(t, got, statusWant(t, f, "en"))
	if n := countLogged(f, "replied in English"); n != len(got) {
		t.Errorf("logged the fallback %d times, want %d: %q", n, len(got), f.log.lines())
	}
}

// A render that fails gives the English reply and logs its error once.
func TestStatusReplyFallsBackToEnglishWhenTheRenderFails(t *testing.T) {
	f := newFront(t, workspaces{}, func(fe *FrontEnd) {
		fe.Scopes[channel] = Scope{Enabled: true, Language: "ja"}
	})
	renders := 0
	got := f.fe.statusReply(channel, func(language string) (string, error) {
		renders++
		if language != "ja" {
			t.Errorf("rendered in %q, want ja", language)
		}
		return "partial", errors.New("the catalog is gone")
	}, func() string { return "English" })
	if got != "English" || renders != 1 {
		t.Fatalf("reply %q after %d renders, want English after 1", got, renders)
	}
	if n := countLogged(f, "the catalog is gone"); n != 1 {
		t.Errorf("logged the error %d times, want once: %q", n, f.log.lines())
	}
}

func countLogged(f *front, text string) int {
	n := 0
	for _, l := range f.log.lines() {
		if strings.Contains(l, text) {
			n++
		}
	}
	return n
}
