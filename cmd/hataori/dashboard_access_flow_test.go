package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/dashboardsetup"
	"github.com/yousan/hataori/internal/surface"
)

func memberStatus(t *testing.T, r *setupDaemon, ref string) control.DashboardSetupStatus {
	t.Helper()
	s, e := r.c.As(control.Caller{From: "chat:guest-fixture", Scopes: []string{"scope-fixture"}, May: control.OpDashboardRequest}).DashboardSetup(context.Background(), control.DashboardSetupRequest{Action: "request-status", Reference: ref, Scope: "scope-fixture"})
	if e != nil {
		t.Fatal(e)
	}
	return s
}
func TestMemberDashboardFakeDaemonPrivateNoticeRestartAndNoGrant(t *testing.T) {
	t.Parallel()
	r := newSetupDaemon(t)
	configureDashboardAccessNotices(r.c, []*chat.FrontEnd{r.f})
	c := r.command("member-request", "guest-fixture", "request", control.DashboardSetupStatus{})
	p := memberStatus(t, r, "")
	own := directPosts(r.driver.Driver, "owner-fixture")
	mine := directPosts(r.driver.Driver, "guest-fixture")
	if p.State != "pending" || p.Notification != "delivered" || p.Ready || p.Applied || len(own) != 1 || len(mine) != 1 {
		t.Fatal("private request flow missing or notification granted access")
	}
	text := own[0].Message.Text
	for _, need := range []string{`"grace"`, `"chat:guest-fixture"`, `"scope-fixture"`, p.Reference, p.Version} {
		if !strings.Contains(text, need) {
			t.Fatal("owner notice lacks exact requester/scope/version")
		}
	}
	for _, bad := range []string{"#t=", "fixture-private-value", "https://", "Approve", "Deny"} {
		if strings.Contains(text, bad) {
			t.Fatal("notice leaked source or advertised unavailable controls")
		}
	}
	if r.c.MaySignIn("grace") {
		t.Fatal("notification changed sign-in permission")
	}
	if _, e := r.c.As(control.Caller{From: "chat:guest-fixture", May: control.OpSignIn}).SignInLink(context.Background(), control.WayLocal); !errors.Is(e, control.ErrForbidden) {
		t.Fatal("notification conferred a personal link")
	}
	finished := r.driver.finished
	r.restart(t)
	configureDashboardAccessNotices(r.c, []*chat.FrontEnd{r.f})
	r.f.Command(c)
	c.Args[0].Value = "request-resume"
	r.f.Command(c)
	if len(directPosts(r.driver.Driver, "owner-fixture")) != 1 || len(directPosts(r.driver.Driver, "guest-fixture")) != 1 || r.driver.finished != finished+2 {
		t.Fatal("restart/edited replay duplicated notice or lost private completion")
	}
	r.command("member-resume", "guest-fixture", "request-resume", control.DashboardSetupStatus{})
	if got := memberStatus(t, r, ""); got.Reference != p.Reference || got.Notification != "delivered" {
		t.Fatal("authenticated latest resume lost pending intent")
	}
	if len(directPosts(r.driver.Driver, "owner-fixture")) != 1 {
		t.Fatal("resume duplicated delivered owner notice")
	}
}

type accessDMDriver struct {
	*setupDriver
	owner, requester surface.Conversation
	mode             string
	ownerAttempts    int
	beforeOwnerPost  func()
}

func (d *accessDMDriver) OpenDirect(ctx context.Context, id string) (surface.Conversation, error) {
	conv, e := d.setupDriver.OpenDirect(ctx, id)
	if id == "owner-fixture" && d.beforeOwnerPost != nil {
		d.beforeOwnerPost()
	}
	return conv, e
}

func (d *accessDMDriver) Post(ctx context.Context, conv surface.Conversation, key string, m surface.Message) (surface.MessageRef, error) {
	if conv == d.owner {
		d.ownerAttempts++
		switch d.mode {
		case "owner-refused":
			return surface.MessageRef{}, fmt.Errorf("fixture-private %s: %w", m.Text, surface.ErrRefused)
		case "owner-unknown":
			return surface.MessageRef{}, fmt.Errorf("fixture-private #t=secret %s", m.Text)
		case "owner-partial":
			ref, e := d.setupDriver.Post(ctx, conv, key, m)
			if e != nil {
				return ref, e
			}
			return ref, fmt.Errorf("fixture-private %s: %w", m.Text, surface.ErrRefused)
		}
	}
	if conv == d.requester && d.mode == "requester-refused" {
		return surface.MessageRef{}, fmt.Errorf("fixture-private #t=secret %s: %w", m.Text, surface.ErrRefused)
	}
	return d.setupDriver.Post(ctx, conv, key, m)
}
func attachAccessDriver(r *setupDaemon, mode string) *accessDMDriver {
	own, _ := r.driver.OpenDirect(context.Background(), "owner-fixture")
	mine, _ := r.driver.OpenDirect(context.Background(), "guest-fixture")
	d := &accessDMDriver{setupDriver: r.driver, owner: own, requester: mine, mode: mode}
	r.f.Driver = d
	configureDashboardAccessNotices(r.c, []*chat.FrontEnd{r.f})
	return d
}
func TestMemberDashboardOwnerDMFailuresRemainPrivateAndBounded(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"owner-refused", "owner-unknown", "owner-partial"} {
		t.Run(mode, func(t *testing.T) {
			r := newSetupDaemon(t)
			d := attachAccessDriver(r, mode)
			now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
			r.c.Setup.(*dashboardsetup.Service).Now = func() time.Time { return now }
			r.command("request", "guest-fixture", "request", control.DashboardSetupStatus{})
			p := memberStatus(t, r, "")
			want := "delivery_unknown"
			if mode == "owner-refused" {
				want = "not_delivered"
			}
			if p.NotificationOutcome != want || p.Notification == "delivered" {
				t.Fatal("owner DM failure claimed delivered")
			}
			r.restart(t)
			r.f.Driver = d
			configureDashboardAccessNotices(r.c, []*chat.FrontEnd{r.f})
			r.c.Setup.(*dashboardsetup.Service).Now = func() time.Time { return now }
			for i := 0; i < 5; i++ {
				now = now.Add(time.Hour)
				r.command(fmt.Sprint("retry", i), "guest-fixture", "request-resume", p)
			}
			got := memberStatus(t, r, "")
			expected := 1
			if mode == "owner-refused" {
				expected = 3
			}
			if d.ownerAttempts != expected || got.Reference != p.Reference || got.Ready || got.Applied {
				t.Fatal("failure retried without bound or lost pending state")
			}
			if mode == "owner-refused" && got.Notification != "retry_exhausted" {
				t.Fatal("retry exhaustion not truthful")
			}
			if strings.Contains(r.logs.String(), "fixture-private") || strings.Contains(r.logs.String(), p.Version) || strings.Contains(r.logs.String(), "#t=") {
				t.Fatal("owner error leaked into logs")
			}
		})
	}
}
func TestMemberDashboardRequesterDMFailureHasSafeHintAndResume(t *testing.T) {
	t.Parallel()
	r := newSetupDaemon(t)
	d := attachAccessDriver(r, "requester-refused")
	c := surface.Command{ID: "no-private-handle", Name: "dashboard", Conv: surface.Conversation{Channel: "scope-fixture"}, Author: surface.Author{ID: "guest-fixture", Kind: surface.Person}, Args: []surface.Arg{{Name: "action", Value: "request"}}}
	r.f.Command(c)
	p := memberStatus(t, r, "")
	deadline := time.Now().Add(3 * time.Second)
	var hints []string
	for time.Now().Before(deadline) {
		hints = nil
		for _, call := range r.driver.Calls(c.Conv) {
			if call.Message.Text != "" {
				hints = append(hints, call.Message.Text)
			}
		}
		if len(hints) > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if len(hints) != 1 || !strings.Contains(hints[0], "could not be delivered privately") {
		t.Fatal("missing generic safe hint without private handle")
	}
	for _, bad := range []string{p.Reference, p.Version, "scope-fixture", "fixture-private", "#t="} {
		if strings.Contains(hints[0], bad) || strings.Contains(r.logs.String(), bad) {
			t.Fatal("requester failure leaked private metadata/error")
		}
	}
	d.mode = ""
	r.command("recover", "guest-fixture", "request-status", control.DashboardSetupStatus{})
	mine := directPosts(r.driver.Driver, "guest-fixture")
	if len(mine) != 1 || !strings.Contains(mine[0].Message.Text, p.Reference) || d.ownerAttempts != 1 {
		t.Fatal("status recovery lost request or duplicated owner notice")
	}
}

func TestMemberDashboardNoticeExcludesUnrelatedScopeAndSource(t *testing.T) {
	t.Parallel()
	r := newSetupDaemon(t)
	data := strings.Replace(setupSource, `"scopes":[`, `"scopes":[{"key":"unrelated-private-scope","client":"chat","people":[],"enabled":true},`, 1)
	r.write(t, []byte(data))
	r.restart(t)
	configureDashboardAccessNotices(r.c, []*chat.FrontEnd{r.f})
	r.command("request", "guest-fixture", "request", control.DashboardSetupStatus{})
	own := directPosts(r.driver.Driver, "owner-fixture")
	if len(own) != 1 {
		t.Fatal("owner notice missing")
	}
	for _, bad := range []string{"unrelated-private-scope", "fixture-private-value", "credential", "#t="} {
		if strings.Contains(own[0].Message.Text, bad) {
			t.Fatal("owner notice included unrelated source or credentials")
		}
	}
}

func TestMemberDashboardTextRequestUsesTheSamePrivatePendingPath(t *testing.T) {
	t.Parallel()
	r := newSetupDaemon(t)
	configureDashboardAccessNotices(r.c, []*chat.FrontEnd{r.f})
	in := surface.Inbound{Ref: surface.MessageRef{Conv: surface.Conversation{Channel: "scope-fixture"}, ID: "text-request"}, Author: surface.Author{ID: "guest-fixture", Kind: surface.Person}, Text: "!go dashboard request scope-fixture web"}
	r.f.Message(in)
	p := memberStatus(t, r, "")
	if p.Route != "web" || p.Notification != "delivered" || r.listener.minted != 0 {
		t.Fatal("text request did not use private notification-only path")
	}
	in.Text = "!go dashboard request scope-fixture local"
	r.f.Message(in)
	if got := memberStatus(t, r, ""); got.Reference != p.Reference || got.Route != "web" {
		t.Fatal("edited text replay changed its first intent")
	}
	in.Ref.ID = "text-status"
	in.Text = "!go dashboard request-status " + p.Reference
	r.f.Message(in)
	if len(directPosts(r.driver.Driver, "owner-fixture")) != 1 || len(directPosts(r.driver.Driver, "guest-fixture")) != 2 {
		t.Fatal("private text status duplicated notice or was not delivered")
	}
}

func TestMemberDashboardNoticeRechecksCurrentAuthorityAfterOpeningDM(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"scope", "owner"} {
		t.Run(change, func(t *testing.T) {
			r := newSetupDaemon(t)
			d := attachAccessDriver(r, "")
			d.beforeOwnerPost = func() {
				data := strings.Replace(setupSource, `"people":["grace"]`, `"people":[]`, 1)
				if change == "owner" {
					data = strings.Replace(setupSource, `"owner":"ada"`, `"owner":"grace"`, 1)
				}
				r.write(t, []byte(data))
			}
			r.command("racing-request", "guest-fixture", "request", control.DashboardSetupStatus{})
			if d.ownerAttempts != 0 || len(directPosts(r.driver.Driver, "owner-fixture")) != 0 {
				t.Fatal("private notice sent after current scope or owner changed")
			}
			var outcome string
			if e := r.st.DB.QueryRow(`SELECT outcome FROM dashboard_access_attempts`).Scan(&outcome); e != nil || outcome != "not_delivered" {
				t.Fatal("authority change lost truthful non-delivery")
			}
		})
	}
}
