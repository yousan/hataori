package dashboardsetup

import (
	"context"
	"errors"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

func TestMemberDecisionDeniedRequestNeverGrantsOnResume(t *testing.T) {
	s, _, _ := setupFixture(t)
	ctx := context.Background()
	// A listener that is serving and a wait that always succeeds, so a denied
	// request that reached the approved path would report readiness.
	s.GrantReady = func(control.Way) bool { return true }
	s.GrantWait = func(context.Context, control.Way) bool { return true }
	p := decisionAccess(t, s, "request", "first", control.DashboardSetupStatus{})
	if d := decide(t, s, "deny", p); d.State != "denied" || d.Granted {
		t.Fatalf("deny reported state %q granted %v, want denied and no grant", d.State, d.Granted)
	}

	got := decisionAccess(t, s, "request-resume", "", p)
	if got.Granted || got.Grant != nil || got.Ready || got.State != "denied" {
		t.Fatalf("resume of a denied request: state %q granted %v grant %v ready %v, want denied with no grant or readiness", got.State, got.Granted, got.Grant, got.Ready)
	}

	if _, e := s.Handle(ctx, decisionOwner, control.DashboardSetupRequest{Action: "approve", Reference: p.Reference, Version: p.Version, Scope: p.Scope}); e == nil {
		t.Fatal("a later approve of the denied version was accepted")
	}
	row, e := s.Store.AccessRequest(ctx, p.Reference)
	if e != nil {
		t.Fatal(e)
	}
	if row.Decision != "denied" || row.Version != p.Version {
		t.Fatalf("denied row changed to decision %q version %q", row.Decision, row.Version)
	}
	if got := decisionAccess(t, s, "request-resume", "", p); got.Granted || got.Grant != nil || got.Ready || got.State != "denied" {
		t.Fatalf("resume after a refused approve: state %q granted %v, want denied with no grant", got.State, got.Granted)
	}

	g := grantOf(row)
	if e := s.VerifyGrant(ctx, g, control.Way(g.Route)); !errors.Is(e, control.ErrForbidden) {
		t.Fatalf("VerifyGrant accepted a grant built from the denied row: %v", e)
	}
	caller := member
	caller.DashboardGrant = &g
	if out, e := s.AuthorizeMemberLink(ctx, caller, control.Way(g.Route)); !errors.Is(e, control.ErrForbidden) || out != (control.DashboardGrant{}) {
		t.Fatalf("AuthorizeMemberLink minted from the denied row: %v", e)
	}
}

func TestMemberDecisionStaleDenyAndRevokeChangeNothing(t *testing.T) {
	for _, decided := range []string{"pending", "approved"} {
		for _, action := range []string{"deny", "revoke"} {
			t.Run(decided+"/"+action, func(t *testing.T) {
				s, _, _ := setupFixture(t)
				ctx := context.Background()
				// A changed intent supersedes the first request. A decision that
				// names the current reference with the first request's version is
				// stale and must be refused by the version guard itself.
				old := decisionAccess(t, s, "request", "first", control.DashboardSetupStatus{Route: "local"})
				p := decisionAccess(t, s, "request", "changed-route", control.DashboardSetupStatus{Route: "web"})
				if p.Reference == old.Reference || p.Version == old.Version {
					t.Fatal("changed intent did not create a new request version")
				}
				var g control.DashboardGrant
				if decided == "approved" {
					decide(t, s, "approve", p)
					p = decisionAccess(t, s, "request-status", "", p)
					if !p.Granted || p.Grant == nil {
						t.Fatal("approved requester did not receive its grant")
					}
					g = *p.Grant
				}
				before, e := s.Store.AccessRequest(ctx, p.Reference)
				if e != nil {
					t.Fatal(e)
				}
				if before.Decision != decided {
					t.Fatalf("fixture decision %q, want %q", before.Decision, decided)
				}

				if _, e := s.Handle(ctx, decisionOwner, control.DashboardSetupRequest{Action: action, Reference: p.Reference, Version: old.Version, Scope: p.Scope}); !errors.Is(e, store.ErrAccessDecision) {
					t.Fatalf("stale %s with a superseded version: got %v, want the version guard's %v", action, e, store.ErrAccessDecision)
				}
				// The old owner notice itself names the superseded row.
				oldBefore, e := s.Store.AccessRequest(ctx, old.Reference)
				if e != nil {
					t.Fatal(e)
				}
				if _, e := s.Handle(ctx, decisionOwner, control.DashboardSetupRequest{Action: action, Reference: old.Reference, Version: old.Version, Scope: old.Scope}); e == nil {
					t.Fatalf("%s from the superseded request's own notice was accepted", action)
				}
				if oldAfter, e := s.Store.AccessRequest(ctx, old.Reference); e != nil || oldAfter != oldBefore {
					t.Fatalf("%s from the superseded request's notice changed its row: %v", action, e)
				}
				after, e := s.Store.AccessRequest(ctx, p.Reference)
				if e != nil {
					t.Fatal(e)
				}
				if after != before {
					t.Fatalf("stale %s changed the stored row: decision %q -> %q, version %q -> %q", action, before.Decision, after.Decision, before.Version, after.Version)
				}
				if decided == "approved" {
					if e := s.VerifyGrant(ctx, g, control.WayWeb); e != nil {
						t.Fatalf("approved grant no longer validates after a stale %s: %v", action, e)
					}
					caller := member
					caller.DashboardGrant = &g
					if _, e := s.AuthorizeMemberLink(ctx, caller, control.WayWeb); e != nil {
						t.Fatalf("approved requester could not mint after a stale %s: %v", action, e)
					}
				}
			})
		}
	}
}
