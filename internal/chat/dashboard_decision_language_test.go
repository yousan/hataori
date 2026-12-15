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

type decisionLanguageAPI struct {
	control.API
	status   control.DashboardSetupStatus
	err      error
	requests []control.DashboardSetupRequest
	links    int
}

func (a *decisionLanguageAPI) DashboardSetup(_ context.Context, r control.DashboardSetupRequest) (control.DashboardSetupStatus, error) {
	a.requests = append(a.requests, r)
	return a.status, a.err
}

func (a *decisionLanguageAPI) SignInLink(context.Context, control.Way) (string, error) {
	a.links++
	return "", errors.New("unexpected link request")
}

// durableDecisionBackend is the message dashboardsetup's decisionStatus
// gives every successful decision, copied byte for byte.
const durableDecisionBackend = "This exact request's decision is durable. Approval adds no scope or owner capability and does not prove listener readiness. The requester must resume privately for a revalidated personal link."

// These are normalized operation results, not captured chat-service payloads.
func TestDashboardDecisionLanguage(t *testing.T) {
	for _, backend := range []struct{ name, message string }{
		{"backend-durable", durableDecisionBackend},
		// The explanation is chosen without reading the backend's text.
		{"backend-opaque", "Opaque backend: \"<&%s> {{.reference}}\n判断はそのまま。"},
	} {
		testDashboardDecisionLanguage(t, backend.name, backend.message)
	}
}

func testDashboardDecisionLanguage(t *testing.T, backend, message string) {
	status := control.DashboardSetupStatus{
		Reference: `ref-申請-{{.version}}-%s`, Version: `v-版-{{.reference}}`,
		Requester: "申請者\"\n{{.message}}", Identity: `other:識別"{{.scopeQuoted}}`,
		Scope: "scope-範囲\t\\\"{{.identityQuoted}}", Route: `local-{{.decision}}`,
		State: `approved-{{.route}}`, Message: message,
	}
	for _, language := range []struct {
		name, instance, person, ownerLanguage, author, want string
	}{
		{"default", "", "", "", owner, "en"},
		{"instance", "ja", "", "", owner, "ja"},
		{"person", "", "ja", "", owner, "ja"},
		{"person-over-en", "en", "ja", "", owner, "ja"},
		{"person-over-ja", "ja", "en", "", owner, "en"},
		{"scope-only", "", "", "", owner, "en"},
		{"recipient-not-owner", "", "en", "ja", hook, "en"},
		{"unknown-recipient", "ja", "", "en", "unknown-fixture", "ja"},
	} {
		if message != durableDecisionBackend && language.name != "default" && language.name != "person" {
			continue
		}
		for _, action := range []string{"request-review", "approve", "deny", "revoke"} {
			for _, outcome := range []string{"success", "stale", "forbidden"} {
				t.Run(backend+"/"+language.name+"/"+action+"/"+outcome, func(t *testing.T) {
					f := newFront(t, workspaces{})
					f.fe.Language = language.instance
					// Scope and displayed requester preferences must not select this DM's language.
					f.fe.Scopes[channel] = Scope{Language: "ja"}
					ownerLanguage := language.ownerLanguage
					if language.author == owner {
						ownerLanguage = language.person
					}
					persons := []people.Person{
						{Name: "owner", Language: ownerLanguage, IDs: []string{"chat:" + owner}},
						{Name: status.Requester, Language: "ja", IDs: []string{status.Identity}},
					}
					if language.author != owner && language.name != "unknown-recipient" {
						persons = append(persons, people.Person{Name: "recipient", Language: language.person, IDs: []string{"chat:" + language.author}})
					}
					f.fe.People = people.New(persons, "owner", nil)
					a := &decisionLanguageAPI{status: status}
					switch outcome {
					case "stale":
						a.err = errors.New("stale private backend reason")
					case "forbidden":
						a.err = control.ErrForbidden
					}
					var callers []control.Caller
					f.fe.API = func(c control.Caller) control.API { callers = append(callers, c); return a }
					c := surface.Command{ID: "decision-language", Conv: chanConv, Author: fake.Person(language.author), Args: []surface.Arg{
						{Name: "action", Value: action}, {Name: "reference", Value: status.Reference},
						{Name: "version", Value: status.Version}, {Name: "scope", Value: status.Scope},
						{Name: "route", Value: "must-not-be-forwarded"},
					}}
					if err := f.fe.dashboardDecision(context.Background(), c, action); err != nil {
						t.Fatal(err)
					}
					wantCaller := control.Caller{From: "chat:" + language.author, May: control.OpDashboardDecision}
					wantRequest := control.DashboardSetupRequest{Action: action, Reference: status.Reference, Version: status.Version, Scope: status.Scope}
					if !reflect.DeepEqual(callers, []control.Caller{wantCaller}) || !reflect.DeepEqual(a.requests, []control.DashboardSetupRequest{wantRequest}) || a.links != 0 {
						t.Fatalf("operation changed: callers=%+v requests=%+v links=%d", callers, a.requests, a.links)
					}
					direct, err := f.driver.OpenDirect(context.Background(), language.author)
					if err != nil {
						t.Fatal(err)
					}
					posts := postsIn(f.driver, direct)
					want := decisionLanguageExpected(status, language.want, outcome != "success")
					if len(posts) != 1 || posts[0] != want || len(postsIn(f.driver, chanConv)) != 0 {
						t.Fatalf("private reply=%q, want %q", posts, want)
					}
					if language.want == "en" && message == durableDecisionBackend && outcome == "success" {
						// Default English stays byte-identical to the backend's own text.
						old := fmt.Sprintf("Dashboard request %s\nVersion: %s\nRequester: %q\nDistinct identity: %q\nScope: %q\nRoute: %s\nDecision: %s\n%s\nUse this bot's dashboard request-review, approve, deny or revoke action with the exact reference/version. The requester resumes privately for their own link; never forward yours.", status.Reference, status.Version, status.Requester, status.Identity, status.Scope, status.Route, status.State, status.Message)
						if posts[0] != old {
							t.Fatalf("English reply changed: %q, want %q", posts[0], old)
						}
					}
				})
			}
		}
	}
}

func decisionLanguageExpected(s control.DashboardSetupStatus, language string, unconfirmed bool) string {
	if unconfirmed {
		if language == "ja" {
			return "判断を確認できませんでした。現在の所有者だけが、正確な現在の request/version を非公開で判断できます。request-review で確認してください。古い、置き換え済み、拒否済み、取り消し済みの操作ではアクセスは許可されません。"
		}
		return "The decision could not be confirmed. Only the current owner may privately decide an exact current request/version. Use request-review to inspect it; stale, superseded, denied or revoked actions cannot grant access."
	}
	explanation := durableDecisionBackend
	format := "Dashboard request %s\nVersion: %s\nRequester: %q\nDistinct identity: %q\nScope: %q\nRoute: %s\nDecision: %s\n%s\nUse this bot's dashboard request-review, approve, deny or revoke action with the exact reference/version. The requester resumes privately for their own link; never forward yours."
	if language == "ja" {
		explanation = "この正確な申請に対する判断は永続化されています。承認はスコープや所有者の権限を追加せず、待受の稼働も証明しません。申請者が非公開で再開し、再検証された個人用リンクを取得する必要があります。"
		format = "ダッシュボード申請 %s\nバージョン: %s\n申請者: %q\n個別の識別情報: %q\nスコープ: %q\n経路: %s\n判断: %s\n%s\nこのボットの dashboard request-review、approve、deny、revoke アクションに正確な reference/version を指定してください。申請者が自分のリンクを非公開で再開します。あなたのリンクを転送しないでください。"
	}
	return fmt.Sprintf(format, s.Reference, s.Version, s.Requester, s.Identity, s.Scope, s.Route, s.State, explanation)
}

func TestDashboardDecisionLanguageFailedDM(t *testing.T) {
	for _, failure := range []string{"open", "post"} {
		t.Run(failure, func(t *testing.T) {
			f := newFront(t, workspaces{}, func(fe *FrontEnd) { fe.Language = "ja" })
			if failure == "open" {
				f.driver.Fail(fake.OpOpenDirect, 1, surface.ErrRefused)
			} else {
				f.fe.Driver = echoing{f.driver}
			}
			a := &decisionLanguageAPI{status: control.DashboardSetupStatus{
				Reference: "private-reference", Version: "private-version", Requester: "private-requester", Message: "private-message",
			}}
			var caller control.Caller
			f.fe.API = func(c control.Caller) control.API { caller = c; return a }
			c := surface.Command{ID: "failed-decision", Conv: chanConv, Author: fake.Webhook(owner), Args: []surface.Arg{{Name: "action", Value: "approve"}}, Reply: &surface.MessageRef{Conv: chanConv, ID: "failed-decision"}}
			if err := f.fe.dashboardDecision(context.Background(), c, "approve"); err != nil {
				t.Fatal(err)
			}
			f.settled(t, chanConv)
			var answers []string
			for _, call := range f.driver.Calls(chanConv) {
				if call.Op == fake.OpPost && call.Message.ReplyTo != nil {
					answers = append(answers, call.Message.Text)
				}
			}
			if len(answers) != 1 || !strings.Contains(answers[0], "非公開で保持している正確な reference/version を指定した request-review") || a.links != 0 || !reflect.DeepEqual(caller, control.Caller{Webhook: true, From: "chat:" + owner, May: control.OpDashboardDecision}) {
				t.Fatalf("failed DM changed routing: answers=%q caller=%+v links=%d", answers, caller, a.links)
			}
			for _, text := range append(answers, strings.Join(f.log.lines(), "\n")) {
				if strings.Contains(text, "private-") {
					t.Fatal("private decision metadata escaped")
				}
			}
		})
	}
}
