package chat

import (
	"bytes"
	"context"
	"fmt"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/relay"
)

func loginComposerForTest(t *testing.T, language string) *loginTextComposer {
	t.Helper()
	c, err := newLoginTextComposer(language)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestLoginTextCommittedExamples(t *testing.T) {
	for _, language := range []string{"en", "ja"} {
		for _, name := range []string{"start", "code-entry", "device-code", "expired", "failed", "restored"} {
			t.Run(language+"/"+name, func(t *testing.T) {
				p := loginOutagePresentation{
					Agent: "agent", Instance: "test-instance", State: name,
					ConfigDirectory: "[verbatim]\nexample-config\n[end of verbatim]",
					Threads:         []string{"#1 first", "#2 second"},
					Detail:          "example failure detail",
					Deadline:        time.Date(2026, 1, 2, 21, 34, 59, 0, time.FixedZone("example", 9*60*60)),
				}
				if name == "code-entry" || name == "device-code" {
					p.State, p.Link = "link", "https://login.example.invalid/device?state=EXAMPLE"
				}
				if name == "device-code" {
					p.Code, p.NoCode = "WXYZ-0000", true
				}
				got, err := loginComposerForTest(t, language).outage(p)
				if err != nil {
					t.Fatal(err)
				}
				want, err := os.ReadFile(filepath.Join("textcatalog/testdata/login/examples", name+"."+language+".txt"))
				if err != nil {
					t.Fatal(err)
				}
				if got.Text != string(want) {
					t.Error("text differs from the committed composition example")
				}
				label := map[string]string{"en": "New link", "ja": "新しいリンク"}[language]
				if name == "restored" {
					label = ""
				}
				if got.NewLinkLabel != label {
					t.Error("wrong new-link label")
				}
			})
		}
	}
}

// Compare against the unchanged producer itself, including its whitespace,
// fallback thread names, verbatim directory wrapper, time and button rules.
// The fixture supplies normalized application values; no service output is parsed.
func TestLoginTextEnglishMatchesProducer(t *testing.T) {
	f := newFront(t, workspaces{}, withRelay(&fakeRelay{}))
	ctx := context.Background()
	ids := make([]control.ThreadID, 17)
	for i := range ids {
		ids[i] = f.bareThread(t, fmt.Sprintf("login-text-%d", i))
	}
	// The first thread is missing: the producer falls back to its number,
	// including when the list is long enough to exercise overflow.
	ids[0] = 99999
	c := loginComposerForTest(t, "en")
	for vi, value := range []string{"ordinary", "日本語\n\n二行目", "{{.link}} <&> {{template \"x\"}}\n"} {
		if _, err := f.fe.Outbox.Store.DB.Exec(`UPDATE threads SET title = ?`, value); err != nil {
			t.Fatal(err)
		}
		for _, n := range []int{0, 1, 15, 16, 17} {
			for _, state := range []string{"start", "restored", "no-relay", "expired", "failed", "link"} {
				for _, directory := range []string{"", value} {
					for _, code := range []string{"", value + "-code"} {
						for _, noCode := range []bool{false, true} {
							name := fmt.Sprintf("value%d/threads%d/%s/dir%t/code%t/noCode%t", vi, n, state, directory != "", code != "", noCode)
							t.Run(name, func(t *testing.T) {
								p := loginOutagePresentation{
									Agent: "agent-" + value, Instance: value, State: state,
									Code: code, NoCode: noCode, Detail: value,
									Deadline: time.Date(2026, 1, 1, 1, 2, 59, 0, time.FixedZone("offset", 9*60*60)),
								}
								o := outage{id: 1, agent: p.Agent, dir: directory, threads: ids[:n], closed: state == "restored"}
								if directory != "" {
									p.ConfigDirectory = f.fe.verbatim(directory)
								}
								for _, id := range o.threads {
									thread := fmt.Sprintf("#%d", id)
									if id != 99999 {
										thread += " " + value
									}
									p.Threads = append(p.Threads, thread)
								}
								flow := &loginFlow{showCode: code, noCode: noCode, detail: value, expires: p.Deadline}
								if state == "link" {
									p.Link, flow.link = value+"-link", value+"-link"
								}
								if state == "expired" || state == "failed" {
									flow.done = relay.Outcome(state)
								}
								f.fe.Relay = &fakeRelay{}
								if state == "no-relay" {
									f.fe.Relay = nil
								}
								f.fe.Instance = p.Instance
								f.fe.loginState().flows[loginKey{o.agent, o.id}] = flow
								// The pre-catalog producer is kept as the
								// fallback; the message without a language
								// set is the composer's.
								want := englishLoginMessage(f.fe.loginPresentation(ctx, o), loginKey{o.agent, o.id}.token())
								got, err := c.outage(p)
								if err != nil || got.Text != want.Text {
									t.Fatal("English differs from the pre-catalog producer")
								}
								if shown := f.fe.loginMessage(ctx, o); !reflect.DeepEqual(shown, want) {
									t.Fatal("the message without a language differs from the pre-catalog producer")
								}
								label := ""
								if len(want.Choices) != 0 {
									label = want.Choices[0].Label
								}
								if got.NewLinkLabel != label {
									t.Error("label differs from the current producer")
								}
							})
						}
					}
				}
			}
		}
	}
}

func TestLoginTextReplies(t *testing.T) {
	cases := []struct {
		id, param, en, ja string
	}{
		{"login.reply.refused", "detail", "The code was refused: %s", "コードが拒否されました: %s"},
		{"login.reply.logged_in", "", "Logged in again.", "再ログインしました。"},
		{"login.reply.failed", "detail", "The login failed: %s", "ログインに失敗しました: %s"},
		{"login.direct.code_not_taken", "error", "The code was not taken: %s", "コードを受け付けられませんでした: %s"},
		{"login.direct.not_waiting", "", "Not waiting for a code.", "コードは待っていません。"},
		{"login.direct.several_waiting", "", "More than one login waits for a code: send it as a reply to the message whose link you used.", "コードを待っているログインが複数あります。使ったリンクのメッセージへの返信としてコードを送ってください。"},
		{"login.direct.not_a_code", "", "That does not look like a code: a code is one word without spaces.", "コードではないようです。コードは空白を含まない 1 語です。"},
		{"login.direct.no_new_link", "error", "No new link: %s", "新しいリンクを作れませんでした: %s"},
	}
	for _, language := range []string{"en", "ja"} {
		for _, tc := range cases {
			for vi, value := range []string{"ordinary", "日本語\n\n詳細", "{{.detail}} <&> %s\n"} {
				t.Run(fmt.Sprintf("%s/%s/value%d", language, tc.id, vi), func(t *testing.T) {
					params := map[string]string{}
					want := tc.en
					if language == "ja" {
						want = tc.ja
					}
					if tc.param != "" {
						params[tc.param] = value
						want = fmt.Sprintf(want, value)
					}
					got, err := loginComposerForTest(t, language).reply(tc.id, params)
					if err != nil || got != want {
						t.Fatal("reply differs from the expected translation and literal value")
					}
				})
			}
		}
	}
}

func TestLoginTextJapaneseOpaqueValuesAndThreadBound(t *testing.T) {
	c := loginComposerForTest(t, "ja")
	for vi, value := range []string{"ordinary", "日本語\n\n詳細", "{{.link}} <&> {{.code}}\n"} {
		for _, n := range []int{0, 1, 15, 16, 17} {
			for _, state := range []string{"start", "restored", "no-relay", "expired", "failed", "link"} {
				for _, noCode := range []bool{false, true} {
					t.Run(fmt.Sprintf("value%d/%s/threads%d/noCode%t", vi, state, n, noCode), func(t *testing.T) {
						p := loginOutagePresentation{Agent: value + "AGENT", Instance: value + "INSTANCE", ConfigDirectory: value + "DIR",
							State: state, Link: value + "LINK", Code: value + "CODE", Detail: value + "DETAIL", NoCode: noCode}
						for i := 0; i < n; i++ {
							p.Threads = append(p.Threads, fmt.Sprintf("#%d %sTITLE%d", i+1, value, i+1))
						}
						got, err := c.outage(p)
						if err != nil {
							t.Fatal(err)
						}
						prefix := p.Instance + " の " + p.Agent + " がログアウトしています。\n設定ディレクトリ:\n" + p.ConfigDirectory + "\n" + fmt.Sprintf("停止したスレッド (%d 件):\n", n)
						for i, thread := range p.Threads {
							if i == 15 {
								prefix += fmt.Sprintf("…ほか %d 件。\n", n-15)
								break
							}
							prefix += "- " + thread + "\n"
						}
						tail := map[string]string{
							"start": "ボタンを押すとサインインリンクを作ります。", "restored": "再ログインしました。",
							"no-relay": "ホスト上でエージェントにログインし直してください。",
							"expired":  "サインインリンクの期限が切れました。ボタンを押すと新しいリンクを作ります。",
							"failed":   "ログインに失敗しました: " + p.Detail + "\nボタンを押してやり直してください。",
						}[state]
						if state == "link" {
							tail = "サインインはこちら: " + p.Link + "\nそこで入力するコード: " + p.Code + "\n"
							if noCode {
								tail += "ここへ送り返すものはありません。00:00 UTC までにサインインすれば、ログインは自動で完了します。"
							} else {
								tail += "サインイン後に表示されるコードを、00:00 UTC までにここへ送ってください。"
							}
						}
						if got.Text != prefix+tail {
							t.Fatal("Japanese composition, thread bound or opaque value changed")
						}
					})
				}
			}
		}
	}
}

// Capture both standard logging APIs. Successful results may contain synthetic
// secrets; failures and diagnostics must not. No test failure prints the values.
func TestLoginTextSecretsStayInMemory(t *testing.T) {
	var diagnostics bytes.Buffer
	previousLogger, previousOutput := slog.Default(), log.Writer()
	previousFlags := log.Flags()
	slog.SetDefault(slog.New(slog.NewTextHandler(&diagnostics, nil)))
	log.SetOutput(&diagnostics)
	t.Cleanup(func() {
		slog.SetDefault(previousLogger)
		log.SetOutput(previousOutput)
		log.SetFlags(previousFlags)
	})
	const marker = "SYNTHETIC_LOGIN_SECRET_{{.link}}"
	for _, language := range []string{"en", "ja"} {
		c := loginComposerForTest(t, language)
		p := loginOutagePresentation{Agent: "agent", Instance: "instance", State: "link", Link: marker + "LINK", Code: marker + "CODE"}
		got, err := c.outage(p)
		if err != nil || strings.Count(got.Text, marker+"LINK") != 1 || strings.Count(got.Text, marker+"CODE") != 1 {
			t.Fatal("link or code was lost, duplicated or interpreted")
		}
		p.State, p.Detail = "failed", marker+"DETAIL"
		got, err = c.outage(p)
		if err != nil || strings.Count(got.Text, marker+"DETAIL") != 1 || strings.Contains(got.Text, marker+"LINK") || strings.Contains(got.Text, marker+"CODE") {
			t.Fatal("failed outage did not retain only its displayed secret-bearing detail")
		}
		for _, id := range []string{"login.reply.refused", "login.reply.failed", "login.direct.code_not_taken", "login.direct.no_new_link"} {
			key := "detail"
			if strings.HasPrefix(id, "login.direct.") {
				key = "error"
			}
			text, err := c.reply(id, map[string]string{key: marker})
			if err != nil || strings.Count(text, marker) != 1 {
				t.Fatal("reply lost or duplicated a secret-bearing detail")
			}
		}
		check := func(text string, err error) {
			t.Helper()
			if text != "" || err == nil || strings.Contains(fmt.Sprintf("%v %+v %#v", err, err, err), marker) {
				t.Fatal("invalid input returned text or unsafe diagnostics")
			}
			slog.Error("expected failure", "err", err)
			log.Print(err)
		}
		for _, language := range []string{"", "fr", marker} {
			_, err := newLoginTextComposer(language)
			check("", err)
		}
		for _, id := range []string{"", marker, "login.button.new_link", "login.outage.failed"} {
			text, err := c.reply(id, map[string]string{marker: marker})
			check(text, err)
		}
		for _, params := range []map[string]string{nil, {marker: marker}, {"detail": marker, marker: marker}} {
			text, err := c.reply("login.reply.failed", params)
			check(text, err)
		}
		text, err := c.reply("login.reply.logged_in", map[string]string{marker: marker})
		check(text, err)
		for _, state := range []string{"", marker, "link"} {
			p.State, p.Link = state, ""
			out, err := c.outage(p)
			check(out.Text+out.NewLinkLabel, err)
		}
	}
	if strings.Contains(diagnostics.String(), marker) {
		t.Fatal("synthetic secret reached captured diagnostics")
	}
}
