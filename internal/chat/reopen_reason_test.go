package chat

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// reopenReasonFixtures reads the reopen reasons' inventory sites and their
// bilingual examples.
func reopenReasonFixtures(t *testing.T) (sites []struct{ ID, Code string }, examples map[string]struct {
	Values map[string]string
	EN, JA string
}) {
	t.Helper()
	var inv struct {
		Sites []struct {
			ID   string `json:"id"`
			Code string `json:"code"`
		} `json:"sites"`
	}
	var ex []struct {
		ID     string            `json:"id"`
		Values map[string]string `json:"values"`
		EN     string            `json:"en"`
		JA     string            `json:"ja"`
	}
	for path, out := range map[string]any{
		"textcatalog/testdata/reopenreason/inventory.json": &inv,
		"textcatalog/testdata/reopenreason/examples.json":  &ex,
	} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatal(err)
		}
	}
	examples = map[string]struct {
		Values map[string]string
		EN, JA string
	}{}
	for _, e := range ex {
		examples[e.ID] = struct {
			Values map[string]string
			EN, JA string
		}{e.Values, e.EN, e.JA}
	}
	for _, s := range inv.Sites {
		sites = append(sites, struct{ ID, Code string }{s.ID, s.Code})
	}
	if len(sites) == 0 {
		t.Fatal("no sites")
	}
	return sites, examples
}

// threadOf is the thread linked to conv, in any scope of the front end.
func (f *front) threadOf(t *testing.T, conv surface.Conversation) control.ThreadID {
	t.Helper()
	th, ok, err := f.fe.threadHere(context.Background(), conv)
	if err != nil || !ok {
		t.Fatalf("no thread linked to %+v: %v", conv, err)
	}
	return th.ID
}

// For every site of the inventory, the refusal as the core builds it, its
// English words with its code and parameters, is posted with no language set
// anywhere byte for byte as before codes ("Not reopened: " and the words),
// and in a Japanese scope from the catalog.
func TestReopenRefusedRendersEveryCode(t *testing.T) {
	sites, examples := reopenReasonFixtures(t)
	for _, s := range sites {
		ex, ok := examples[s.ID]
		if s.Code == "" || !ok {
			t.Fatalf("%s: no code or no example", s.ID)
		}
		refusal := &control.ReopenRefused{Reason: ex.EN, Code: s.Code, Params: ex.Values}
		before := "Not reopened: " + refusal.Reason
		if got := (&FrontEnd{}).reopenRefusedText("s", refusal); got != before {
			t.Errorf("%s, no language:\n got %q\nwant %q", s.Code, got, before)
		}
		ja := &FrontEnd{Scopes: map[string]Scope{"s": {Language: "ja"}}}
		if got, want := ja.reopenRefusedText("s", refusal), "開き直しませんでした: "+ex.JA; got != want {
			t.Errorf("%s, ja:\n got %q\nwant %q", s.Code, got, want)
		}
	}
}

// A refusal without a known code, as from another version of the core, or
// with parameters other than its entry's, shows a bounded generic reason in
// either language, and never its English words, translated or not.
func TestReopenRefusedWithoutAKnownCode(t *testing.T) {
	const words = "the thread is running, not closed"
	for _, refusal := range []*control.ReopenRefused{
		{Reason: words},
		{Reason: words, Code: "a_code_from_a_newer_core"},
		{Reason: words, Code: "not_closed"},
		{Reason: words, Code: "not_closed", Params: map[string]string{"state": "running", "extra": "x"}},
		{Reason: strings.Repeat(words, 1000), Code: "unknown"},
	} {
		for language, want := range map[string]string{
			"":   "Not reopened: the reason is not one this version can show",
			"en": "Not reopened: the reason is not one this version can show",
			"ja": "開き直しませんでした: この版では表示できない理由です",
		} {
			f := &FrontEnd{Scopes: map[string]Scope{"s": {Language: language}}}
			if got := f.reopenRefusedText("s", refusal); got != want {
				t.Errorf("code %q params %v, language %q: %q, want %q", refusal.Code, refusal.Params, language, got, want)
			}
		}
	}
}

// A press of the Reopen button that the core refuses is answered in the
// language of the thread's scope: Japanese in a scope set to ja, English in
// one with nothing set. Each press is answered once.
func TestReopenRefusalFollowsTheScopeLanguage(t *testing.T) {
	const other = "c2"
	f := newFront(t, workspaces{}, func(fe *FrontEnd) {
		fe.Scopes[channel] = Scope{Enabled: true, Language: "ja"}
		fe.Scopes[other] = Scope{Enabled: true}
	})
	f.core.Scopes[other] = core.Scope{Enabled: true, Owner: "chat"}
	f.deliver(chanConv, fake.Person(owner), "!go repo:https://example.com/r.git the prompt")
	f.deliver(surface.Conversation{Channel: other}, fake.Person(owner), "!go repo:https://example.com/r.git the prompt")
	ths := f.threads()
	for _, c := range f.driver.Calls(surface.Conversation{Channel: other}) {
		if c.Op == fake.OpOpenThread {
			ths = append(ths, c)
		}
	}
	if len(ths) != 2 {
		t.Fatalf("%d threads: %q", len(ths), f.log.lines())
	}
	for _, th := range ths {
		// A look-up is never reopened: the core refuses with code lookup.
		f.setKind(t, f.threadOf(t, th.Opened), control.KindLookup)
	}
	for _, q := range []string{`UPDATE sessions SET state = 'closed'`, `UPDATE threads SET state = 'closed'`} {
		if _, err := f.fe.Outbox.Store.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	in := map[string]surface.Conversation{}
	for _, th := range ths {
		in[th.Opened.Channel] = th.Opened
	}
	for _, tc := range []struct {
		conv surface.Conversation
		want string
	}{
		{in[channel], "開き直しませんでした: 一つだけの質問に答え終えています。調べもののスレッドは開き直しません"},
		{in[other], "Not reopened: it answered its one question: a look-up's thread is never reopened"},
	} {
		before := len(f.postsOf(tc.conv))
		f.deliver(tc.conv, fake.Person(owner), "are you there")
		waitFor(t, "the closed reply", func() bool { return len(f.postsOf(tc.conv)) == before+1 })
		reply := f.postsOf(tc.conv)[before]
		if len(reply.Message.Choices) != 1 {
			t.Fatalf("the closed reply has %d buttons, want Reopen", len(reply.Message.Choices))
		}
		press := surface.Selection{Ref: reply.Ref, Author: fake.Person(owner), Token: reply.Message.Choices[0].Token}
		f.fe.Choice(press)
		f.fe.Choice(press) // pressed twice: answered once
		waitFor(t, "the refusal", func() bool { return len(f.postsOf(tc.conv)) >= before+2 })
		time.Sleep(50 * time.Millisecond)
		posts := f.postsOf(tc.conv)
		if len(posts) != before+2 || posts[before+1].Message.Text != tc.want {
			var got []string
			for _, p := range posts[before+1:] {
				got = append(got, p.Message.Text)
			}
			t.Fatalf("in %s: posted %q, want once %q", tc.conv.Channel, got, tc.want)
		}
		var state string
		if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT state FROM threads WHERE id = ?`, int64(f.threadOf(t, tc.conv))).Scan(&state); err != nil || state != "closed" {
			t.Fatalf("after the refusal: state %q, %v", state, err)
		}
	}
}
