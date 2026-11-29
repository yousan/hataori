package dashboardsetup

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/store"
)

func grantOf(p store.AccessRequest) control.DashboardGrant {
	return control.DashboardGrant{Instance: p.Instance, Reference: p.Reference, Version: p.Version, Requester: p.Requester, Identity: p.Identity, Scope: p.Scope, Route: p.Route}
}
func grantCaller(g control.DashboardGrant) control.Caller {
	return control.Caller{Principal: control.Principal(g.Requester), From: g.Identity, Scopes: []string{g.Scope}, May: control.OpDashboardRequest}
}
func decisionStatus(p store.AccessRequest) control.DashboardSetupStatus {
	return control.DashboardSetupStatus{Reference: p.Reference, Version: p.Version, State: p.Decision, Requester: p.Requester, Identity: p.Identity, Scope: p.Scope, Route: p.Route, Granted: p.Decision == "approved", Message: "This exact request's decision is durable. Approval adds no scope or owner capability and does not prove listener readiness. The requester must resume privately for a revalidated personal link."}
}
func (s *Service) handleDecision(ctx context.Context, caller control.Caller, r control.DashboardSetupRequest) (control.DashboardSetupStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, cfg, e := s.accessSource()
	if e != nil {
		return control.DashboardSetupStatus{}, e
	}
	if !caller.May.Has(control.OpDashboardDecision) || authorize(data, caller) != nil {
		return control.DashboardSetupStatus{}, control.ErrForbidden
	}
	p, e := s.Store.AccessRequest(ctx, r.Reference)
	if e != nil || (r.Scope != "" && r.Scope != p.Scope) {
		return control.DashboardSetupStatus{}, control.ErrForbidden
	}
	if r.Action == "request-review" {
		out := decisionStatus(p)
		if p.State != "pending" {
			out.State, out.Granted = "superseded", false
		} else if p.Decision == "approved" && s.VerifyGrant(ctx, grantOf(p), control.Way(p.Route)) != nil {
			out.State, out.Granted = "authorization_changed", false
			if current, e := s.Store.AccessRequest(ctx, p.Reference); e == nil && current.Decision == "revoked" {
				out.State = "revoked"
			}
		}
		return out, nil
	}
	if r.Version == "" || r.Version != p.Version {
		return control.DashboardSetupStatus{}, store.ErrAccessDecision
	}
	if r.Action == "approve" {
		if p.Decision == "approved" && s.VerifyGrant(ctx, grantOf(p), control.Way(p.Route)) != nil {
			return control.DashboardSetupStatus{}, control.ErrForbidden
		}
		if p.Owner != cfg.People.Owner() || !accessAuthorized(cfg, grantCaller(grantOf(p)), p.Scope) {
			return control.DashboardSetupStatus{}, control.ErrForbidden
		}
	}
	p, e = s.Store.DecideAccess(ctx, p, r.Action, cfg.People.Owner(), grantAuthorityVersion(cfg, grantOf(p)))
	if e != nil {
		return control.DashboardSetupStatus{}, errors.New("dashboard access: exact decision is stale, terminal or unavailable")
	}
	return decisionStatus(p), nil
}

// VerifyGrant is common to mint, exchange and every authenticated member read.
// Caller identity is checked separately at mint; a signed session binds this
// immutable descriptor, whose reference alone has no authority.
func (s *Service) VerifyGrant(ctx context.Context, g control.DashboardGrant, way control.Way) error {
	s.grantMu.Lock()
	defer s.grantMu.Unlock()
	if _, invalid := s.invalidGrants[g]; invalid {
		s.persistInvalidGrant(ctx, g)
		return control.ErrForbidden
	}
	p, e := s.Store.AccessRequest(ctx, g.Reference)
	if e != nil || grantOf(p) != g || p.State != "pending" || p.Decision != "approved" {
		return control.ErrForbidden
	}
	_, cfg, e := s.accessSource()
	if e != nil {
		return control.ErrForbidden
	}
	if p.AuthorityVersion != grantAuthorityVersion(cfg, g) || p.Owner != cfg.People.Owner() || p.DecisionBy != cfg.People.Owner() || !accessAuthorized(cfg, grantCaller(g), g.Scope) {
		s.persistInvalidGrant(ctx, g)
		return control.ErrForbidden
	}
	if string(way) != p.Route {
		return control.ErrForbidden
	}
	return nil
}

// persistInvalidGrant holds grantMu. Cancellation of the requesting read must
// not cancel an observed revocation. Storage failures quarantine the approval
// in this process and retry before reuse, including after source restoration.
// No background retry runs, and no failed write is called durable.
func (s *Service) persistInvalidGrant(ctx context.Context, g control.DashboardGrant) {
	if s.invalidGrants == nil {
		s.invalidGrants = make(map[control.DashboardGrant]struct{})
	}
	s.invalidGrants[g] = struct{}{}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	// The descriptor was validated before observing its removal. The store
	// compares this exact instance/reference/version without a cancellable
	// reload that could lose the already observed invalidity.
	p := store.AccessRequest{Instance: g.Instance, Reference: g.Reference, Version: g.Version}
	if s.Store.InvalidateAccessGrant(writeCtx, p) == nil {
		delete(s.invalidGrants, g)
	}
}

func (s *Service) invalidateGrant(ctx context.Context, g control.DashboardGrant) {
	s.grantMu.Lock()
	defer s.grantMu.Unlock()
	s.persistInvalidGrant(ctx, g)
}

func (s *Service) AuthorizeMemberLink(ctx context.Context, caller control.Caller, way control.Way) (control.DashboardGrant, error) {
	if caller.DashboardGrant == nil {
		return control.DashboardGrant{}, control.ErrForbidden
	}
	g := *caller.DashboardGrant
	if caller.From != g.Identity || string(caller.Principal) != g.Requester {
		return control.DashboardGrant{}, control.ErrForbidden
	}
	if e := s.VerifyGrant(ctx, g, way); e != nil {
		return control.DashboardGrant{}, e
	}
	_, cfg, e := s.accessSource()
	if e != nil {
		return control.DashboardGrant{}, control.ErrForbidden
	}
	if !accessAuthorized(cfg, grantCaller(g), g.Scope) {
		s.invalidateGrant(ctx, g)
		return control.DashboardGrant{}, control.ErrForbidden
	}
	if !accessAuthorized(cfg, control.Caller{Principal: caller.Principal, From: caller.From, Scopes: caller.Scopes, May: control.OpDashboardRequest}, g.Scope) {
		return control.DashboardGrant{}, control.ErrForbidden
	}
	return g, nil
}

// Listener/configuration readiness is independent from access approval. Bind
// only the exact request's current authorization, so configuring a listener or
// changing an unrelated scope never requires a fresh member application.
func grantAuthorityVersion(cfg *instance.Config, g control.DashboardGrant) string {
	client, _, _ := people.Split(g.Identity)
	name, _ := cfg.People.Resolve(g.Identity)
	var enabled bool
	var scopeClient string
	for _, sc := range cfg.Scopes {
		if sc.Key == g.Scope {
			enabled, scopeClient = sc.Enabled, sc.Client
		}
	}
	b, _ := json.Marshal(struct {
		Owner, Requester, Identity, Scope, Route, Resolved, ScopeClient string
		OwnerIDs                                                        []string
		Allowed, Enabled                                                bool
	}{cfg.People.Owner(), g.Requester, g.Identity, g.Scope, g.Route, name, scopeClient, cfg.People.IDs(cfg.People.Owner(), client), cfg.People.May(g.Requester, g.Scope), enabled})
	return accessFingerprint(b)
}
