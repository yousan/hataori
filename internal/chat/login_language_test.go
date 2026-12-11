package chat

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/relay"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// The owner's language as the tests set it: the instance's, and the
// owner's own (a person-level override).
var loginLanguageCases = []struct {
	name, instance, person string
	ja                     bool
}{
	{"unset", "", "", false},
	{"instance-en", "en", "", false},
	{"instance-ja", "ja", "", true},
	{"person-ja-over-instance-en", "en", "ja", true},
	{"person-en-over-instance-ja", "ja", "en", false},
}

// loginDeadline is the deadline of the links in these tests.
var loginDeadline = time.Date(2026, 1, 2, 12, 34, 56, 0, time.FixedZone("offset", 9*60*60))

const loginConfigDir = "/agent-config"

// waitAlert waits until the outage's message, as last posted or edited,
// shows want, and returns it.
func (f *front) waitAlert(t *testing.T, want string) surface.Message {
	t.Helper()
	var m surface.Message
	for deadline := time.Now().Add(5 * time.Second); ; {
		if _, m = f.dmPosts(); m.Text == want {
			return m
		}
		if time.Now().After(deadline) {
			t.Fatalf("the owner's message is\n%s\nwant\n%s", m.Text, want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// The message about an outage, in every state, in the owner's language
// (the person-level override first, then the instance's), through the fake
// driver. Without a language, or in en, it is the pre-catalog English byte
// for byte. Replacing the language selection with en fails the ja cases.
func TestLoginOutageMessageLanguage(t *testing.T) {
	// The tails after the stopped threads, in English (the pre-catalog
	// producer's bytes) and Japanese.
	tails := map[string][2]string{
		"start": {"Press the button for a sign-in link.", "ボタンを押すとサインインリンクを作ります。"},
		"link": {"Sign in at " + link + "\nThen send the code you get here, until 03:34 UTC.",
			"サインインはこちら: " + link + "\nサインイン後に表示されるコードを、03:34 UTC までにここへ送ってください。"},
		"link-code": {"Sign in at " + link + "\nCode to enter there: ABCD-12345\nNothing to send back here: the login ends by itself once you have signed in, until 03:34 UTC.",
			"サインインはこちら: " + link + "\nそこで入力するコード: ABCD-12345\nここへ送り返すものはありません。03:34 UTC までにサインインすれば、ログインは自動で完了します。"},
		"expired": {"The sign-in link has expired. Press the button for a new one.",
			"サインインリンクの期限が切れました。ボタンを押すと新しいリンクを作ります。"},
		"failed": {"The login failed: the agent said no\n\nsecond line\nPress the button to try again.",
			"ログインに失敗しました: the agent said no\n\nsecond line\nボタンを押してやり直してください。"},
		"no-relay": {"Log the agent in again at the host.", "ホスト上でエージェントにログインし直してください。"},
		"restored": {"Logged in again.", "再ログインしました。"},
	}
	for _, lc := range loginLanguageCases {
		for _, state := range []string{"start", "link", "link-code", "expired", "failed", "no-relay", "restored"} {
			t.Run(lc.name+"/"+state, func(t *testing.T) {
				r := &fakeRelay{}
				if state == "no-relay" {
					r = nil
				}
				f := newFront(t, workspaces{}, withRelay(r))
				reportLanguage(f, lc.instance, lc.person)
				a, _ := f.twoThreads(t)
				f.running(t)
				f.lostIn(t, a, 1, loginConfigDir)
				dir := f.fe.verbatim(loginConfigDir)
				head := "agent on test-instance is logged out.\nIts configuration directory:\n" + dir + "\nStopped threads (1):\n- #1 first\n"
				label := "New link"
				tail := tails[state][0]
				if lc.ja {
					head = "test-instance の agent がログアウトしています。\n設定ディレクトリ:\n" + dir + "\n停止したスレッド (1 件):\n- #1 first\n"
					label = "新しいリンク"
					tail = tails[state][1]
				}
				if state == "no-relay" || state == "restored" {
					label = ""
				}
				// The message is posted before the relay says anything, so
				// that a reply never comes first.
				if state != "no-relay" {
					start := tails["start"][0]
					if lc.ja {
						start = tails["start"][1]
					}
					f.waitAlert(t, head+start)
				}
				switch state {
				case "link":
					f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Link: link, Expires: loginDeadline})
				case "link-code":
					f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Link: link, ShowCode: "ABCD-12345", Expires: loginDeadline, NoCode: true})
				case "expired":
					f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Link: link, Expires: loginDeadline})
					f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Done: relay.Expired})
				case "failed":
					f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Link: link, Expires: loginDeadline})
					f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Done: relay.Failed, Detail: "the agent said no\n\nsecond line"})
				case "restored":
					f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Done: relay.LoggedIn})
					f.raw(t, a, "login_restored", map[string]any{"agent": "agent", "outage": 1, "threads": []control.ThreadID{a}, "scopes": []string{channel}})
				}
				m := f.waitAlert(t, head+tail)
				gotLabel := ""
				if len(m.Choices) == 1 {
					gotLabel = m.Choices[0].Label
					if m.Choices[0].Token != (loginKey{"agent", 1}).token() {
						t.Errorf("button token %q", m.Choices[0].Token)
					}
				}
				if len(m.Choices) > 1 || gotLabel != label {
					t.Errorf("buttons %+v, want the label %q", m.Choices, label)
				}
				// Edited in place: the other posts are the replies.
				replies := map[string]int{"failed": 1, "restored": 1}[state]
				if posts, _ := f.dmPosts(); len(posts) != 1+replies {
					t.Errorf("%d posts, want the message and %d replies", len(posts), replies)
				}
			})
		}
	}
}

// The overflow of the stopped threads, in the owner's language.
func TestLoginOutageThreadOverflowLanguage(t *testing.T) {
	for _, lc := range loginLanguageCases {
		t.Run(lc.name, func(t *testing.T) {
			f := newFront(t, workspaces{}, withRelay(&fakeRelay{}))
			reportLanguage(f, lc.instance, lc.person)
			ids := make([]control.ThreadID, 17)
			for i := range ids {
				ids[i] = f.bareThread(t, fmt.Sprintf("k%02d", i+1))
			}
			f.running(t)
			f.lost(t, ids[0], 1)
			for _, id := range ids[1:] {
				f.stopped(t, id, 1)
			}
			// The thread names are the producer's, in no language.
			names := f.fe.loginPresentation(context.Background(), outage{id: 1, agent: "agent", threads: ids}).Threads
			var lines strings.Builder
			for _, name := range names[:maxListed] {
				lines.WriteString("- " + name + "\n")
			}
			want := "agent on test-instance is logged out.\nStopped threads (17):\n" + lines.String() + "…and 2 more.\nPress the button for a sign-in link."
			if lc.ja {
				want = "test-instance の agent がログアウトしています。\n停止したスレッド (17 件):\n" + lines.String() + "…ほか 2 件。\nボタンを押すとサインインリンクを作ります。"
			}
			f.waitAlert(t, want)
		})
	}
}

// The replies about a relay flow (a refused code, logged in again, a failed
// login), in the owner's language.
func TestLoginRepliesLanguage(t *testing.T) {
	for _, lc := range loginLanguageCases {
		t.Run(lc.name, func(t *testing.T) {
			f := newFront(t, workspaces{}, withRelay(&fakeRelay{}))
			reportLanguage(f, lc.instance, lc.person)
			a, _ := f.twoThreads(t)
			f.running(t)
			f.lost(t, a, 1)
			f.waitFirst(t, "the alert", func(m surface.Message) bool { return m.Text != "" })
			want := []string{"The code was refused: Invalid code.", "The login failed: ", "The login failed: no\n\nmore", "Logged in again."}
			if lc.ja {
				want = []string{"コードが拒否されました: Invalid code.", "ログインに失敗しました: ", "ログインに失敗しました: no\n\nmore", "再ログインしました。"}
			}
			f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Link: link, Expires: loginDeadline})
			f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Refused: "Invalid code."})
			f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Done: relay.Failed})
			f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Link: link, Expires: loginDeadline})
			f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Done: relay.Failed, Detail: "no\n\nmore"})
			f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Link: link, Expires: loginDeadline})
			f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Done: relay.LoggedIn})
			posts, _ := f.dmPosts()
			var got []string
			for _, p := range posts[1:] {
				got = append(got, p.Message.Text)
				if p.Message.ReplyTo == nil || *p.Message.ReplyTo != posts[0].Ref {
					t.Errorf("reply %q is not a reply to the outage's message", p.Message.Text)
				}
			}
			if strings.Join(got, "|") != strings.Join(want, "|") {
				t.Fatalf("replies %q, want %q", got, want)
			}
		})
	}
}

// When the owner's language cannot be read, the message and the replies are
// the English ones: nothing is lost.
func TestLoginLanguageFallsBackToEnglish(t *testing.T) {
	f := newFront(t, workspaces{}, withRelay(&fakeRelay{}))
	reportLanguage(f, "", "")
	f.fe.Language = "xx" // not a language of the catalog
	if _, err := f.fe.MessageLanguage(f.fe.People.Owner()); err == nil {
		t.Fatal("the language resolved")
	}
	a, _ := f.twoThreads(t)
	f.running(t)
	f.lost(t, a, 1)
	m := f.waitAlert(t, "agent on test-instance is logged out.\nStopped threads (1):\n- #1 first\nPress the button for a sign-in link.")
	if len(m.Choices) != 1 || m.Choices[0].Label != "New link" {
		t.Fatalf("buttons %+v", m.Choices)
	}
	f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Link: link, Expires: loginDeadline})
	f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Refused: "Invalid code."})
	posts, _ := f.dmPosts()
	if last := posts[len(posts)-1].Message.Text; last != "The code was refused: Invalid code." {
		t.Fatalf("reply %q", last)
	}
}

// A synthetic link and code, in Japanese, reach only the posts and edits in
// the owner's direct conversation: no stored outage, outbox row, event,
// other conversation or log line. A failure prints no marker.
func TestLoginLanguageSecretsStayInTheDirectConversation(t *testing.T) {
	const marker = "SYNTHETICLOGINMARKER"
	secretLink, secretCode := "https://login.example.com/x?state="+marker+"LINK", marker+"CODE"
	for _, lc := range loginLanguageCases {
		t.Run(lc.name, func(t *testing.T) {
			f := newFront(t, workspaces{}, withRelay(&fakeRelay{}))
			reportLanguage(f, lc.instance, lc.person)
			a, b := f.twoThreads(t)
			f.running(t)
			f.lost(t, a, 1)
			f.stopped(t, b, 1)
			f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Link: secretLink, ShowCode: secretCode, Expires: loginDeadline, NoCode: true})
			f.waitFirst(t, "the link and the code", func(m surface.Message) bool {
				return strings.Contains(m.Text, secretLink) && strings.Contains(m.Text, secretCode)
			})
			f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Done: relay.Expired})
			f.waitFirst(t, "the expiry", func(m surface.Message) bool { return !strings.Contains(m.Text, marker) })
			if lc.ja {
				if _, m := f.dmPosts(); !strings.Contains(m.Text, "期限が切れました") {
					t.Error("the expiry is not in Japanese")
				}
			}
			seen := false
			for _, c := range f.driver.Calls(f.dm()) {
				if strings.Contains(c.Message.Text, marker) {
					seen = true
					if c.Op != fake.OpPost && c.Op != fake.OpEdit {
						t.Errorf("a marker in a %v call", c.Op)
					}
				}
			}
			if !seen {
				t.Error("the markers were never shown to the owner")
			}
			for _, conv := range []surface.Conversation{chanConv, f.conv(a), f.conv(b)} {
				for _, c := range f.driver.Calls(conv) {
					if strings.Contains(c.Message.Text, marker) {
						t.Error("a marker is in another conversation")
					}
				}
			}
			for table, column := range map[string]string{"chat_outbox": "message", "chat_logins": "threads || dm_ref || ended || agent", "events": "data", "inbox": "data"} {
				var n int
				if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM ` + table + ` WHERE CAST(` + column + ` AS TEXT) LIKE '%` + marker + `%'`).Scan(&n); err != nil {
					t.Fatal(err)
				}
				if n != 0 {
					t.Errorf("a marker is in %s", table)
				}
			}
			if strings.Contains(strings.Join(f.log.lines(), "\n"), marker) {
				t.Error("a marker is in the log")
			}
		})
	}
}
