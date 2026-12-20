package chat

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// A synthetic secret that the sign-in fixture returns in its link or error.
// It must reach no log, stored row, event or answer in the conversation.
const linkLanguageMarker = "tok-linklanguage-7f3a9c"

// signInStub is the core for one caller, with SignInLink replaced by a
// fixture that counts its calls.
type signInStub struct {
	control.API
	link  string
	err   error
	calls *atomic.Int32
}

func (s signInStub) SignInLink(context.Context, control.Way) (string, error) {
	s.calls.Add(1)
	return s.link, s.err
}

// countingDirect counts every attempt to post in a direct conversation,
// refused or not. With refuse it refuses them, repeating what was posted in
// its error, as some services do.
type countingDirect struct {
	*fake.Driver
	refuse   bool
	attempts *atomic.Int32
}

func (d countingDirect) Post(ctx context.Context, conv surface.Conversation, key string, m surface.Message) (surface.MessageRef, error) {
	if strings.HasPrefix(conv.Channel, "direct") {
		d.attempts.Add(1)
		if d.refuse {
			return surface.MessageRef{}, fmt.Errorf("the service refused the content %q", m.Text)
		}
	}
	return d.Driver.Post(ctx, conv, key, m)
}

// The wrappers as they were before localization, byte for byte, and their
// Japanese. A wrapper with help ends in "\n\n" and the English setup help.
var linkWrapperText = map[string]struct{ en, ja string }{
	linkApprovalUnavailable: {
		"No personal link was issued: current approval or the selected running listener is unavailable. Your request is retained; use request-status, then explicitly resume after the owner/operator checks it.",
		"個人用リンクは発行されませんでした。現在の承認、または選択した稼働中の待受が利用できません。申請は保持されています。request-status を使い、所有者または運用担当者の確認後に明示的に再開してください。",
	},
	linkRequestAccess: {
		"You may not sign in to this dashboard. A named member already allowed in this scope can use this bot's dashboard command with action request to record a private pending request. This does not grant access.",
		"このダッシュボードにはサインインできません。このスコープですでに許可されている記名メンバーは、このボットの dashboard コマンドで action に request を指定し、非公開の保留申請を記録できます。これだけではアクセスは許可されません。",
	},
	linkForbidden: {"You may not sign in to this dashboard.", "このダッシュボードにはサインインできません。"},
	linkDMFailed:  {"No link: a direct message could not be sent to you.", "リンクはありません。あなたにダイレクトメッセージを送信できませんでした。"},
	linkNoDashboard: {
		"This hataori instance has no dashboard.\n\n",
		"この hataori インスタンスにはダッシュボードがありません。\n\n",
	},
	linkListenerUnavailable: {
		"No link: the selected dashboard listener is unavailable or could not create a sign-in link.\n\n",
		"リンクはありません。選択したダッシュボードの待受が利用できないか、サインインリンクを作成できませんでした。\n\n",
	},
	linkInvalidURL: {
		"No link: the dashboard did not return a usable listener URL.\n\n",
		"リンクはありません。ダッシュボードから利用可能な待受 URL が返されませんでした。\n\n",
	},
}

// linkBranch drives one existing refusal or failure branch.
type linkBranch struct {
	id      string
	link    string
	err     error
	grant   bool // a resumed, approved request
	noReply bool // a command that waits for no answer
	refuse  bool // the service refuses direct messages
	public  bool // answered in the conversation, not privately
	help    bool
}

var linkBranches = []linkBranch{
	{id: linkApprovalUnavailable, err: errors.New("listener gone " + linkLanguageMarker), grant: true},
	{id: linkRequestAccess, err: control.ErrForbidden, noReply: true},
	{id: linkForbidden, err: control.ErrForbidden, public: true},
	{id: linkNoDashboard, err: control.ErrNoDashboard, help: true},
	{id: linkListenerUnavailable, err: errors.New("bind failed " + linkLanguageMarker), help: true},
	{id: linkInvalidURL, link: "ftp://dash.example/signin#t=" + linkLanguageMarker, help: true},
	{id: linkDMFailed, link: "https://dash.example/signin#t=" + linkLanguageMarker, refuse: true, public: true},
}

// Each branch is driven at the real delivery boundary with a counting
// sign-in fixture. Private guidance follows the requester, an English
// person override included; an answer in the conversation follows its
// channel. With no preference every byte, nested help included, is as
// before.
func TestDashboardLinkRefusalLanguage(t *testing.T) {
	for _, lang := range []struct {
		name, instance, person, scope string
		private, public               string
	}{
		{"none", "", "", "", "en", "en"},
		{"instance-ja", "ja", "", "", "ja", "ja"},
		{"person-ja", "en", "ja", "", "ja", "en"},
		{"person-en-override", "ja", "en", "", "en", "ja"},
		{"scope-ja", "", "", "ja", "en", "ja"},
		{"scope-ja-person-en", "ja", "en", "ja", "en", "ja"},
	} {
		for _, b := range linkBranches {
			t.Run(lang.name+"/"+strings.TrimPrefix(b.id, "dashboard.link."), func(t *testing.T) {
				var calls, attempts atomic.Int32
				f := newFront(t, workspaces{}, func(fe *FrontEnd) {
					fe.Driver = countingDirect{Driver: fe.Driver.(*fake.Driver), refuse: b.refuse, attempts: &attempts}
				})
				f.fe.Language = lang.instance
				f.fe.People = people.New([]people.Person{{Name: "owner", Language: lang.person, IDs: []string{"chat:" + owner}}}, "owner", nil)
				f.fe.Scopes[channel] = Scope{Enabled: true, Language: lang.scope}
				core := f.fe.API
				f.fe.API = func(c control.Caller) control.API {
					return signInStub{API: core(c), link: b.link, err: b.err, calls: &calls}
				}
				c := surface.Command{Conv: chanConv, Author: fake.Person(owner), ID: "lang", Name: dashboardCommand,
					Reply: &surface.MessageRef{Conv: chanConv, ID: "lang"}}
				if b.noReply {
					c.Reply = nil
				}
				var g *control.DashboardGrant
				if b.grant {
					g = &control.DashboardGrant{Scope: channel, Route: string(f.fe.SignInWay)}
				}
				if err := f.fe.sendDashboardLinkWithGrant(context.Background(), c, f.fe.SignInWay, g); err != nil {
					t.Fatal(err)
				}

				language := lang.private
				if b.public {
					language = lang.public
				}
				w := linkWrapperText[b.id]
				want := w.en
				if language == "ja" {
					want = w.ja
				}
				if b.help {
					want += wantDashboardSetupHelp(f.fe, language) // the requester's language too
				}

				f.settled(t, chanConv)
				var answers []string
				for _, call := range f.driver.Calls(chanConv) {
					if call.Op == fake.OpPost && call.Message.ReplyTo != nil {
						answers = append(answers, call.Message.Text)
					}
				}
				direct := postsIn(f.driver, f.dm())
				got := direct
				if b.public {
					got = answers
					if len(direct) != 0 {
						t.Fatalf("private posts=%d, want none", len(direct))
					}
				} else if len(answers) != 0 {
					t.Fatalf("answers in the conversation=%d, want none", len(answers))
				}
				if len(got) != 1 || got[0] != want {
					t.Fatalf("got %q\nwant %q", got, want)
				}
				if n := calls.Load(); n != 1 {
					t.Fatalf("SignInLink calls=%d, want one", n)
				}
				// One private attempt: the guidance, or the refused link.
				wantAttempts := int32(1)
				if b.id == linkForbidden {
					wantAttempts = 0
				}
				if n := attempts.Load(); n != wantAttempts {
					t.Fatalf("direct message attempts=%d, want %d", n, wantAttempts)
				}
				assertNoLinkMarker(t, f)
			})
		}
	}
}

// assertNoLinkMarker checks that the fixture's link or error reached no
// log line, no stored row (outbox, notices, events and every other table)
// and no post in the conversation.
func assertNoLinkMarker(t *testing.T, f *front) {
	t.Helper()
	if logs := strings.Join(f.log.lines(), "\n"); strings.Contains(logs, linkLanguageMarker) {
		t.Fatalf("the log holds the link marker:\n%s", logs)
	}
	for _, text := range postsIn(f.driver, chanConv) {
		if strings.Contains(text, linkLanguageMarker) {
			t.Fatal("a post in the conversation holds the link marker")
		}
	}
	db := f.fe.Outbox.Store.DB
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if len(tables) == 0 {
		t.Fatal("no stored tables to check")
	}
	for _, table := range tables {
		rows, err := db.Query(`SELECT * FROM "` + table + `"`)
		if err != nil {
			t.Fatal(err)
		}
		cols, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		values := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range values {
			ptrs[i] = &values[i]
		}
		for rows.Next() {
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			for i, v := range values {
				var s string
				switch v := v.(type) {
				case []byte:
					s = string(v)
				case string:
					s = v
				}
				if strings.Contains(s, linkLanguageMarker) {
					t.Fatalf("table %s column %s holds the link marker", table, cols[i])
				}
			}
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// The seven wrappers render in both languages from the embedded catalog,
// so the fallback line is never what a requester sees.
func TestDashboardLinkWrappersRender(t *testing.T) {
	for id := range linkWrapperText {
		help := ""
		if strings.HasSuffix(linkWrapperText[id].en, "\n\n") {
			help = "HELP"
		}
		for _, language := range []string{"en", "ja"} {
			want := linkWrapperText[id].en
			if language == "ja" {
				want = linkWrapperText[id].ja
			}
			if got := renderDashboardLink(language, nil, id, help); got != want+help {
				t.Errorf("%s/%s: %q", id, language, got)
			}
		}
	}
}
