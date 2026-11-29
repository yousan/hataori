package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"
)

func accessStore(t *testing.T) (*Store, string) {
	t.Helper()
	root := newRoot(t)
	s, e := Open(context.Background(), root)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { s.Close() })
	return s, root
}
func fixtureAccess(key, scope, route string) AccessRequest {
	return AccessRequest{Requester: "member", Identity: "chat:member-fixture", Scope: scope, Route: route, Owner: "owner", SourceVersion: "source-fixture", Key: key}
}
func TestAccessRequestsPersistDistinctIntentAndReplayFirstKey(t *testing.T) {
	s, root := accessStore(t)
	ctx := context.Background()
	p, e := s.PutAccessRequest(ctx, fixtureAccess("first", "scope-one", "local"))
	if e != nil {
		t.Fatal(e)
	}
	duplicate, e := s.PutAccessRequest(ctx, fixtureAccess("again", "scope-one", "local"))
	if e != nil || duplicate.Reference != p.Reference || duplicate.Version != p.Version {
		t.Fatal("same intent created another notice version")
	}
	edited, e := s.PutAccessRequest(ctx, fixtureAccess("first", "scope-two", "web"))
	if e != nil || edited.Reference != p.Reference {
		t.Fatal("edited replay silently replaced its original intent")
	}
	changed, e := s.PutAccessRequest(ctx, fixtureAccess("changed", "scope-one", "web"))
	if e != nil || changed.Reference == p.Reference || changed.Version == p.Version {
		t.Fatal("changed route retained a stale decision version")
	}
	old, e := s.AccessRequest(ctx, p.Reference)
	if e != nil || old.State != "superseded" {
		t.Fatal("changed intent did not invalidate old version")
	}
	if _, _, e := s.ReserveAccessNotice(ctx, p, time.Now()); e == nil {
		t.Fatal("superseded intent admitted a notice")
	}
	if e := s.Close(); e != nil {
		t.Fatal(e)
	}
	reopened, e := Open(ctx, root)
	if e != nil {
		t.Fatal(e)
	}
	defer reopened.Close()
	got, e := reopened.LatestAccessRequest(ctx, "member", "chat:member-fixture", "")
	if e != nil || got.Reference != changed.Reference || got.State != "pending" {
		t.Fatal("restart lost pending request")
	}
	other, _ := accessStore(t)
	if _, e := other.AccessRequest(ctx, p.Reference); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("reference crossed instance")
	}
}
func TestAccessNoticeReservationSurvivesCrashAndRecordsDefiniteFailures(t *testing.T) {
	s, _ := accessStore(t)
	ctx := context.Background()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	p, e := s.PutAccessRequest(ctx, fixtureAccess("key", "scope-one", "local"))
	if e != nil {
		t.Fatal(e)
	}
	d, a, e := s.ReserveAccessNotice(ctx, p, now)
	if e != nil || !d.Send || a.ID == 0 {
		t.Fatal("eligible request was not durably admitted")
	}
	d, _, e = s.ReserveAccessNotice(ctx, p, now.Add(time.Hour))
	if e != nil || d.Send || d.State != "delivery_unknown" {
		t.Fatal("ambiguous crash was replayed")
	}
	if e := s.FinishAccessNotice(ctx, a, "not_delivered"); e != nil {
		t.Fatal(e)
	}
	d, _, e = s.ReserveAccessNotice(ctx, p, now.Add(time.Minute))
	if e != nil || d.Send || d.State != "deferred" {
		t.Fatal("failure bypassed durable rate window")
	}
	d, b, e := s.ReserveAccessNotice(ctx, p, now.Add(10*time.Minute))
	if e != nil || !d.Send || b.ID == a.ID {
		t.Fatal("known failure could not retry")
	}
	if e := s.FinishAccessNotice(ctx, b, "delivered"); e != nil {
		t.Fatal(e)
	}
	d, _, e = s.ReserveAccessNotice(ctx, p, now.Add(24*time.Hour))
	if e != nil || d.Send || d.State != "delivered" {
		t.Fatal("confirmed notice repeated")
	}
}
func TestAccessQueueLimitIsExplicitAndPreservesExistingRequests(t *testing.T) {
	s, _ := accessStore(t)
	ctx := context.Background()
	for i := 0; i < AccessQueuePerIdentity; i++ {
		if _, e := s.PutAccessRequest(ctx, fixtureAccess(fmt.Sprint(i), fmt.Sprint(i), "local")); e != nil {
			t.Fatal(e)
		}
	}
	if _, e := s.PutAccessRequest(ctx, fixtureAccess("overflow", "extra", "local")); !errors.Is(e, ErrAccessQueueFull) {
		t.Fatal("queue overflow was not explicit")
	}
	var n int
	if e := s.DB.QueryRow(`SELECT count(*) FROM dashboard_access_requests WHERE state='pending'`).Scan(&n); e != nil || n != AccessQueuePerIdentity {
		t.Fatal("queue limit discarded existing intent")
	}
	if _, e := s.PutAccessRequest(ctx, fixtureAccess("replace", "0", "web")); e != nil {
		t.Fatal("changed version cannot replace its own queue slot")
	}
}
