package chat

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/relay"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// refusingRelay is a login relay that takes no code and starts no flow.
type refusingRelay struct{ err error }

func (r refusingRelay) Start(context.Context, string, string, int64) error { return r.err }
func (r refusingRelay) Code(context.Context, string, string, int64, string) error {
	return r.err
}

// relayErr is what the relay says when it takes nothing: several lines and
// a template action, passed on unchanged.
const relayErr = "no flow for {{.error}}\nsecond line"

// directReplies sends the owner's direct-message replies and the New-link
// failure, in this order, and returns the posts in the owner's direct
// conversation: no login waits; not a code; more than one waits; no relay;
// the relay refuses the code; the relay starts no new link.
func directReplies(t *testing.T, instance, person string, unreadable bool) []string {
	t.Helper()
	update := func(f *front, outage int64) {
		f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: outage, Link: link, Expires: time.Now().Add(time.Minute)})
	}
	setup := func(f *front) {
		reportLanguage(f, instance, person)
		if unreadable {
			f.fe.Language = "xx" // not a language of the catalog
			if _, err := f.fe.MessageLanguage(f.fe.People.Owner()); err == nil {
				t.Fatal("the language resolved")
			}
		}
	}
	var got []string
	collect := func(f *front) {
		posts, _ := f.dmPosts()
		for _, p := range posts {
			got = append(got, p.Message.Text)
		}
	}

	f := newFront(t, workspaces{}, withRelay(&fakeRelay{}))
	setup(f)
	f.fe.Message(f.driver.InjectDirect(owner, "CODE-1"))
	update(f, 1)
	f.fe.Message(f.driver.InjectDirect(owner, "two words"))
	update(f, 2)
	f.fe.Message(f.driver.InjectDirect(owner, "CODE-2"))
	collect(f)

	f = newFront(t, workspaces{}, withRelay(nil))
	setup(f)
	update(f, 1)
	f.fe.Message(f.driver.InjectDirect(owner, "CODE-3"))
	collect(f)

	err := errors.New(relayErr)
	f = newFront(t, workspaces{}, withRelay(nil), func(fe *FrontEnd) { fe.Relay = refusingRelay{err} })
	setup(f)
	update(f, 1)
	f.fe.Message(f.driver.InjectDirect(owner, "CODE-4"))
	f.fe.Choice(surface.Selection{Ref: f.driver.InjectDirect(owner, "x").Ref, Author: fake.Person(owner), Token: (loginKey{"agent", 1}).token()})
	collect(f)
	return got
}

// The owner's direct-message replies and the New-link failure, in the
// owner's language: the person-level override first, then the instance's.
// Without a language, or in en, they are the pre-catalog English byte for
// byte; the relay's error is passed on unchanged. Posting the English
// literals instead fails the ja cases.
func TestLoginDirectRepliesLanguage(t *testing.T) {
	en := []string{
		"Not waiting for a code.",
		"That does not look like a code: a code is one word without spaces.",
		"More than one login waits for a code: send it as a reply to the message whose link you used.",
		"Not waiting for a code.",
		"The code was not taken: " + relayErr,
		"No new link: " + relayErr,
	}
	ja := []string{
		"コードは待っていません。",
		"コードではないようです。コードは空白を含まない 1 語です。",
		"コードを待っているログインが複数あります。使ったリンクのメッセージへの返信としてコードを送ってください。",
		"コードは待っていません。",
		"コードを受け付けられませんでした: " + relayErr,
		"新しいリンクを作れませんでした: " + relayErr,
	}
	for _, lc := range loginLanguageCases {
		t.Run(lc.name, func(t *testing.T) {
			want := en
			if lc.ja {
				want = ja
			}
			if got := directReplies(t, lc.instance, lc.person, false); strings.Join(got, "|") != strings.Join(want, "|") {
				t.Fatalf("replies\n%q\nwant\n%q", got, want)
			}
		})
	}
	// When the owner's language cannot be read, each reply is the English
	// one: none is lost.
	t.Run("unreadable", func(t *testing.T) {
		if got := directReplies(t, "", "ja", true); strings.Join(got, "|") != strings.Join(en, "|") {
			t.Fatalf("replies\n%q\nwant\n%q", got, en)
		}
	})
}
