package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/dashboardsetup"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/surface"
)

type ownerNoticeLanguageDriver struct {
	surface.Driver
	opened     []string
	posts      int
	key        string
	message    surface.Message
	beforePost func()
	postError  error
	partial    bool
}

func (d *ownerNoticeLanguageDriver) OpenDirect(ctx context.Context, id string) (surface.Conversation, error) {
	d.opened = append(d.opened, id)
	conv, err := d.Driver.OpenDirect(ctx, id)
	if d.beforePost != nil {
		d.beforePost()
	}
	return conv, err
}

func (d *ownerNoticeLanguageDriver) Post(ctx context.Context, conv surface.Conversation, key string, m surface.Message) (surface.MessageRef, error) {
	d.posts++
	d.key, d.message = key, m
	if d.postError != nil && !d.partial {
		return surface.MessageRef{}, d.postError
	}
	ref, err := d.Driver.Post(ctx, conv, key, m)
	if d.postError != nil {
		return ref, d.postError
	}
	return ref, err
}

// Use normalized application values and the real access service/store, without
// a service payload, account, listener or bot. Capture the admitted notice so
// each sender-boundary check can be exercised independently of admission.
func ownerNoticeLanguageFixture(t *testing.T, requester, identity, scope string) (*setupDaemon, *ownerNoticeLanguageDriver, dashboardsetup.AccessNotice, func(context.Context, dashboardsetup.AccessNotice) string) {
	t.Helper()
	r := newSetupDaemon(t)
	s := r.c.Setup.(*dashboardsetup.Service)
	data := strings.NewReplacer(`"grace"`, strconv.Quote(requester), `"chat:guest-fixture"`, strconv.Quote(identity), `"scope-fixture"`, strconv.Quote(scope)).Replace(setupSource)
	s.Read = func() ([]byte, error) { return []byte(data), nil }
	cfg, err := instance.ParseConfig([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	r.f.People = cfg.People
	d := &ownerNoticeLanguageDriver{Driver: r.driver}
	r.f.Driver = d
	configureDashboardAccessNotices(r.c, []*chat.FrontEnd{{Name: "other", Language: "unsupported-private-value"}, r.f})
	send := s.Notify
	var notice dashboardsetup.AccessNotice
	s.Notify = func(_ context.Context, n dashboardsetup.AccessNotice) string { notice = n; return "not_delivered" }
	_, err = s.Handle(context.Background(), control.Caller{Principal: control.Principal(requester), From: identity, Scopes: []string{scope}, May: control.OpDashboardRequest}, control.DashboardSetupRequest{Action: "request", Scope: scope, Route: "local", Key: "language-fixture"})
	if err != nil || notice.Reference == "" {
		t.Fatalf("admit notice: %v", err)
	}
	return r, d, notice, send
}

func TestDashboardOwnerNoticeLanguage(t *testing.T) {
	for _, tc := range []struct {
		instance, owner string
		japanese        bool
	}{
		{"", "", false}, {"en", "", false}, {"ja", "", true}, {"en", "ja", true}, {"ja", "en", false},
	} {
		t.Run(tc.instance+"/"+tc.owner, func(t *testing.T) {
			r, d, n, send := ownerNoticeLanguageFixture(t, "grace", "chat:guest-fixture", "scope-fixture")
			r.f.Language = tc.instance
			r.f.People = people.New([]people.Person{{Name: "ada", Language: tc.owner, IDs: []string{n.OwnerIdentity}}, {Name: "grace", Language: "ja", IDs: []string{n.Identity}}}, "ada", nil)
			r.f.Scopes[n.Scope] = chat.Scope{Language: "ja"}
			if got := send(context.Background(), n); got != "delivered" {
				t.Fatalf("delivery: %s", got)
			}
			format := "Pending dashboard access request\nRequester: %q\nDistinct surface identity: %q\nRequested scope: %q\nRoute: %s\nRequest: %s\nVersion: %s\nNotification only; no permission was granted. Review this exact reference/version privately with request-review, then approve or deny; use revoke to withdraw approval."
			if tc.japanese {
				format = "保留中のダッシュボード利用申請\n申請者: %q\n個別のチャット識別情報: %q\n申請スコープ: %q\n経路: %s\n申請: %s\nバージョン: %s\n通知のみで、権限は付与されていません。この正確な reference/version を request-review で非公開に確認し、approve または deny を実行してください。承認を取り消すには revoke を使用してください。"
			}
			want := fmt.Sprintf(format, n.Requester, n.Identity, n.Scope, n.Route, n.Reference, n.Version)
			posts := directPosts(r.driver.Driver, "owner-fixture")
			if d.posts != 1 || len(d.opened) != 1 || d.opened[0] != "owner-fixture" || len(posts) != 1 || posts[0].Message.Text != want || d.key != "dashboard-request:"+n.Reference+":"+n.Version {
				t.Fatal("owner-private notice text, exact reference/version, destination or deduplication key changed")
			}
			if len(d.message.Choices) != 0 || len(d.message.Links) != 0 || len(directPosts(r.driver.Driver, "guest-fixture")) != 0 {
				t.Fatal("notice added controls or reached requester")
			}
		})
	}
}

func TestDashboardOwnerNoticeLanguageCurrentOwner(t *testing.T) {
	r, d, _, send := ownerNoticeLanguageFixture(t, "grace", "chat:guest-fixture", "scope-fixture")
	// The front end still has its startup owner, while the access service
	// rereads the current source. Both people already have language settings.
	r.f.Language = "ja"
	r.f.People = people.New([]people.Person{
		{Name: "ada", Language: "ja", IDs: []string{"chat:owner-fixture"}},
		{Name: "bea", Language: "en", IDs: []string{"chat:next-owner-fixture"}},
		{Name: "grace", IDs: []string{"chat:guest-fixture"}},
	}, "ada", nil)
	data := strings.Replace(setupSource, `"owner":"ada"`, `"owner":"bea"`, 1)
	data = strings.Replace(data, `"people":[`, `"people":[{"name":"bea","language":"en","ids":["chat:next-owner-fixture"]},`, 1)
	s := r.c.Setup.(*dashboardsetup.Service)
	s.Read = func() ([]byte, error) { return []byte(data), nil }
	// The preceding fixture notice counts against the requester's window.
	now := time.Now().Add(time.Hour)
	s.Now = func() time.Time { return now }
	var n dashboardsetup.AccessNotice
	s.Notify = func(_ context.Context, notice dashboardsetup.AccessNotice) string { n = notice; return "not_delivered" }
	_, err := s.Handle(context.Background(), control.Caller{Principal: "grace", From: "chat:guest-fixture", Scopes: []string{"scope-fixture"}, May: control.OpDashboardRequest}, control.DashboardSetupRequest{Action: "request", Scope: "scope-fixture", Route: "local", Key: "current-owner-fixture"})
	if err != nil || n.Owner != "bea" || n.OwnerIdentity != "chat:next-owner-fixture" {
		t.Fatalf("current owner notice admission: %v", err)
	}
	if got := send(context.Background(), n); got != "delivered" {
		t.Fatalf("current owner delivery: %s", got)
	}
	posts := directPosts(r.driver.Driver, "next-owner-fixture")
	if len(posts) != 1 || !strings.HasPrefix(posts[0].Message.Text, "Pending dashboard access request\n") || len(d.opened) != 1 || d.opened[0] != "next-owner-fixture" || len(directPosts(r.driver.Driver, "owner-fixture")) != 0 {
		t.Fatal("current owner did not receive their own language privately")
	}
}

func TestDashboardOwnerNoticeLanguageRevalidates(t *testing.T) {
	for _, when := range []string{"before-open", "after-open"} {
		t.Run(when, func(t *testing.T) {
			r, d, n, send := ownerNoticeLanguageFixture(t, "grace", "chat:guest-fixture", "scope-fixture")
			r.f.Language = "ja"
			invalidate := func() {
				r.c.Setup.(*dashboardsetup.Service).Read = func() ([]byte, error) {
					return []byte(strings.Replace(setupSource, `"owner":"ada"`, `"owner":"grace"`, 1)), nil
				}
			}
			want, opens := "not_delivered", 1
			if when == "before-open" {
				invalidate()
				want, opens = "owner_unreachable", 0
			} else {
				d.beforePost = invalidate
			}
			if got := send(context.Background(), n); got != want || d.posts != 0 || len(d.opened) != opens {
				t.Fatalf("stale authorization: %s, opens=%d posts=%d", got, len(d.opened), d.posts)
			}
		})
	}
}

func TestDashboardOwnerNoticeLanguageRefusesInvalidLanguage(t *testing.T) {
	for _, owner := range []bool{false, true} {
		r, d, n, send := ownerNoticeLanguageFixture(t, "grace", "chat:guest-fixture", "scope-fixture")
		if owner {
			r.f.People = people.New([]people.Person{{Name: "ada", Language: "private-invalid-language"}}, "ada", nil)
		} else {
			r.f.Language = "private-invalid-language"
		}
		if got := send(context.Background(), n); got != "not_delivered" || len(d.opened) != 0 || d.posts != 0 || r.logs.Len() != 0 {
			t.Fatal("invalid language sent a notice or exposed private values")
		}
	}
}

func TestDashboardOwnerNoticeLanguageDeliveryOutcomes(t *testing.T) {
	for _, tc := range []struct {
		err     error
		partial bool
		want    string
	}{
		{fmt.Errorf("private-driver-value: %w", surface.ErrRefused), false, "not_delivered"},
		{errors.New("private-driver-value"), false, "delivery_unknown"},
		{fmt.Errorf("private-driver-value: %w", surface.ErrRefused), true, "delivery_unknown"},
	} {
		t.Run(tc.want+fmt.Sprint(tc.partial), func(t *testing.T) {
			r, d, n, send := ownerNoticeLanguageFixture(t, "grace", "chat:guest-fixture", "scope-fixture")
			r.f.Language = "ja"
			d.postError, d.partial = tc.err, tc.partial
			if got := send(context.Background(), n); got != tc.want || d.posts != 1 || len(d.opened) != 1 || r.logs.Len() != 0 {
				t.Fatalf("unsafe or incorrect delivery outcome: %s", got)
			}
		})
	}
}

func TestDashboardOwnerNoticeLanguageRenderedByteLimit(t *testing.T) {
	r, d, n, send := ownerNoticeLanguageFixture(t, strings.Repeat(`"`, 240), "chat:"+strings.Repeat("i", 235), strings.Repeat("s", 240))
	// Long exact references and versions are explicit normalized values. Keep
	// the durable intent identical so a size-guard mutation reaches delivery.
	old := n.Reference
	n.Reference, n.Version = strings.Repeat("r", 256), strings.Repeat("v", 256)
	if _, err := r.st.DB.Exec(`INSERT INTO dashboard_access_requests(reference,instance,requester,identity,scope,route,owner,source_version,version,state,decision,decision_by,authority_version) SELECT ?,instance,requester,identity,scope,route,owner,source_version,?,state,decision,decision_by,authority_version FROM dashboard_access_requests WHERE reference=?`, n.Reference, n.Version, old); err != nil {
		t.Fatal(err)
	}
	for _, language := range []string{"en", "ja"} {
		text, err := chat.DashboardOwnerNoticeText(language, n.Requester, n.Identity, n.Scope, n.Route, n.Reference, n.Version)
		if err != nil || (len(text) > 1800) != (language == "ja") {
			t.Fatalf("size fixture %s: %d bytes, %v", language, len(text), err)
		}
	}
	r.f.Language = "ja"
	if got := send(context.Background(), n); got != "not_delivered" || len(d.opened) != 0 || d.posts != 0 {
		t.Fatal("over-limit Japanese was sent or truncated")
	}
	r.f.Language = "en"
	if got := send(context.Background(), n); got != "delivered" || !strings.Contains(d.message.Text, "Request: "+n.Reference+"\nVersion: "+n.Version+"\n") {
		t.Fatalf("bounded English control was not delivered intact: %s", got)
	}
}

func TestDashboardOwnerNoticeLanguageInputByteLimit(t *testing.T) {
	r, d, original, send := ownerNoticeLanguageFixture(t, "grace", "chat:guest-fixture", "scope-fixture")
	r.f.Language = "ja"
	for _, field := range []string{"owner", "ownerIdentity", "requester", "identity", "scope", "route", "reference", "version"} {
		t.Run(field, func(t *testing.T) {
			n := original
			value := strings.Repeat("日", 86) // 258 bytes, fewer than 256 runes.
			switch field {
			case "owner":
				n.Owner = value
			case "ownerIdentity":
				n.OwnerIdentity = "chat:" + value
			case "requester":
				n.Requester = value
			case "identity":
				n.Identity = "chat:" + value
			case "scope":
				n.Scope = value
			case "route":
				n.Route = value
			case "reference":
				n.Reference = value
			case "version":
				n.Version = value
			}
			if got := send(context.Background(), n); got != "not_delivered" || len(d.opened) != 0 || d.posts != 0 || r.logs.Len() != 0 {
				t.Fatalf("oversized input was not safely refused: %s", got)
			}
		})
	}
}
