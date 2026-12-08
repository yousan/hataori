package chat

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// trustTexts are what a blocked start's message and its outcomes say, as
// functions of the values they pass through.
type trustTexts struct {
	labels   []string
	config   func(files, scope string) string
	choices  func(files, repo, scope string) string
	without  func(who string) string
	trusted  func(who, repo string) string
	closed   func(who string) string
	somebody string
}

// trustEnglish is the English, as the producers built it before they
// rendered it from the catalog (#1964): their expressions, kept here so
// that the English stays byte-identical.
var trustEnglish = trustTexts{
	labels: []string{"Start without this repository's settings", "Trust and start", "Do not start"},
	config: func(files, scope string) string {
		return "\nWhat to do next: " + `list ` + files + ` under "trust_files" of the scope "` + scope + `" in hataori's config, and start again.`
	},
	choices: func(files, repo, scope string) string {
		config := `list ` + files + ` under "trust_files" of the scope "` + scope + `" in hataori's config, and start again.`
		return "\nWhat to do next: choose below." +
			"\n- " + "Start without this repository's settings" + ": the thread runs without the repository's own settings files, so their hooks and commands never run; " +
			"it still reads the code and its instructions. Every later start of this thread does the same." +
			"\n- " + "Trust and start" + " (the owner only): trust " + files + " for this channel's threads on " + repo + ", and start." +
			"\n- " + "Do not start" + ": close this thread." +
			"\nOr " + config
	},
	without: func(who string) string { return "Started without this repository's settings by " + who + "." },
	trusted: func(who, repo string) string {
		return "Trusted by " + who + " for this channel's threads on " + repo + ": starting again."
	},
	closed:   func(who string) string { return "Not started: closed by " + who + "." },
	somebody: "a person",
}

var trustJapanese = trustTexts{
	labels: []string{"このリポジトリの設定を使わずに開始", "信頼して開始", "開始しない"},
	config: func(files, scope string) string {
		return "\n次の操作: hataori の設定で、スコープ \"" + scope + "\" の \"trust_files\" に " + files + " を指定してから、再度開始してください。"
	},
	choices: func(files, repo, scope string) string {
		return "\n次の操作: 以下から選んでください。" +
			"\n- このリポジトリの設定を使わずに開始: リポジトリ独自の設定ファイルを使わずにスレッドを実行するため、そのフックやコマンドは実行されません。コードと指示は読み込みます。このスレッドは以降も同じ方法で開始します。" +
			"\n- 信頼して開始（オーナーのみ）: " + repo + " に対するこのチャンネルのスレッドで " + files + " を信頼し、開始します。" +
			"\n- 開始しない: このスレッドを閉じます。" +
			"\nまたは、hataori の設定で、スコープ \"" + scope + "\" の \"trust_files\" に " + files + " を指定してから、再度開始してください。"
	},
	without: func(who string) string {
		return who + " がこのリポジトリの設定を使わずに開始しました。"
	},
	trusted: func(who, repo string) string {
		return who + " が " + repo + " に対するこのチャンネルのスレッドで信頼を許可しました。再度開始します。"
	},
	closed:   func(who string) string { return "開始しませんでした。" + who + " が閉じました。" },
	somebody: "あるユーザー",
}

// A blocked start's message, with and without buttons, reads in the
// language of the thread's scope: Japanese in a scope set to ja, English
// in a scope with no language, byte-identical to before when no language
// is set anywhere. The tokens are the same in both, and the files, the
// scope's name and the repository are passed through as they are, even
// when they look like the catalog's own fields.
func TestTheBlockedStartsMessageInTheScopesLanguage(t *testing.T) {
	files := []string{`{{.scope}}.json`, `設定 "x".json`}
	joined := strings.Join(files, ", ")
	repo := "https://example.com/{{.repo}}.git"
	const jaScope, plain = `{{.files}} "ja"`, "plain"
	for _, tc := range []struct {
		name, scope string
		languages   map[string]string // by scope
		want        trustTexts
	}{
		{"no language anywhere", plain, nil, trustEnglish},
		{"ja on the scope", jaScope, map[string]string{jaScope: "ja"}, trustJapanese},
		{"ja on another scope", plain, map[string]string{jaScope: "ja"}, trustEnglish},
	} {
		for _, buttons := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/buttons=%v", tc.name, buttons), func(t *testing.T) {
				f := newFront(t, workspaces{})
				f.fe.Scopes[jaScope] = Scope{Enabled: true, Language: tc.languages[jaScope]}
				f.fe.Scopes[plain] = Scope{Enabled: true, Language: tc.languages[plain]}
				if !buttons {
					l := f.driver.Limits()
					l.MaxChoices = 0
					f.driver.SetLimits(l)
				}
				sf := startFailed{pos: 7, thread: 3, scope: tc.scope, session: 1, reason: "blocked at start", detail: "the dialog", trust: files}
				m := f.fe.failedMessage(sf, repo, true)
				if !buttons {
					if want := f.fe.failedText(sf) + tc.want.config(joined, tc.scope); m.Text != want || len(m.Choices) != 0 {
						t.Fatalf("got %q %v\nwant %q", m.Text, m.Choices, want)
					}
					return
				}
				if want := f.fe.failedText(sf) + tc.want.choices(joined, repo, tc.scope); m.Text != want {
					t.Fatalf("got  %q\nwant %q", m.Text, want)
				}
				if len(m.Choices) != 3 {
					t.Fatalf("choices %v", m.Choices)
				}
				for i, token := range []string{"trust:3#7:without", "trust:3#7:trust", "trust:3#7:close"} {
					if m.Choices[i].Label != tc.want.labels[i] || m.Choices[i].Token != token {
						t.Errorf("choice %d: %+v, want %q %q", i, m.Choices[i], tc.want.labels[i], token)
					}
				}
			})
		}
	}
}

// Who chose what, wherever they did, is said in the language of the
// thread's scope; the person's principal and the repository are passed
// through as they are, and a choice without one names somebody.
func TestTheChosenOutcomesInTheScopesLanguage(t *testing.T) {
	const repo = "https://example.com/r.git"
	for _, tc := range []struct {
		name       string
		here, then string // the languages of the thread's scope and of another
		want       trustTexts
	}{
		{"no language anywhere", "", "", trustEnglish},
		{"ja on the scope", "ja", "", trustJapanese},
		{"ja on another scope", "", "ja", trustEnglish},
	} {
		for _, who := range []string{"ada {{.who}}", ""} {
			for choice, want := range map[control.StartChoice]func(who string) string{
				control.StartWithoutSettings: tc.want.without,
				control.StartTrusted:         func(who string) string { return tc.want.trusted(who, repo) },
				control.StartClosed:          tc.want.closed,
			} {
				t.Run(fmt.Sprintf("%s/%s/%q", tc.name, choice, who), func(t *testing.T) {
					f := newFront(t, workspaces{})
					f.fe.Scopes[channel] = Scope{Enabled: true, Language: tc.here}
					f.fe.Scopes["c2"] = Scope{Enabled: true, Language: tc.then}
					id, _ := f.started(t)
					f.showing(t)
					blocked := f.event(t, id, "state", map[string]any{"from": "creating", "to": "failed", "reason": "blocked at start",
						"detail": "the dialog", "trust": []string{".agent/settings.json"}})
					var msg fake.Call
					waitFor(t, "the choices", func() bool {
						for _, c := range f.driver.Calls(f.conv(id)) {
							if c.Op == fake.OpPost && len(c.Message.Choices) == 3 {
								msg = c
								return true
							}
						}
						return false
					})
					for i, choice := range []string{"without", "trust", "close"} {
						token := fmt.Sprintf("trust:%d#%d:%s", id, blocked, choice)
						if c := msg.Message.Choices[i]; c.Label != tc.want.labels[i] || c.Token != token {
							t.Errorf("posted choice %d: %+v, want %q %q", i, c, tc.want.labels[i], token)
						}
					}
					if !strings.HasSuffix(msg.Message.Text, tc.want.choices(".agent/settings.json", repo, channel)) {
						t.Errorf("posted %q", msg.Message.Text)
					}
					f.event(t, id, "start_chosen", map[string]any{"event": blocked, "choice": choice, "principal": who, "via": "dashboard"})
					if err := f.fe.Outbox.Write(context.Background(), row(1<<40, 0, f.conv(id), "marker")); err != nil {
						t.Fatal(err)
					}
					f.postedUntil(t, id, "marker")
					var got []string
					waitFor(t, "the buttons to go", func() bool {
						got = nil
						for _, c := range f.driver.Calls(f.conv(id)) {
							if c.Op == fake.OpEdit && c.Ref == msg.Ref && len(c.Message.Choices) == 0 {
								got = append(got, c.Message.Text)
							}
						}
						return len(got) > 0
					})
					named := who
					if named == "" {
						named = tc.want.somebody
					}
					if len(got) != 1 || got[0] != want(named) {
						t.Fatalf("edits %q, want %q", got, want(named))
					}
				})
			}
		}
	}
}

// A press of a button posted before its labels were translated still
// works in a scope set to ja: its token is all that it carries, and the
// outcome is said in Japanese.
func TestAnOldTrustButtonWorksInAJapaneseScope(t *testing.T) {
	ctx := context.Background()
	f := newFront(t, workspaces{})
	f.fe.Scopes[channel] = Scope{Enabled: true, Language: "ja"}
	id, _ := f.started(t)
	f.showing(t)
	if err := f.core.Machine.Apply(ctx, f.runner.all()[0].Session, session.Input{Kind: session.AgentEvent,
		Agent: agent.Event{Seq: 1, Kind: agent.SessionEnded, Reason: agent.BlockedAtStart, Text: "blocked", Trust: []string{".agent/settings.json"}}}); err != nil {
		t.Fatal(err)
	}
	var msg fake.Call
	waitFor(t, "the choices", func() bool {
		for _, c := range f.driver.Calls(f.conv(id)) {
			if c.Op == fake.OpPost && len(c.Message.Choices) == 3 {
				msg = c
				return true
			}
		}
		return false
	})
	d, err := f.core.As(control.Caller{Principal: "owner", Scopes: []string{channel}, May: control.OpRead}).Thread(ctx, id, 0, 0)
	if err != nil || d.FailedStart == nil {
		t.Fatalf("%+v %v", d.FailedStart, err)
	}
	// The token as the English message offered it.
	f.fe.Choice(surface.Selection{Ref: msg.Ref, Author: fake.Person(owner), Token: fmt.Sprintf("trust:%d#%d:trust", id, d.FailedStart.Event)})
	waitFor(t, "a start again", func() bool { return len(f.runner.all()) == 2 })
	want := " が https://example.com/r.git に対するこのチャンネルのスレッドで信頼を許可しました。再度開始します。"
	deadline := time.Now().Add(5 * time.Second)
	for {
		var got []string
		for _, c := range f.driver.Calls(f.conv(id)) {
			if c.Op == fake.OpEdit && c.Ref == msg.Ref && len(c.Message.Choices) == 0 {
				got = append(got, c.Message.Text)
			}
		}
		if len(got) == 1 && strings.HasSuffix(got[0], want) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("edits %q, want one that ends with %q", got, want)
		}
		time.Sleep(2 * time.Millisecond)
	}
}
