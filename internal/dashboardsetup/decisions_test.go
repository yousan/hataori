package dashboardsetup

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/store"
)

var decisionOwner = control.Caller{Principal: "ada", From: "chat:owner-fixture", May: control.OpDashboardDecision}

func decisionAccess(t *testing.T, s *Service, action, key string, p control.DashboardSetupStatus) control.DashboardSetupStatus {
	t.Helper()
	out, e := s.Handle(context.Background(), member, control.DashboardSetupRequest{Action: action, Key: key, Reference: p.Reference, Scope: "scope-fixture", Route: p.Route})
	if e != nil {
		t.Fatal(e)
	}
	return out
}
func decide(t *testing.T, s *Service, action string, p control.DashboardSetupStatus) control.DashboardSetupStatus {
	t.Helper()
	out, e := s.Handle(context.Background(), decisionOwner, control.DashboardSetupRequest{Action: action, Reference: p.Reference, Version: p.Version, Scope: p.Scope})
	if e != nil {
		t.Fatal(e)
	}
	return out
}
func TestMemberDecisionPersistsExactApprovalAndTerminalRevocation(t *testing.T) {
	s, data, root := setupFixture(t)
	before := bytes.Clone(*data)
	p := decisionAccess(t, s, "request", "first", control.DashboardSetupStatus{})
	a := decide(t, s, "approve", p)
	if !a.Granted || a.Ready || a.Applied {
		t.Fatal("approval became readiness or setup")
	}
	decide(t, s, "approve", p)
	if e := s.Store.Close(); e != nil {
		t.Fatal(e)
	}
	st, e := store.Open(context.Background(), root)
	if e != nil {
		t.Fatal(e)
	}
	defer st.Close()
	s.Store = st
	p = decisionAccess(t, s, "request-status", "", p)
	if !p.Granted || p.Grant == nil || p.Ready {
		t.Fatal("restart lost exact grant or invented readiness")
	}
	g := *p.Grant
	if e := s.VerifyGrant(context.Background(), g, control.WayLocal); e != nil {
		t.Fatal(e)
	}
	if e := s.VerifyGrant(context.Background(), g, control.WayWeb); !errors.Is(e, control.ErrForbidden) {
		t.Fatal("grant crossed listener route")
	}
	s.GrantReady = func(way control.Way) bool { return way == control.WayLocal }
	if got := decisionAccess(t, s, "request-resume", "", p); !got.Ready || !got.Granted {
		t.Fatal("approved requester could not resume existing intent")
	}
	decide(t, s, "revoke", p)
	decide(t, s, "revoke", p)
	if e := s.VerifyGrant(context.Background(), g, control.WayLocal); !errors.Is(e, control.ErrForbidden) {
		t.Fatal("revoked approval still validates")
	}
	if _, e := s.Handle(context.Background(), decisionOwner, control.DashboardSetupRequest{Action: "approve", Reference: p.Reference, Version: p.Version}); e == nil {
		t.Fatal("replayed approval reactivated revoked grant")
	}
	if got := decisionAccess(t, s, "request-resume", "", p); got.Granted || got.Ready || got.State != "revoked" {
		t.Fatal("revoked status retained capability")
	}
	if !bytes.Equal(before, *data) {
		t.Fatal("decision changed membership or owner config")
	}
}
func TestMemberDecisionRequiresCurrentOwnerClassIdentityScopeAndVersion(t *testing.T) {
	s, data, _ := setupFixture(t)
	p := decisionAccess(t, s, "request", "first", control.DashboardSetupStatus{})
	for _, action := range []string{"request-review", "approve", "deny", "revoke"} {
		for _, actor := range []control.Caller{member, {Principal: "ada", From: member.From, May: control.OpDashboardDecision}, {Principal: "ada", From: "chat:spoof-fixture", May: control.OpDashboardDecision}, {Principal: "ada", From: decisionOwner.From, May: control.OpSetup}} {
			if _, e := s.Handle(context.Background(), actor, control.DashboardSetupRequest{Action: action, Reference: p.Reference, Version: p.Version}); !errors.Is(e, control.ErrForbidden) {
				t.Fatal("decision bypassed owner/identity/class")
			}
		}
		if _, e := s.Handle(context.Background(), decisionOwner, control.DashboardSetupRequest{Action: action, Reference: p.Reference, Version: p.Version, Scope: "other-scope"}); !errors.Is(e, control.ErrForbidden) {
			t.Fatal("cross-scope decision accepted")
		}
	}
	for _, r := range []control.DashboardSetupRequest{{Action: "approve", Reference: p.Reference, Version: "old-version"}, {Action: "approve", Reference: "other-instance-ref", Version: p.Version}} {
		if _, e := s.Handle(context.Background(), decisionOwner, r); e == nil {
			t.Fatal("stale/cross-instance action accepted")
		}
	}
	*data = bytes.Replace(*data, []byte(`"owner":"ada"`), []byte(`"owner":"grace"`), 1)
	if _, e := s.Handle(context.Background(), decisionOwner, control.DashboardSetupRequest{Action: "approve", Reference: p.Reference, Version: p.Version}); !errors.Is(e, control.ErrForbidden) {
		t.Fatal("former owner still approves")
	}
}
func TestMemberGrantRemovalCannotReviveAfterConfigurationIsRestored(t *testing.T) {
	for _, edit := range []string{"scope", "identity", "owner"} {
		t.Run(edit, func(t *testing.T) {
			s, data, _ := setupFixture(t)
			before := bytes.Clone(*data)
			p := decisionAccess(t, s, "request", "first", control.DashboardSetupStatus{})
			decide(t, s, "approve", p)
			p = decisionAccess(t, s, "request-status", "", p)
			g := *p.Grant
			switch edit {
			case "scope":
				*data = bytes.Replace(*data, []byte(`"people":["grace"]`), []byte(`"people":[]`), 1)
			case "identity":
				*data = bytes.Replace(*data, []byte("chat:guest-fixture"), []byte("chat:other-fixture"), 1)
			case "owner":
				*data = bytes.Replace(*data, []byte(`"owner":"ada"`), []byte(`"owner":"grace"`), 1)
			}
			if e := s.VerifyGrant(context.Background(), g, control.WayLocal); !errors.Is(e, control.ErrForbidden) {
				t.Fatal("removed authorization still valid")
			}
			*data = before
			if e := s.VerifyGrant(context.Background(), g, control.WayLocal); !errors.Is(e, control.ErrForbidden) {
				t.Fatal("restoring config revived revoked session")
			}
		})
	}
}

func TestMemberGrantOutOfScopeStatusAndResumePreserveApproval(t *testing.T) {
	for _, action := range []string{"request-status", "request-resume"} {
		for _, scopes := range [][]string{nil, {"other-conversation"}} {
			t.Run(action+"/"+strings.Join(scopes, ","), func(t *testing.T) {
				s, _, _ := setupFixture(t)
				p := decisionAccess(t, s, "request", "first", control.DashboardSetupStatus{})
				decide(t, s, "approve", p)
				p = decisionAccess(t, s, "request-status", "", p)
				g := *p.Grant
				outside := member
				outside.Scopes = scopes
				out, e := s.Handle(context.Background(), outside, control.DashboardSetupRequest{Action: action, Reference: p.Reference, Scope: p.Scope})
				if !errors.Is(e, control.ErrForbidden) || out.Reference != "" || out.Grant != nil {
					t.Fatal("out-of-scope invocation disclosed or used the grant")
				}
				row, e := s.Store.AccessRequest(context.Background(), p.Reference)
				if e != nil || row.Decision != "approved" {
					t.Fatal("out-of-scope invocation revoked unchanged configured authorization")
				}
				if e := s.VerifyGrant(context.Background(), g, control.WayLocal); e != nil {
					t.Fatal("out-of-scope invocation quarantined a valid grant")
				}
				if got := decisionAccess(t, s, "request-resume", "", p); !got.Granted || got.Grant == nil || *got.Grant != g {
					t.Fatal("original authorized conversation could not resume its grant")
				}
			})
		}
	}
}

func TestMemberGrantInvalidationSurvivesCanceledUseAndRetriesFailedWrites(t *testing.T) {
	for _, path := range []string{"verify", "resume", "mint", "approve"} {
		for _, failure := range []string{"canceled", "store"} {
			if failure == "canceled" && path != "verify" {
				continue // cancellation after the grant was read, at the source observation
			}
			t.Run(path+"/"+failure, func(t *testing.T) {
				s, data, _ := setupFixture(t)
				before := bytes.Clone(*data)
				p := decisionAccess(t, s, "request", "first", control.DashboardSetupStatus{})
				decide(t, s, "approve", p)
				p = decisionAccess(t, s, "request-status", "", p)
				g := *p.Grant
				*data = bytes.Replace(*data, []byte(`"people":["grace"]`), []byte(`"people":[]`), 1)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				read := s.Read
				if failure == "canceled" {
					s.Read = func() ([]byte, error) { cancel(); return read() }
				} else if _, e := s.Store.DB.Exec(`CREATE TRIGGER refuse_revocation BEFORE UPDATE OF decision ON dashboard_access_requests WHEN NEW.decision='revoked' BEGIN SELECT RAISE(ABORT, 'fixture refusal'); END`); e != nil {
					t.Fatal(e)
				}
				var e error
				switch path {
				case "verify":
					e = s.VerifyGrant(ctx, g, control.WayLocal)
				case "resume":
					_, e = s.Handle(ctx, member, control.DashboardSetupRequest{Action: "request-resume", Reference: p.Reference})
				case "mint":
					caller := member
					caller.DashboardGrant = &g
					_, e = s.AuthorizeMemberLink(ctx, caller, control.WayLocal)
				case "approve":
					_, e = s.Handle(ctx, decisionOwner, control.DashboardSetupRequest{Action: "approve", Reference: p.Reference, Version: p.Version})
				}
				if e == nil {
					t.Fatal("removed authorization accepted")
				}
				s.Read, *data = read, before
				if e := s.VerifyGrant(context.Background(), g, control.WayLocal); !errors.Is(e, control.ErrForbidden) {
					t.Fatal("restoration revived approval after failed invalidation")
				}
				if failure == "store" {
					if _, e := s.Store.DB.Exec(`DROP TRIGGER refuse_revocation`); e != nil {
						t.Fatal(e)
					}
					if e := s.VerifyGrant(context.Background(), g, control.WayLocal); !errors.Is(e, control.ErrForbidden) {
						t.Fatal("persistence recovery revived quarantined approval")
					}
				}
				row, e := s.Store.AccessRequest(context.Background(), p.Reference)
				if e != nil || row.Decision != "revoked" {
					t.Fatal("observed invalidation was not committed after recovery")
				}
				fresh := &Service{Store: s.Store, Read: read}
				if e := fresh.VerifyGrant(context.Background(), g, control.WayLocal); !errors.Is(e, control.ErrForbidden) {
					t.Fatal("restart revived committed invalidation")
				}
			})
		}
	}
}

func TestMemberGrantMintSecondObservationPersistsRemovalDespiteCancellation(t *testing.T) {
	s, data, _ := setupFixture(t)
	p := decisionAccess(t, s, "request", "first", control.DashboardSetupStatus{})
	decide(t, s, "approve", p)
	p = decisionAccess(t, s, "request-status", "", p)
	g := *p.Grant
	caller := member
	caller.DashboardGrant = &g
	before, read := bytes.Clone(*data), s.Read
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reads := 0
	s.Read = func() ([]byte, error) {
		reads++
		if reads == 2 {
			*data = bytes.Replace(*data, []byte(`"people":["grace"]`), []byte(`"people":[]`), 1)
			cancel()
		}
		return read()
	}
	if _, e := s.AuthorizeMemberLink(ctx, caller, control.WayLocal); !errors.Is(e, control.ErrForbidden) {
		t.Fatal("mint accepted authorization removed by its second observation")
	}
	s.Read, *data = read, before
	if e := s.VerifyGrant(context.Background(), g, control.WayLocal); !errors.Is(e, control.ErrForbidden) {
		t.Fatal("restoration revived a canceled mint's observed removal")
	}
	row, e := s.Store.AccessRequest(context.Background(), p.Reference)
	if e != nil || row.Decision != "revoked" {
		t.Fatal("canceled mint did not persist observed revocation")
	}
}
func TestMemberGrantDescriptorAndMintCallerAreNotBearerPermissions(t *testing.T) {
	s, _, _ := setupFixture(t)
	p := decisionAccess(t, s, "request", "first", control.DashboardSetupStatus{})
	decide(t, s, "approve", p)
	p = decisionAccess(t, s, "request-status", "", p)
	g := *p.Grant
	for _, mutate := range []func(*control.DashboardGrant){func(g *control.DashboardGrant) { g.Instance = "other" }, func(g *control.DashboardGrant) { g.Identity = "chat:other" }, func(g *control.DashboardGrant) { g.Scope = "other" }, func(g *control.DashboardGrant) { g.Version = "old" }, func(g *control.DashboardGrant) { g.Requester = "ada" }} {
		bad := g
		mutate(&bad)
		if e := s.VerifyGrant(context.Background(), bad, control.WayLocal); !errors.Is(e, control.ErrForbidden) {
			t.Fatal("forged grant descriptor accepted")
		}
	}
	caller := member
	caller.DashboardGrant = &g
	if _, e := s.AuthorizeMemberLink(context.Background(), caller, control.WayLocal); e != nil {
		t.Fatal(e)
	}
	caller.From = "chat:other-fixture"
	if _, e := s.AuthorizeMemberLink(context.Background(), caller, control.WayLocal); !errors.Is(e, control.ErrForbidden) {
		t.Fatal("grant reference let wrong caller mint")
	}
	decide(t, s, "deny", decisionAccess(t, s, "request", "new-denied", control.DashboardSetupStatus{Route: "web"}))
	if _, e := s.AuthorizeMemberLink(context.Background(), member, control.WayLocal); !errors.Is(e, control.ErrForbidden) {
		t.Fatal("missing grant let caller mint")
	}
}

func TestMemberGrantSupersededApprovalIsForbidden(t *testing.T) {
	s, _, _ := setupFixture(t)
	ctx := context.Background()
	p := decisionAccess(t, s, "request", "first", control.DashboardSetupStatus{Route: "local"})
	decide(t, s, "approve", p)
	p = decisionAccess(t, s, "request-status", "", p)
	if !p.Granted || p.Grant == nil {
		t.Fatal("approved requester did not receive its grant")
	}
	g := *p.Grant
	if e := s.VerifyGrant(ctx, g, control.WayLocal); e != nil {
		t.Fatalf("original approval does not validate: %v", e)
	}

	next := decisionAccess(t, s, "request", "changed-route", control.DashboardSetupStatus{Route: "web"})
	if next.Reference == p.Reference || next.Version == p.Version || next.Scope != p.Scope || next.Route != "web" {
		t.Fatal("new route did not create a distinct request for the same scope")
	}
	row, e := s.Store.AccessRequest(ctx, g.Reference)
	if e != nil {
		t.Fatal(e)
	}
	if row.State != "superseded" || row.Decision != "approved" || grantOf(row) != g {
		t.Fatal("old request did not retain its approved decision and exact grant while superseded")
	}
	if e := s.VerifyGrant(ctx, g, control.WayLocal); !errors.Is(e, control.ErrForbidden) {
		t.Fatalf("superseded approval still validates: got %v, want ErrForbidden", e)
	}
}

func TestMemberGrantCannotMintForAnotherConfiguredScopeMember(t *testing.T) {
	s, data, _ := setupFixture(t)
	ctx := context.Background()
	*data = bytes.Replace(*data, []byte(`{"name":"grace","ids":["chat:guest-fixture"]}`), []byte(`{"name":"grace","ids":["chat:guest-fixture"]},{"name":"linus","ids":["chat:second-fixture"]}`), 1)
	*data = bytes.Replace(*data, []byte(`"people":["grace"]`), []byte(`"people":["grace","linus"]`), 1)
	other := control.Caller{Principal: "linus", From: "chat:second-fixture", Scopes: []string{"scope-fixture"}, May: control.OpDashboardRequest}
	_, cfg, e := s.accessSource()
	if e != nil {
		t.Fatal(e)
	}
	if !accessAuthorized(cfg, other, "scope-fixture") {
		t.Fatal("second configured member does not pass the scope check")
	}

	p := decisionAccess(t, s, "request", "first", control.DashboardSetupStatus{})
	decide(t, s, "approve", p)
	p = decisionAccess(t, s, "request-status", "", p)
	if !p.Granted || p.Grant == nil {
		t.Fatal("approved requester did not receive its grant")
	}
	g := *p.Grant
	caller := member
	caller.DashboardGrant = &g
	if got, e := s.AuthorizeMemberLink(ctx, caller, control.WayLocal); e != nil || got != g {
		t.Fatalf("approved requester could not mint its own grant: %v", e)
	}

	// Scope membership alone does not approve this second member's use of the grant.
	other.DashboardGrant = &g
	if got, e := s.AuthorizeMemberLink(ctx, other, control.WayLocal); !errors.Is(e, control.ErrForbidden) || got != (control.DashboardGrant{}) {
		t.Fatalf("another scope member minted with a grant it was never given: got %v, want ErrForbidden and no grant", e)
	}
}

func TestMemberDecisionSurvivesListenerAndUnrelatedConfigurationChanges(t *testing.T) {
	s, data, _ := setupFixture(t)
	p := decisionAccess(t, s, "request", "first", control.DashboardSetupStatus{})
	// Listener configuration after the application is a separate owner step.
	*data = bytes.Replace(*data, []byte(`"trigger":"!go"`), []byte(`"dashboard":{"listen":"127.0.0.1:7466"},"trigger":"!go"`), 1)
	decide(t, s, "approve", p)
	p = decisionAccess(t, s, "request-status", "", p)
	if !p.Granted || p.Grant == nil {
		t.Fatal("listener setup required a fresh application")
	}
	*data = append(*data, '\n')
	if got := decisionAccess(t, s, "request", "duplicate-after-listener-edit", control.DashboardSetupStatus{}); !got.Granted || got.Reference != p.Reference {
		t.Fatal("same approved intent was silently replaced after unrelated config edit")
	}
	if e := s.VerifyGrant(context.Background(), *p.Grant, control.WayLocal); e != nil {
		t.Fatal("unrelated edit revoked a scoped decision")
	}
}
