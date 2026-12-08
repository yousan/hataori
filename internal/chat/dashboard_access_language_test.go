package chat

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// This is a typed control-API fake, not a parser of service output. All
// identities and URLs below are isolated fixtures; no listener is started.
type accessLanguageAPI struct {
	control.API
	status   control.DashboardSetupStatus
	err      error
	requests []control.DashboardSetupRequest
	callers  []control.Caller
	links    int
}

func (a *accessLanguageAPI) DashboardSetup(_ context.Context, r control.DashboardSetupRequest) (control.DashboardSetupStatus, error) {
	a.requests = append(a.requests, r)
	return a.status, a.err
}

func (a *accessLanguageAPI) SignInLink(context.Context, control.Way) (string, error) {
	a.links++
	return "https://dashboard.example/signin#t=" + testToken, nil
}

func accessLanguageFront(t *testing.T, instance, person, scope string) (*front, *accessLanguageAPI) {
	t.Helper()
	f := newFront(t, workspaces{}, func(fe *FrontEnd) {
		fe.Language = instance
		fe.Scopes[channel] = Scope{Enabled: true, Language: scope}
		// The owner is a different recipient and must not select this DM's language.
		fe.People = people.New([]people.Person{
			{Name: "owner", Language: "en", IDs: []string{"chat:" + owner}},
			{Name: "member", Language: person, IDs: []string{"chat:" + hook}},
		}, "owner", map[string][]string{channel: {"member"}})
	})
	a := &accessLanguageAPI{}
	base := f.fe.API
	f.fe.API = func(c control.Caller) control.API {
		a.API = base(c)
		a.callers = append(a.callers, c)
		return a
	}
	return f, a
}

const accessHelpEN = ". Without a reference, these recover your latest request in the current authenticated scope. Status sends no owner notice; resume can retry only a confirmed non-delivery within finite limits."
const accessHelpJA = " を使用してください。参照番号を省略すると、現在認証されているスコープで自分の最新申請を復元します。status は所有者に通知しません。resume は未配信と確認できた場合だけ、有限の制限内で再試行できます。"

func accessExpectedHelp(ja, commands bool, trigger string) string {
	route := "this bot's dashboard command with action request-status or request-resume"
	if ja {
		route = "このボットの dashboard コマンドで action に request-status または request-resume を指定"
	}
	if !commands {
		route = trigger + " dashboard request-status [reference] or " + trigger + " dashboard request-resume [reference]"
	}
	if ja {
		return "\n" + route + accessHelpJA
	}
	return "\nUse " + route + accessHelpEN
}

func accessPrivateText(t *testing.T, f *front) string {
	t.Helper()
	direct, err := f.driver.OpenDirect(context.Background(), hook)
	if err != nil {
		t.Fatal(err)
	}
	posts := postsIn(f.driver, direct)
	if len(posts) != 1 || len(postsIn(f.driver, chanConv)) != 0 {
		t.Fatalf("expected one private response: private=%q public=%q", posts, postsIn(f.driver, chanConv))
	}
	return posts[0]
}

func TestDashboardAccessLanguageDelivery(t *testing.T) {
	for _, lang := range []struct {
		instance, person, scope string
		ja                      bool
	}{
		{"", "", "ja", false}, {"en", "", "ja", false},
		{"ja", "", "en", true}, {"en", "ja", "en", true}, {"ja", "en", "ja", false},
	} {
		for _, commands := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/%s/%s/commands=%t", lang.instance, lang.person, lang.scope, commands), func(t *testing.T) {
				f, a := accessLanguageFront(t, lang.instance, lang.person, lang.scope)
				f.driver.SetLimits(surface.Limits{Commands: commands})
				f.fe.Trigger = "!go{{.route}}"
				s := control.DashboardSetupStatus{
					Reference: "ref{{.version}}", Version: "v{{.scope}}", Scope: "scope\"\n{{.reference}}", Route: "web{{.state}}",
					State: "pending", Notification: "deferred", NotificationOutcome: "not_delivered", Attempts: 12, RetryAt: 1900000001,
					Message: "Approved {{.reference}} {{if .ready}}%s{{end}}\nbackend text\n",
				}
				a.status = s
				c := f.command(chanConv, fake.Person(hook), "status", dashboardCommand, surface.Arg{Name: "action", Value: "request-status"})
				got := accessPrivateText(t, f)
				want := fmt.Sprintf("Dashboard access request %s\nScope: %q\nRoute: %s\nVersion: %s\nState: pending\nApproval: false\nSelected listener observed ready: false\nOwner notification: deferred\nLast delivery outcome: not_delivered\nAttempts: 12\n%s\nretry_at: 1900000001 (Unix seconds)", s.Reference, s.Scope, s.Route, s.Version, s.Message)
				if lang.ja {
					want = fmt.Sprintf("ダッシュボード利用申請 %s\nスコープ: %q\n経路: %s\nバージョン: %s\n状態: 保留中\n承認: false\n選択した待受の稼働確認済み: false\n所有者への通知: 延期中\n前回の配信結果: 未配信\n試行回数: 12\n%s\nretry_at: 1900000001 (Unix 秒)", s.Reference, s.Scope, s.Route, s.Version, s.Message)
				}
				want += accessExpectedHelp(lang.ja, commands, f.fe.Trigger)
				if got != want {
					t.Fatalf("response:\ngot  %q\nwant %q", got, want)
				}
				// Successful private completion is durable; a replay neither reruns
				// the request nor posts another DM, even after rebuilding the frontend.
				old := f.fe
				f.fe = &FrontEnd{Name: old.Name, Driver: old.Driver, People: old.People, Log: old.Log,
					Outbox: old.Outbox, Scopes: old.Scopes, API: old.API}
				f.fe.Command(c)
				if len(a.requests) != 1 || a.requests[0].Scope != channel || a.requests[0].Action != "request-status" || a.links != 0 {
					t.Fatalf("changed request/receipt behavior: %+v, links=%d", a.requests, a.links)
				}
				if a.callers[0].From != "chat:"+hook || a.callers[0].May != control.OpDashboardRequest {
					t.Fatalf("changed caller: %+v", a.callers[0])
				}
				accessPrivateText(t, f)
			})
		}
	}
}

func TestDashboardAccessLanguageResumeConditions(t *testing.T) {
	grant := &control.DashboardGrant{Reference: "ref", Version: "v", Scope: channel, Identity: "chat:" + hook}
	for _, tc := range []struct {
		state       string
		granted     bool
		ready       bool
		grant       *control.DashboardGrant
		action      string
		wantLink    bool
		wantStateJA string
	}{
		{"pending", false, false, nil, "request-resume", false, "保留中"},
		{"approved", true, false, grant, "request-resume", false, "承認済み"},
		{"approved", true, true, grant, "request-resume", true, "承認済み"},
		{"approved", true, true, nil, "request-resume", false, "承認済み"},
		{"pending", false, true, grant, "request-resume", false, "保留中"},
		{"denied", false, false, nil, "request-resume", false, "拒否済み"},
		{"revoked", false, false, nil, "request-resume", false, "取り消し済み"},
		{"approved", true, true, grant, "request-status", false, "承認済み"},
		{"unknown{{.state}}", false, false, nil, "request-resume", false, "unknown{{.state}}"},
	} {
		t.Run(fmt.Sprintf("%s/%t/%t/grant=%t/%s", tc.state, tc.granted, tc.ready, tc.grant != nil, tc.action), func(t *testing.T) {
			f, a := accessLanguageFront(t, "en", "ja", "en")
			a.status = control.DashboardSetupStatus{Reference: "ref", Version: "v", State: tc.state, Route: "web", Granted: tc.granted, Ready: tc.ready, Grant: tc.grant}
			f.command(chanConv, fake.Person(hook), "resume", dashboardCommand, surface.Arg{Name: "action", Value: tc.action}, surface.Arg{Name: "reference", Value: "ref"})
			text := accessPrivateText(t, f)
			if (a.links == 1) != tc.wantLink || strings.Contains(text, testToken) != tc.wantLink {
				t.Fatalf("link dispatch: links=%d text=%q", a.links, text)
			}
			if !tc.wantLink && !strings.Contains(text, "\n状態: "+tc.wantStateJA+"\n承認: "+fmt.Sprint(tc.granted)+"\n選択した待受の稼働確認済み: "+fmt.Sprint(tc.ready)) {
				t.Fatalf("status lost decision/readiness: %q", text)
			}
			if tc.wantLink && !reflect.DeepEqual(a.callers[1].DashboardGrant, grant) {
				t.Fatal("resume changed the grant")
			}
			if a.requests[0].Reference != "ref" || a.requests[0].Scope != "" {
				t.Fatalf("reference routing changed: %+v", a.requests[0])
			}
		})
	}
}

func TestDashboardAccessLanguageMissingReferenceAndFailures(t *testing.T) {
	for _, ja := range []bool{false, true} {
		for _, failure := range []string{"", "forbidden", "unconfirmed"} {
			t.Run(fmt.Sprintf("ja=%t/%s", ja, failure), func(t *testing.T) {
				person := "en"
				if ja {
					person = "ja"
				}
				f, a := accessLanguageFront(t, "en", person, "en")
				a.status = control.DashboardSetupStatus{Message: "opaque {{.reference}}\n", RetryAt: 1900000001}
				want := a.status.Message + "\nretry_at: 1900000001 (Unix seconds)" + accessExpectedHelp(false, false, f.fe.Trigger)
				if ja {
					want = a.status.Message + "\nretry_at: 1900000001 (Unix 秒)" + accessExpectedHelp(true, false, f.fe.Trigger)
				}
				switch failure {
				case "forbidden":
					a.err = control.ErrForbidden
					want = "Only a named person already allowed in the requested scope may inspect their own pending request. A reference grants no permission. No dashboard access was granted."
					if ja {
						want = "指定したスコープですでに許可されている記名ユーザーだけが、自分の保留申請を確認できます。参照番号は権限を与えません。ダッシュボードへのアクセスは許可されていません。"
					}
				case "unconfirmed":
					a.err = errors.New("private API failure")
					want = "Dashboard request status could not be confirmed. Use this bot's request-status action to recover your latest authenticated request; do not forward another person's link."
					if ja {
						want = "ダッシュボード申請の状態を確認できませんでした。このボットの request-status アクションで、現在認証されている自分の最新申請を復元してください。他の人のリンクを転送しないでください。"
					}
				}
				f.command(chanConv, fake.Person(hook), "missing", dashboardCommand, surface.Arg{Name: "action", Value: "request-status"})
				if got := accessPrivateText(t, f); got != want || a.links != 0 {
					t.Fatalf("got %q, want %q; links=%d", got, want, a.links)
				}
			})
		}
	}
}

func TestDashboardAccessLanguagePrivateFailure(t *testing.T) {
	for _, lang := range []struct {
		instance, person, scope string
		ja                      bool
	}{{"", "ja", "", false}, {"en", "en", "ja", true}, {"ja", "ja", "en", false}, {"ja", "en", "", true}} {
		for _, failure := range []string{"open", "post"} {
			for _, commands := range []bool{false, true} {
				for _, action := range []string{"request-status", "request-review"} {
					t.Run(fmt.Sprintf("%s/%s/%s/%s/commands=%t/%s", lang.instance, lang.person, lang.scope, failure, commands, action), func(t *testing.T) {
						f, a := accessLanguageFront(t, lang.instance, lang.person, lang.scope)
						a.status = control.DashboardSetupStatus{
							Reference: "private-reference", Version: "private-version", Scope: "private-scope", Route: "private-route",
							Requester: "private-requester", Identity: "private-identity", State: "approved", Granted: true,
							Message: "https://private.example/signin#t=" + testToken,
							Grant:   &control.DashboardGrant{Instance: "private-instance", Reference: "private-grant"},
						}
						if failure == "open" {
							f.driver.Fail(fake.OpOpenDirect, 1, surface.ErrRefused)
						} else {
							f.fe.Driver = echoing{f.driver}
						}
						var replay func()
						if commands {
							c := f.command(chanConv, fake.Person(hook), "failure", dashboardCommand, surface.Arg{Name: "action", Value: action})
							replay = func() { f.fe.Command(c) }
						} else {
							in := f.deliver(chanConv, fake.Person(hook), f.fe.Trigger+" dashboard "+action)
							replay = func() { f.fe.Message(in) }
						}
						replay()
						f.settled(t, chanConv)
						recovery := "request-status or request-resume"
						if action == "request-review" {
							recovery = "request-review with the exact reference/version you retained privately"
							if lang.ja {
								recovery = "非公開で保持している正確な reference/version を指定した request-review"
							}
						}
						want := "Dashboard response could not be delivered privately. This delivery failure does not confirm the current access decision. Allow direct messages and use this bot's dashboard " + recovery + " command to check the current private state."
						if lang.ja {
							want = "ダッシュボードの応答を非公開で配信できませんでした。この配信失敗から現在のアクセス判断は確認できません。ダイレクトメッセージを許可し、このボットの dashboard " + recovery + " コマンドで現在の非公開の状態を確認してください。"
						}
						var public []string
						for _, call := range f.driver.Calls(chanConv) {
							if call.Op == fake.OpPost && call.Message.Text != "marker" {
								public = append(public, call.Message.Text)
							}
						}
						if len(public) != 1 || public[0] != want || len(a.requests) != 1 || a.links != 0 {
							t.Fatalf("unsafe fallback/retry: public=%q requests=%d links=%d", public, len(a.requests), a.links)
						}
						direct, _ := f.driver.OpenDirect(context.Background(), hook)
						if len(postsIn(f.driver, direct)) != 0 {
							t.Fatal("failed delivery unexpectedly posted private content")
						}
						rows, err := f.fe.Outbox.Store.DB.Query(`SELECT message FROM chat_outbox`)
						if err != nil {
							t.Fatal(err)
						}
						var durable []string
						for rows.Next() {
							var text string
							if err := rows.Scan(&text); err != nil {
								t.Fatal(err)
							}
							durable = append(durable, text)
						}
						if err := rows.Err(); err != nil {
							t.Fatal(err)
						}
						rows.Close()
						var receipts int
						if err := f.fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM chat_notices WHERE message LIKE 'dashboard-delivered:%'`).Scan(&receipts); err != nil || receipts != 0 {
							t.Fatalf("failed delivery recorded completion: %d, %v", receipts, err)
						}
						for _, text := range append(append(public, durable...), strings.Join(f.log.lines(), "\n")) {
							for _, secret := range []string{"private-", "private.example", testToken, "{{.", "chat:" + hook} {
								if strings.Contains(text, secret) {
									t.Fatalf("private content escaped: %q", secret)
								}
							}
						}
					})
				}
			}
		}
	}
}

func TestDashboardAccessLanguageKnownAndOpaqueCodes(t *testing.T) {
	for _, tc := range []struct{ code, want string }{
		{"pending", "保留中"}, {"approved", "承認済み"}, {"denied", "拒否済み"}, {"revoked", "取り消し済み"},
		{"superseded", "置き換え済み"}, {"authorization_changed", "権限変更あり"}, {"not_recorded", "未記録"},
		{"", ""}, {"future_state", "future_state"}, {"{{.approved}}", "{{.approved}}"},
	} {
		for _, language := range []string{"en", "ja"} {
			t.Run(language+"/state/"+tc.code, func(t *testing.T) {
				x := newDashboardAccessText(language, nil)
				want := tc.code
				if language == "ja" {
					want = tc.want
				}
				if got := x.state(tc.code); got != want || x.err != nil {
					t.Fatalf("got %q, want %q: %v", got, want, x.err)
				}
			})
		}
	}
	for _, tc := range []struct{ code, want string }{
		{"queue_full", "受付上限"}, {"superseded", "置き換え済み"}, {"deferred", "延期中"},
		{"delivery_unknown", "配信結果不明"}, {"retry_exhausted", "再試行上限到達"}, {"delivered", "配信済み"},
		{"not_delivered", "未配信"}, {"owner_unreachable", "所有者に連絡不可"}, {"queued", "通知待ち"},
		{"sending", "送信開始済み（結果未確認）"}, {"", ""}, {"future_outcome{{.state}}", "future_outcome{{.state}}"},
	} {
		x := newDashboardAccessText("ja", nil)
		if got := x.notification(tc.code); got != tc.want || x.err != nil {
			t.Fatalf("%s: got %q, want %q: %v", tc.code, got, tc.want, x.err)
		}
	}
}
