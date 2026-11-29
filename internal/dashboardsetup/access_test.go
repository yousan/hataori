package dashboardsetup

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

var member = control.Caller{Principal: "grace", From: "chat:guest-fixture", Scopes: []string{"scope-fixture"}, May: control.OpDashboardRequest}

func accessOp(t *testing.T, s *Service, action, key string, p control.DashboardSetupStatus) control.DashboardSetupStatus {
	t.Helper()
	r := control.DashboardSetupRequest{Action: action, Key: key, Reference: p.Reference, Scope: "scope-fixture", Route: p.Route}
	out, e := s.Handle(context.Background(), member, r)
	if e != nil {
		t.Fatal(e)
	}
	if out.Ready || out.Applied {
		t.Fatal("notification granted sign-in or setup")
	}
	return out
}
func TestMemberRequestPersistsDeduplicatesAndVersionsChangedIntent(t *testing.T) {
	s, _, root := setupFixture(t)
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s.Now = func() time.Time { return now }
	var notices []AccessNotice
	s.Notify = func(_ context.Context, n AccessNotice) string { notices = append(notices, n); return "delivered" }
	p := accessOp(t, s, "request", "first", control.DashboardSetupStatus{})
	if p.State != "pending" || p.Notification != "delivered" || p.Attempts != 1 || len(notices) != 1 {
		t.Fatal("private pending delivery outcome missing")
	}
	if n := notices[0]; n.Identity != member.From || n.Requester != "grace" || n.Scope != "scope-fixture" || n.Version != p.Version || n.OwnerIdentity != "chat:owner-fixture" {
		t.Fatal("owner notice changed requester/scope/version")
	}
	same := accessOp(t, s, "request", "again", control.DashboardSetupStatus{})
	if same.Reference != p.Reference || len(notices) != 1 {
		t.Fatal("duplicate intent repeated owner notice")
	}
	edited := p
	edited.Route = "web"
	first := accessOp(t, s, "request", "first", edited)
	if first.Route != "local" || first.Reference != p.Reference || len(notices) != 1 {
		t.Fatal("edited replay changed its first intent")
	}
	// A new command can change intent; old versions cannot become decisions.
	changed := accessOp(t, s, "request", "changed", control.DashboardSetupStatus{Route: "web"})
	if changed.Reference == p.Reference || changed.Version == p.Version || changed.Notification != "deferred" || len(notices) != 1 {
		t.Fatal("changed intent lost version or rate bound")
	}
	if old := accessOp(t, s, "request-status", "", p); old.State != "superseded" {
		t.Fatal("old decision version remained current")
	}
	if e := s.Store.Close(); e != nil {
		t.Fatal(e)
	}
	reopened, e := store.Open(context.Background(), root)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	s.Store = reopened
	accessOp(t, s, "request-resume", "", changed)
	if len(notices) != 1 {
		t.Fatal("restart duplicated notice before retry window")
	}
	now = now.Add(10 * time.Minute)
	resumed := accessOp(t, s, "request-resume", "", control.DashboardSetupStatus{})
	if resumed.Reference != changed.Reference || resumed.Notification != "delivered" || len(notices) != 2 {
		t.Fatal("authenticated latest resume lost deferred request")
	}
	accessOp(t, s, "request-resume", "", changed)
	if len(notices) != 2 {
		t.Fatal("confirmed notice repeated")
	}
}
func TestMemberRequestIdentityAndScopeAreNotBearerPermissions(t *testing.T) {
	s, data, _ := setupFixture(t)
	s.Notify = func(context.Context, AccessNotice) string { return "delivered" }
	p := accessOp(t, s, "request", "first", control.DashboardSetupStatus{})
	for _, action := range []string{"request", "request-status", "request-resume"} {
		for _, actor := range []control.Caller{{Principal: "grace", From: member.From, Scopes: member.Scopes}, {Principal: "ada", From: "chat:owner-fixture", Scopes: member.Scopes, May: control.OpDashboardRequest}, {Principal: "grace", From: "chat:spoof-fixture", Scopes: member.Scopes, May: control.OpDashboardRequest}, {Principal: "grace", From: member.From, Scopes: []string{"unrelated-scope"}, May: control.OpDashboardRequest}, {Principal: "ada", From: member.From, Scopes: member.Scopes, May: control.OpDashboardRequest}} {
			_, e := s.Handle(context.Background(), actor, control.DashboardSetupRequest{Action: action, Key: "denied", Reference: p.Reference, Scope: "scope-fixture"})
			if !errors.Is(e, control.ErrForbidden) {
				t.Fatalf("%s bypassed identity/scope/class", action)
			}
		}
	}
	// A second mapped identity of the same named person remains distinct.
	*data = bytes.Replace(*data, []byte(`"ids":["chat:guest-fixture"]`), []byte(`"ids":["chat:guest-fixture","chat:second-fixture"]`), 1)
	second := member
	second.From = "chat:second-fixture"
	if _, e := s.Handle(context.Background(), second, control.DashboardSetupRequest{Action: "request-status", Reference: p.Reference}); !errors.Is(e, control.ErrForbidden) {
		t.Fatal("same named person silently merged surface identities")
	}
	*data = bytes.Replace(*data, []byte(`"people":["grace"]`), []byte(`"people":[]`), 1)
	if _, e := s.Handle(context.Background(), member, control.DashboardSetupRequest{Action: "request-resume", Reference: p.Reference}); !errors.Is(e, control.ErrForbidden) {
		t.Fatal("revoked scope remained authorized")
	}
}
func TestMemberRequestFailureBoundsAndUncertaintyRemainTruthful(t *testing.T) {
	for _, outcome := range []string{"owner_unreachable", "not_delivered", "delivery_unknown", "fixture-private-error#t=secret"} {
		t.Run(outcome, func(t *testing.T) {
			s, _, _ := setupFixture(t)
			now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
			s.Now = func() time.Time { return now }
			calls := 0
			s.Notify = func(context.Context, AccessNotice) string { calls++; return outcome }
			p := accessOp(t, s, "request", "first", control.DashboardSetupStatus{})
			want := outcome
			if strings.HasPrefix(outcome, "fixture") {
				want = "delivery_unknown"
			}
			if p.NotificationOutcome != want || p.Notification == "delivered" {
				t.Fatal("failure claimed private owner delivery")
			}
			for i := 0; i < 5; i++ {
				now = now.Add(time.Hour)
				p = accessOp(t, s, "request-resume", "", p)
			}
			if want == "delivery_unknown" {
				if calls != 1 || p.Notification != "delivery_unknown" {
					t.Fatal("ambiguous delivery was replayed")
				}
			} else if calls != store.AccessAttemptLimit || p.Notification != "retry_exhausted" {
				t.Fatal("known failure bypassed bounded retry or lost explicit exhaustion")
			}
			var n int
			s.Store.DB.QueryRow(`SELECT count(*) FROM dashboard_access_requests WHERE state='pending'`).Scan(&n)
			if n != 1 {
				t.Fatal("notification failure discarded request")
			}
			var raw string
			s.Store.DB.QueryRow(`SELECT group_concat(outcome) FROM dashboard_access_attempts`).Scan(&raw)
			if strings.Contains(raw, "secret") || strings.Contains(raw, "fixture-private") {
				t.Fatal("surface error persisted")
			}
		})
	}
}
func TestMemberRequestQueueStatusAndPureStatusDoNotNotify(t *testing.T) {
	s, data, _ := setupFixture(t)
	*data = bytes.Replace(*data, []byte(`"scopes":[`), []byte(`"scopes":[{"key":"scope-second","client":"chat","people":["grace"],"enabled":true},`), 1)
	calls := 0
	s.Notify = func(context.Context, AccessNotice) string { calls++; return "not_delivered" }
	p := accessOp(t, s, "request", "first", control.DashboardSetupStatus{})
	for i := 0; i < 4; i++ {
		accessOp(t, s, "request-status", "", p)
	}
	if calls != 1 {
		t.Fatal("status sent a notification")
	}
	// Fixture-only capacity fill: one authorized active intent is retained.
	_, e := s.Store.DB.Exec(`WITH RECURSIVE n(x) AS (VALUES(1) UNION ALL SELECT x+1 FROM n WHERE x<255) INSERT INTO dashboard_access_requests (reference,instance,requester,identity,scope,route,owner,source_version,version,state) SELECT 'fixture-'||x,(SELECT id FROM dashboard_setup_instance),'other','other:'||x,'other','local','ada','source','version','pending' FROM n`)
	if e != nil {
		t.Fatal(e)
	}
	actor := member
	actor.Scopes = append(append([]string{}, member.Scopes...), "scope-second")
	full, e := s.Handle(context.Background(), actor, control.DashboardSetupRequest{Action: "request", Key: "new-overflow", Scope: "scope-second"})
	if e != nil || full.State != "not_recorded" || full.Notification != "queue_full" || full.Reference != "" {
		t.Fatal("full queue silently lost or claimed to record request")
	}
	r := control.DashboardSetupRequest{Action: "request", Key: "overflow", Scope: "scope-fixture", Route: "web"}
	// A replacement uses the same slot and must not discard the original on failure.
	if _, e := s.Handle(context.Background(), member, r); e != nil {
		t.Fatal(e)
	}
	current, e := s.Store.LatestAccessRequest(context.Background(), "grace", member.From, "")
	if e != nil {
		t.Fatal(e)
	}
	if current.Scope != "scope-fixture" {
		t.Fatal(fmt.Sprint("wrong retained scope"))
	}
}

func TestMemberRequestCrashRetainsUncertaintyWithoutDuplicateNotice(t *testing.T) {
	s, _, root := setupFixture(t)
	s.Notify = func(context.Context, AccessNotice) string { panic("fixture crash after durable admission") }
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("fixture did not interrupt delivery")
			}
		}()
		s.Handle(context.Background(), member, control.DashboardSetupRequest{Action: "request", Key: "crashed", Scope: "scope-fixture"})
	}()
	if e := s.Store.Close(); e != nil {
		t.Fatal(e)
	}
	reopened, e := store.Open(context.Background(), root)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	s.Store = reopened
	calls := 0
	s.Notify = func(context.Context, AccessNotice) string { calls++; return "delivered" }
	p := accessOp(t, s, "request-resume", "", control.DashboardSetupStatus{})
	if calls != 0 || p.Notification != "delivery_unknown" || p.State != "pending" {
		t.Fatal("crash was replayed or pending intent disappeared")
	}
}

func TestMemberRequestChangedAuthorizationPreservesObservedDelivery(t *testing.T) {
	for _, outcome := range []string{"delivered", "not_delivered"} {
		t.Run(outcome, func(t *testing.T) {
			s, data, _ := setupFixture(t)
			now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
			s.Now = func() time.Time { return now }
			calls := 0
			s.Notify = func(context.Context, AccessNotice) string { calls++; return outcome }
			p := accessOp(t, s, "request", "first", control.DashboardSetupStatus{})
			// An unrelated edit still invalidates the exact source version, but
			// cannot erase the already observed private delivery outcome.
			*data = append(*data, '\n')
			for _, action := range []string{"request-status", "request-resume"} {
				p = accessOp(t, s, action, "", p)
				if p.State != "authorization_changed" || p.NotificationOutcome != outcome || p.Attempts != 1 || p.RetryAt != 0 || calls != 1 {
					t.Fatal("changed source erased delivery history or offered a stale retry")
				}
				if outcome == "delivered" && p.Notification != "delivered" {
					t.Fatal("delivered notice became undelivered after config edit")
				}
			}
		})
	}
}
