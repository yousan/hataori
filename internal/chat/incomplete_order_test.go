package chat

import (
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// The owner's order that starts nothing is answered once with what it
// lacks, also when the channel has a default repository, which only calls
// use; a guest's is not answered. The log line stays (#3058).
func TestIncompleteOrderIsAnsweredToTheOwner(t *testing.T) {
	const repo = "https://example.com/r.git"
	guest := surface.Author{ID: "guest", Kind: surface.Person}
	for _, tc := range []struct {
		name, language, scopeRepo, text string
		author                          surface.Author
		want, log                       string
	}{
		{"no repository", "", "", "!go Read the README.", fake.Person(owner),
			"Nothing was started: the order names no repository. Write it as `!go repo:<url> what to do`.", "no repo:<url>"},
		{"channel's repository", "ja", repo, "!go Read the README.", fake.Person(owner),
			"何も開始していません: 作業するリポジトリが書かれていません。`!go repo:" + repo + " 頼みたいこと` のように書いてください。", "no repo:<url>"},
		{"the word alone", "", "", "!go", fake.Person(owner), "names no repository", "no repo:<url>"},
		{"no prompt", "", "", "!go repo:" + repo, fake.Person(owner),
			"Nothing was started: the order does not say what to do. Write it as `!go repo:<url> what to do`.", "no prompt"},
		{"unknown agent", "", "", "!go agent:typo repo:" + repo + " do it", fake.Person(owner), "it may use: agent", "unknown agent"},
		{"a guest", "", "", "!go Read the README.", guest, "", "no repo:<url>"},
		{"a guest's unknown agent", "", "", "!go agent:typo repo:" + repo + " do it", fake.Webhook(hook), "", "unknown agent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFront(t, workspaces{}, func(fe *FrontEnd) {
				fe.Scopes = map[string]Scope{channel: {Enabled: true, Language: tc.language, Repo: tc.scopeRepo}}
			})
			in := f.deliver(chanConv, tc.author, tc.text)
			f.fe.Message(in) // delivered again
			f.settled(t, chanConv)
			posts := postsIn(f.driver, chanConv)
			posts = posts[:len(posts)-1] // the marker
			if tc.want == "" && len(posts) != 0 || tc.want != "" && (len(posts) != 1 || !strings.Contains(posts[0], tc.want)) {
				t.Errorf("answered %q, want %q once", posts, tc.want)
			}
			if !strings.Contains(strings.Join(f.log.lines(), "\n"), tc.log) {
				t.Errorf("log %q lacks %q", f.log.lines(), tc.log)
			}
			if n := len(f.runner.all()); n != 0 {
				t.Errorf("%d sessions started", n)
			}
		})
	}
}

// The same for an order in a chat thread that calls hataori there.
func TestIncompleteOrderInACallIsAnsweredToTheOwner(t *testing.T) {
	f := conversationsFront(t)
	conv := surface.Conversation{Channel: channel, Thread: "unlinked"}
	if err := f.fe.handle(callMessage(conv, "call", fake.Person(owner), "!go Read the README.")); err != nil {
		t.Fatal(err)
	}
	f.settled(t, conv)
	posts := postsIn(f.driver, conv)
	if len(posts) != 2 || !strings.Contains(posts[0], "names no repository") {
		t.Fatalf("answered %q", posts)
	}
}
