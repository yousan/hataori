package chat

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/relay"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// These are synthetic relay facts, not service output or new code-reply
// selection rules. Both clients deliberately use agent#1 and the same fake
// owner/service IDs: only their separate front ends, stores and surfaces
// distinguish them. A shared login state or language must not pass this test.
func TestLoginClientIsolation(t *testing.T) {
	for _, tc := range []struct {
		name             string
		instance, person [2]string
		ja               [2]bool
		failed           int
	}{
		{"opposite-person-overrides", [2]string{"en", "ja"}, [2]string{"ja", "en"}, [2]bool{true, false}, 0},
		{"opposite-person-overrides-reversed", [2]string{"ja", "en"}, [2]string{"en", "ja"}, [2]bool{false, true}, 1},
		{"default-english-and-instance-japanese", [2]string{"", "ja"}, [2]string{}, [2]bool{false, true}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type client struct {
				f                             *front
				root, dir, link, code, detail string
				a, b                          control.ThreadID
				close                         func()
			}
			var clients [2]client
			markers := map[string]string{}
			for i := range clients {
				name := fmt.Sprintf("client-%d", i)
				linkMarker := syntheticMarker(t, "LINK")
				codeMarker := syntheticMarker(t, "CODE")
				markers[name+"-link"], markers[name+"-code"] = linkMarker, codeMarker
				c := &clients[i]
				c.root, c.dir = t.TempDir(), "/synthetic-"+name+"-config"
				c.link, c.code = "https://login.example.com/device?state="+linkMarker, codeMarker
				c.detail = name + " refused {{.detail}}\nsecond line"
				c.f, c.close = openDurableFront(t, c.root, fake.New(), &logBuf{}, tc.instance[i], tc.person[i])
				c.a, c.b = c.f.twoThreads(t)
			}
			notice := func(i int, state string) surface.Message {
				c := &clients[i]
				return isolatedLoginNotice(tc.ja[i], c.dir, state, c.link, c.code, c.detail, i == 0)
			}
			checkNotice := func(i int, boundary, state string) {
				t.Helper()
				waitFor(t, fmt.Sprintf("client %d: notice/%s", i, boundary), func() bool {
					_, got := clients[i].f.dmPosts()
					return reflect.DeepEqual(got, notice(i, state))
				})
			}
			observeClients := func(boundary string) {
				t.Helper()
				for i := range clients {
					c := &clients[i]
					observeNoDurableMarkers(t, fmt.Sprintf("client %d: durable/%s", i, boundary), c.root, c.f.fe.Outbox.Store, c.f.log, markers)
					for _, conv := range []surface.Conversation{c.f.dm(), chanConv, {Channel: "c9"}, c.f.conv(c.a), c.f.conv(c.b)} {
						for _, call := range c.f.driver.Calls(conv) {
							for kind, marker := range markers {
								if !strings.Contains(isolatedLoginCallText(t, call), marker) {
									continue
								}
								if !strings.HasPrefix(kind, fmt.Sprintf("client-%d-", i)) || conv != c.f.dm() || (call.Op != fake.OpPost && call.Op != fake.OpEdit) {
									t.Errorf("client %d: private-boundary/%s: %s marker escaped", i, boundary, kind)
								}
							}
						}
					}
				}
			}
			update := func(i int) {
				c := &clients[i]
				c.f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Link: c.link, ShowCode: c.code, Expires: loginDeadline, NoCode: true})
			}

			clients[0].f.lostIn(t, clients[0].a, 1, clients[0].dir)
			clients[1].f.lostIn(t, clients[1].a, 1, clients[1].dir)
			// Only client 0 has a second stopped thread; client 1's relay
			// progresses between that thread's event and client 0's link.
			clients[0].f.stopped(t, clients[0].b, 1)
			checkNotice(0, "start", "start")
			checkNotice(1, "start", "start")
			update(1)
			checkNotice(1, "active-link", "link")
			update(0)
			checkNotice(0, "active-link", "link")
			observeClients("active links")

			for _, i := range []int{1, 0} {
				c := &clients[i]
				c.f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Done: relay.Failed, Detail: c.detail})
				// Exercise the existing direct-message entry point without
				// supplying ReplyTo or introducing code-selection behavior.
				c.f.fe.Message(c.f.driver.InjectDirect(owner, "SYNTHETIC-CODE"))
			}
			for i := range clients {
				checkNotice(i, "failed", "failed")
				posts, _ := clients[i].f.dmPosts()
				failed, direct := "The login failed: "+clients[i].detail, "Not waiting for a code."
				if tc.ja[i] {
					failed, direct = "ログインに失敗しました: "+clients[i].detail, "コードは待っていません。"
				}
				if len(posts) != 3 || posts[1].Message.Text != failed || posts[2].Message.Text != direct {
					t.Fatalf("client %d: failure-replies: wrong count, language or outage detail", i)
				}
				if posts[1].Message.ReplyTo == nil || *posts[1].Message.ReplyTo != posts[0].Ref || posts[2].Message.ReplyTo != nil {
					t.Fatalf("client %d: failure-replies: wrong reply reference", i)
				}
			}

			bad, good := tc.failed, 1-tc.failed
			blocked := &clients[bad]
			beforeFailure := len(blocked.f.driver.Calls(blocked.f.dm()))
			// Keep edits refused until explicitly released, so the healthy
			// client's successful notice is observed during the failure.
			blocked.f.driver.Fail(fake.OpEdit, 1_000_000, fmt.Errorf("synthetic private edit refusal"))
			update(bad)
			waitFor(t, "private edit failure observed", func() bool {
				return strings.Contains(strings.Join(blocked.f.log.lines(), "\n"), "synthetic private edit refusal")
			})
			update(good)
			checkNotice(good, "peer-send-failed", "link")
			checkNotice(bad, "send-failed-keeps-prior-notice", "failed")
			observeClients("private send failed")
			for _, i := range []int{good, bad} {
				clients[i].f.fe.LoginUpdate(relay.Update{Agent: "agent", Outage: 1, Done: relay.Expired})
				if i == good {
					checkNotice(i, "expired", "expired")
				}
			}
			// Keep the failed surface refusing edits until its front end
			// stops. Its durable expiry must be shown after reopening;
			// no in-flight secret edit can succeed during release.

			observeClients("expired")

			var originalPosts [2][]fake.Call
			var beforeReopen [2]int
			for i := range clients {
				c := &clients[i]
				c.close()
				if i == bad {
					for _, call := range c.f.driver.Calls(c.f.dm())[beforeFailure:] {
						if hasMarker(isolatedLoginCallText(t, call), markers) {
							t.Error("failed-send: a refused private edit delivered a marker")
						}
					}
					c.f.driver.Fail(fake.OpEdit, 0, nil)
				}
				observeNoDurableMarkers(t, "closed", c.root, nil, c.f.log, markers)
				originalPosts[i], _ = c.f.dmPosts()
				beforeReopen[i] = len(c.f.driver.Calls(c.f.dm()))
			}
			for _, i := range []int{1, 0} {
				c := &clients[i]
				c.f, c.close = openDurableFront(t, c.root, c.f.driver, c.f.log, tc.instance[i], tc.person[i])
				waitFor(t, fmt.Sprintf("client %d: reopened notice", i), func() bool {
					return len(c.f.driver.Calls(c.f.dm())) > beforeReopen[i]
				})
				checkNotice(i, "reopened", "expired")
			}
			// Re-deliver the fixture-supported outage event; a later text
			// event is a barrier proving the reader has consumed the replay.
			for _, i := range []int{0, 1} {
				c := &clients[i]
				c.f.raw(t, c.a, "login_lost", map[string]any{"agent": "agent", "outage": 1, "thread": c.a})
				c.f.event(t, c.a, "text", map[string]any{"text": "synthetic replay barrier", "final": false})
				c.f.postedUntil(t, c.a, "synthetic replay barrier")
			}
			observeClients("reopened and replayed")
			for i := range clients {
				c := &clients[i]
				c.close()
				// Check every call after reopening, including edits caused
				// by replay, after both background loops have stopped.
				for _, call := range c.f.driver.Calls(c.f.dm())[beforeReopen[i]:] {
					if call.Op == fake.OpDelete && call.Ref == originalPosts[i][0].Ref {
						t.Errorf("client %d: once-only: the outage notice was deleted", i)
					}
					if hasMarker(isolatedLoginCallText(t, call), markers) {
						t.Errorf("client %d: restart-replay: a marker was replayed", i)
					}
				}
				posts, current := c.f.dmPosts()
				if !reflect.DeepEqual(current, notice(i, "expired")) {
					t.Errorf("client %d: restart-replay: the final notice changed", i)
				}
				if !reflect.DeepEqual(posts, originalPosts[i]) {
					t.Errorf("client %d: once-only: replay changed the private posts", i)
				}
				observeNoDurableMarkers(t, "replay closed", c.root, nil, c.f.log, markers)
			}
		})
	}
}

// Expected bytes are independent of the production composer/catalog. The
// unset-English case must retain the pre-localization message byte for byte.
func isolatedLoginNotice(ja bool, dir, state, link, code, detail string, twoThreads bool) surface.Message {
	threads, count := "- #1 first\n", 1
	if twoThreads {
		threads, count = threads+"- #2 second\n", 2
	}
	head := fmt.Sprintf("agent on test-instance is logged out.\nIts configuration directory:\n%s\nStopped threads (%d):\n%s", "[verbatim]\n"+dir+"\n[end of verbatim]", count, threads)
	tails := map[string]string{
		"start":   "Press the button for a sign-in link.",
		"link":    "Sign in at " + link + "\nCode to enter there: " + code + "\nNothing to send back here: the login ends by itself once you have signed in, until 03:34 UTC.",
		"failed":  "The login failed: " + detail + "\nPress the button to try again.",
		"expired": "The sign-in link has expired. Press the button for a new one.",
	}
	label := "New link"
	if ja {
		head = fmt.Sprintf("test-instance の agent がログアウトしています。\n設定ディレクトリ:\n%s\n停止したスレッド (%d 件):\n%s", "[verbatim]\n"+dir+"\n[end of verbatim]", count, threads)
		tails = map[string]string{
			"start":   "ボタンを押すとサインインリンクを作ります。",
			"link":    "サインインはこちら: " + link + "\nそこで入力するコード: " + code + "\nここへ送り返すものはありません。03:34 UTC までにサインインすれば、ログインは自動で完了します。",
			"failed":  "ログインに失敗しました: " + detail + "\nボタンを押してやり直してください。",
			"expired": "サインインリンクの期限が切れました。ボタンを押すと新しいリンクを作ります。",
		}
		label = "新しいリンク"
	}
	return surface.Message{Text: head + tails[state], Choices: []surface.Choice{{Label: label, Token: "login:agent#1"}}}
}

// Serialize the entire captured call so a transient leak in a button,
// attachment, link or reference cannot hide behind a clean Text field.
func isolatedLoginCallText(t *testing.T, call fake.Call) string {
	t.Helper()
	b, err := json.Marshal(call)
	if err != nil {
		t.Fatal("private-boundary: could not serialize a captured call")
	}
	return string(b)
}
