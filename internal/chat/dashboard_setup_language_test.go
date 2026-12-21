package chat

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// A synthetic secret in the fixture's sign-in link and errors. It may reach
// only the requester's direct conversation, as the link itself.
const setupLanguageMarker = "tok-setuplanguage-41d8e2"

// setupStub is the core for one caller, with DashboardSetup answered from
// a script, one entry per call, and SignInLink returning a fixed link. It
// records every call.
type setupStub struct {
	control.API
	r *setupRecord
}

type setupReply struct {
	s   control.DashboardSetupStatus
	err error
}

type setupRecord struct {
	mu       sync.Mutex
	script   []setupReply
	requests []control.DashboardSetupRequest
	links    int
}

func (s setupStub) DashboardSetup(_ context.Context, r control.DashboardSetupRequest) (control.DashboardSetupStatus, error) {
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	n := len(s.r.requests)
	s.r.requests = append(s.r.requests, r)
	if n >= len(s.r.script) {
		return control.DashboardSetupStatus{}, errors.New("unscripted setup call")
	}
	return s.r.script[n].s, s.r.script[n].err
}

func (s setupStub) SignInLink(context.Context, control.Way) (string, error) {
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	s.r.links++
	return "http://127.0.0.1:7466/signin#t=" + setupLanguageMarker, nil
}

// An opaque backend fixture used for unknown states and successful resume.
const setupBackendMessage = "The local setting is applied or present in config. (backend text)"

var readyV3 = control.DashboardSetupStatus{Reference: "ds-7", Version: "v3", State: "ready", Listen: "127.0.0.1:7466", Ready: true, Message: setupBackendMessage}

// The chat-owned text before localization, byte for byte, and its Japanese.
const (
	setupForbiddenEn = "Only the current owner may inspect or apply local dashboard setup."
	setupForbiddenJa = "現在の所有者だけが、ローカルのダッシュボード設定を確認・適用できます。"
	setupFailedEn    = "Dashboard setup was not applied: the request may be stale, cancelled, invalid or unavailable. Use this bot's dashboard status action to resume your latest private request, or plan a fresh loopback-only change.\n\n"
	setupFailedJa    = "ダッシュボード設定は適用されませんでした。申請が古い、キャンセル済み、無効、または利用できない可能性があります。このボットの dashboard status アクションで自分の最新の非公開申請を再開するか、新しいループバック専用の変更を計画してください。\n\n"
	setupChangedEn   = "The selected local listener or current access changed. Resume again after the operator checks it."
	setupChangedJa   = "選択したローカルの待受または現在のアクセス権が変わりました。運用担当者の確認後にもう一度再開してください。"
)

func setupStatusText(language, reference, state, listen, version, message string) string {
	if language == "ja" {
		return "ローカルのダッシュボード設定 " + reference + "\n状態: " + state + "\n待受: " + listen + "\nバージョン: " + version + "\n" + message
	}
	return "Local dashboard setup " + reference + "\nState: " + state + "\nListen: " + listen + "\nVersion: " + version + "\n" + message
}

func setupActionsText(language string, commands bool) string {
	route := "!go dashboard <action> [reference] [version]"
	if language == "ja" {
		if commands {
			route = "このボットの dashboard コマンドで action、reference、version オプションを指定"
		}
		return "\nアクション: help, plan, apply, status, resume, cancel。" + route + " を使用してください。参照番号なしの status/resume は自分の最新申請を検索します。ローカル CLI: hataori dashboard-setup --root <instance-root> <action> [reference] [version]。"
	}
	if commands {
		route = "this bot's dashboard command with action, reference and version options"
	}
	return "\nActions: help, plan, apply, status, resume, cancel. Use " + route + ". Status/resume without a reference finds your latest request. Local CLI: hataori dashboard-setup --root <instance-root> <action> [reference] [version]."
}

// setupBranch drives one existing branch of a setup command.
type setupBranch struct {
	name      string
	action    string
	script    []setupReply
	public    bool // answered in the conversation, not privately
	link      bool // a successful resume sends the sign-in link instead
	commands  bool // the surface has commands; else the text route with the trigger
	reference string
	want      func(f *FrontEnd, language string) string
}

var setupBranches = []setupBranch{
	{name: "forbidden", action: "status", script: []setupReply{{err: control.ErrForbidden}}, public: true,
		want: func(_ *FrontEnd, language string) string {
			if language == "ja" {
				return setupForbiddenJa
			}
			return setupForbiddenEn
		}},
	{name: "error", action: "apply", reference: "ds-7", script: []setupReply{{err: errors.New("source gone " + setupLanguageMarker)}},
		want: func(f *FrontEnd, language string) string {
			if language == "ja" {
				return setupFailedJa + wantDashboardSetupHelp(f, language)
			}
			return setupFailedEn + wantDashboardSetupHelp(f, language)
		}},
	{name: "status-text", action: "status", script: []setupReply{{s: control.DashboardSetupStatus{Reference: "ds-7", Version: "v3", State: "restart_required", Listen: "127.0.0.1:7466", Message: setupBackendMessage}}},
		want: func(_ *FrontEnd, language string) string {
			return setupStatusText(language, "ds-7", wantLocalSetupState("restart_required", language), "127.0.0.1:7466", "v3", wantRestartSetupExplanation(language)) + setupActionsText(language, false)
		}},
	{name: "status-commands", action: "status", commands: true, script: []setupReply{{s: control.DashboardSetupStatus{Reference: "ds-7", Version: "v3", State: "restart_required", Listen: "127.0.0.1:7466", Message: setupBackendMessage}}},
		want: func(_ *FrontEnd, language string) string {
			return setupStatusText(language, "ds-7", wantLocalSetupState("restart_required", language), "127.0.0.1:7466", "v3", wantRestartSetupExplanation(language)) + setupActionsText(language, true)
		}},
	{name: "help", action: "help", script: []setupReply{{s: control.DashboardSetupStatus{State: "help", Message: setupBackendMessage}}},
		want: func(_ *FrontEnd, language string) string {
			return setupBackendMessage + "\n\n" + wantDashboardPrivateRouteHelp(language) + setupActionsText(language, false)
		}},
	{name: "resume-not-ready", action: "resume", reference: "ds-7", script: []setupReply{{s: control.DashboardSetupStatus{Reference: "ds-7", Version: "v3", State: "restart_required", Listen: "127.0.0.1:7466", Message: setupBackendMessage}}},
		want: func(_ *FrontEnd, language string) string {
			return setupStatusText(language, "ds-7", wantLocalSetupState("restart_required", language), "127.0.0.1:7466", "v3", wantRestartSetupExplanation(language)) + setupActionsText(language, false)
		}},
	{name: "resume-changed-version", action: "resume", reference: "ds-7", script: []setupReply{{s: readyV3}, {s: control.DashboardSetupStatus{Reference: "ds-7", Version: "v4", State: "ready", Listen: "127.0.0.1:7466", Ready: true, Message: setupBackendMessage}}},
		want: setupChangedText},
	{name: "resume-now-not-ready", action: "resume", reference: "ds-7", script: []setupReply{{s: readyV3}, {s: control.DashboardSetupStatus{Reference: "ds-7", Version: "v3", State: "restart_required", Listen: "127.0.0.1:7466", Message: setupBackendMessage}}},
		want: setupChangedText},
	{name: "resume-recheck-error", action: "resume", reference: "ds-7", script: []setupReply{{s: readyV3}, {err: errors.New("recheck failed " + setupLanguageMarker)}},
		want: setupChangedText},
	{name: "resume-recheck-forbidden", action: "resume", reference: "ds-7", script: []setupReply{{s: readyV3}, {err: control.ErrForbidden}},
		want: setupChangedText},
	{name: "resume-success", action: "resume", reference: "ds-7", script: []setupReply{{s: readyV3}, {s: readyV3}}, link: true},
}

func setupChangedText(_ *FrontEnd, language string) string {
	changed := setupChangedEn
	if language == "ja" {
		changed = setupChangedJa
	}
	return setupStatusText(language, "ds-7", wantLocalSetupState("not_ready", language), "127.0.0.1:7466", "v3", changed) + setupActionsText(language, false)
}

// Each branch runs through the dashboard command with a scripted setup
// core. Private guidance follows the requester, an English person override
// included; a refusal in the conversation follows its channel. With no
// preference every byte is as before. Resume rereads status once and makes
// a link only for the same ready version.
func TestDashboardSetupLanguage(t *testing.T) {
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
		for _, b := range setupBranches {
			t.Run(lang.name+"/"+b.name, func(t *testing.T) {
				rec := &setupRecord{script: b.script}
				f := newFront(t, workspaces{}, func(fe *FrontEnd) {
					fe.Driver.(*fake.Driver).SetLimits(surface.Limits{Commands: b.commands})
				})
				f.fe.Language = lang.instance
				f.fe.People = people.New([]people.Person{{Name: "owner", Language: lang.person, IDs: []string{"chat:" + owner}}}, "owner", nil)
				f.fe.Scopes[channel] = Scope{Enabled: true, Language: lang.scope}
				f.fe.API = func(control.Caller) control.API { return setupStub{r: rec} }

				args := []surface.Arg{{Name: "action", Value: b.action}}
				if b.reference != "" {
					args = append(args, surface.Arg{Name: "reference", Value: b.reference})
				}
				f.command(chanConv, fake.Person(owner), "setup-lang", dashboardCommand, args...)
				f.settled(t, chanConv)

				var answers []string
				for _, call := range f.driver.Calls(chanConv) {
					if call.Op == fake.OpPost && call.Message.ReplyTo != nil {
						answers = append(answers, call.Message.Text)
					}
				}
				direct := postsIn(f.driver, f.dm())

				rec.mu.Lock()
				requests, links := rec.requests, rec.links
				rec.mu.Unlock()
				if len(requests) != len(b.script) {
					t.Fatalf("setup calls=%d, want %d", len(requests), len(b.script))
				}
				if requests[0].Action != b.action || requests[0].Reference != b.reference {
					t.Fatalf("first request=%+v", requests[0])
				}
				if len(requests) == 2 && (requests[1].Action != "status" || requests[1].Reference != readyV3.Reference) {
					t.Fatalf("resume recheck=%+v, want status of %s", requests[1], readyV3.Reference)
				}
				wantLinks := 0
				if b.link {
					wantLinks = 1
				}
				if links != wantLinks {
					t.Fatalf("SignInLink calls=%d, want %d", links, wantLinks)
				}

				switch {
				case b.link:
					// The link message is the sign-in path's own, unchanged here.
					if len(answers) != 0 || len(direct) != 1 || !strings.Contains(direct[0], setupLanguageMarker) {
						t.Fatalf("answers=%q direct=%q, want only the private link", answers, direct)
					}
				case b.public:
					want := b.want(f.fe, lang.public)
					if len(direct) != 0 || len(answers) != 1 || answers[0] != want {
						t.Fatalf("answers=%q direct=%d\nwant %q", answers, len(direct), want)
					}
				default:
					want := b.want(f.fe, lang.private)
					if len(answers) != 0 || len(direct) != 1 || direct[0] != want {
						t.Fatalf("answers=%q direct=%q\nwant %q", answers, direct, want)
					}
				}
				assertNoSetupMarker(t, f)
			})
		}
	}
}

// assertNoSetupMarker checks that the fixture's link and errors reached no
// log line, no stored row and no post in the conversation.
func assertNoSetupMarker(t *testing.T, f *front) {
	t.Helper()
	if logs := strings.Join(f.log.lines(), "\n"); strings.Contains(logs, setupLanguageMarker) {
		t.Fatalf("the log holds the marker:\n%s", logs)
	}
	for _, text := range postsIn(f.driver, chanConv) {
		if strings.Contains(text, setupLanguageMarker) {
			t.Fatal("a post in the conversation holds the marker")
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
				if strings.Contains(s, setupLanguageMarker) {
					t.Fatalf("table %s column %s holds the marker", table, cols[i])
				}
			}
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// Every chat-owned setup message renders in both languages from the
// embedded catalog, so the fallback line is never what a requester sees.
func TestDashboardSetupTextRenders(t *testing.T) {
	params := map[string]map[string]string{
		setupFailed:    {"help": "HELP"},
		setupStatus:    {"reference": "R", "state": "S", "listen": "L", "version": "V", "message": "M"},
		setupTextRoute: {"trigger": "!go"},
		setupActions:   {"route": "ROUTE"},
	}
	for _, id := range []string{setupForbidden, setupFailed, setupChanged, setupStatus, setupCommandRoute, setupTextRoute, setupActions} {
		for _, language := range []string{"en", "ja"} {
			catalog, err := loadDashboardSetupText()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := catalog.Render(id, language, params[id]); err != nil {
				t.Errorf("%s/%s: %v", id, language, err)
			}
		}
	}
}

func wantRestartSetupExplanation(language string) string {
	if language == "ja" {
		return "ローカル設定は適用済み、または設定ファイルに存在します。運用担当者に再起動を依頼してから再開してください。稼働中の待受はまだ検証されていません。ソースファイルの編集は状態ベースの設定を無効にします。"
	}
	return "The local setting is applied or present in config. Ask the operator to restart, then resume; no running listener has been verified. Source-file edits invalidate state-based settings."
}
