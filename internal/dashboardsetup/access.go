package dashboardsetup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/store"
)

// AccessNotice is owner-private, bounded metadata. It carries no credentials,
// source config, signed link, response handle or implemented approval control.
type AccessNotice struct {
	Owner, OwnerIdentity, Requester, Identity, Scope, Route, Reference, Version string
}

// AuthorizeAccessNotice rechecks the durable exact intent and current identity,
// scope and owner at the private sender boundary, including after opening a DM.
func (s *Service) AuthorizeAccessNotice(ctx context.Context, n AccessNotice) error {
	p, e := s.Store.AccessRequest(ctx, n.Reference)
	if e != nil || p.State != "pending" || p.Decision != "pending" || p.Version != n.Version || p.Requester != n.Requester || p.Identity != n.Identity || p.Scope != n.Scope || p.Route != n.Route || p.Owner != n.Owner {
		return control.ErrForbidden
	}
	data, cfg, e := s.accessSource()
	if e != nil || p.SourceVersion != accessFingerprint(data) {
		return control.ErrForbidden
	}
	caller := control.Caller{Principal: control.Principal(p.Requester), From: p.Identity, Scopes: []string{p.Scope}, May: control.OpDashboardRequest}
	if !accessAuthorized(cfg, caller, p.Scope) || cfg.People.Owner() != n.Owner {
		return control.ErrForbidden
	}
	client, _, _ := people.Split(p.Identity)
	ids := cfg.People.IDs(n.Owner, client)
	if len(ids) == 0 || n.OwnerIdentity != people.Join(client, ids[0]) {
		return control.ErrForbidden
	}
	return nil
}

func accessFingerprint(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
func accessAuthorized(cfg *instance.Config, caller control.Caller, scope string) bool {
	if !caller.May.Has(control.OpDashboardRequest) || caller.From == "" || caller.Principal == "" || cfg.People == nil || string(caller.Principal) == cfg.People.Owner() {
		return false
	}
	name, ok := cfg.People.Resolve(caller.From)
	if !ok || name != string(caller.Principal) || !cfg.People.May(name, scope) || !slices.Contains(caller.Scopes, scope) {
		return false
	}
	client, _, ok := people.Split(caller.From)
	if !ok {
		return false
	}
	for _, sc := range cfg.Scopes {
		if sc.Key == scope {
			return sc.Enabled && sc.Client == client
		}
	}
	return false
}
func (s *Service) accessSource() ([]byte, *instance.Config, error) {
	data, e := s.Read()
	if e != nil {
		return nil, nil, errors.New("dashboard access: current configuration unavailable")
	}
	cfg, e := instance.ParseConfig(data)
	if e != nil {
		return nil, nil, errors.New("dashboard access: current configuration unavailable")
	}
	return data, cfg, nil
}
func (s *Service) accessNow() time.Time {
	if s.Now != nil {
		return s.Now().UTC().Truncate(time.Second)
	}
	return time.Now().UTC().Truncate(time.Second)
}
func (s *Service) handleAccess(ctx context.Context, caller control.Caller, r control.DashboardSetupRequest) (control.DashboardSetupStatus, error) {
	out, e := s.accessStatus(ctx, caller, r)
	if e != nil || r.Action != "request-resume" || !out.Granted || out.Ready || out.Grant == nil || s.GrantWait == nil {
		return out, e
	}
	// A current approval whose listener is not serving yet, as right after a
	// daemon start: wait for it outside the service lock, then read this same
	// request again so its authorization and readiness are checked afresh.
	if !s.GrantWait(ctx, control.Way(out.Grant.Route)) {
		return out, nil
	}
	again := r
	again.Reference = out.Reference
	return s.accessStatus(ctx, caller, again)
}
func (s *Service) accessStatus(ctx context.Context, caller control.Caller, r control.DashboardSetupRequest) (control.DashboardSetupStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, cfg, e := s.accessSource()
	if e != nil {
		return control.DashboardSetupStatus{}, e
	}
	var p store.AccessRequest
	if r.Action == "request" {
		if !accessAuthorized(cfg, caller, r.Scope) {
			return control.DashboardSetupStatus{}, control.ErrForbidden
		}
		if r.Key == "" || len(r.Key) > 256 {
			return control.DashboardSetupStatus{}, errors.New("dashboard access: a bounded non-secret request key is required")
		}
		route := r.Route
		if route == "" {
			route = "local"
		}
		if route != "local" && route != "web" {
			return control.DashboardSetupStatus{}, errors.New("dashboard access: route must be local or web")
		}
		candidate := store.AccessRequest{Requester: string(caller.Principal), Identity: caller.From, Scope: r.Scope, Route: route, Owner: cfg.People.Owner(), SourceVersion: accessFingerprint(data), Key: accessFingerprint([]byte("dashboard-access-request\x00" + r.Key))}
		candidate.AuthorityVersion = grantAuthorityVersion(cfg, grantOf(candidate))
		p, e = s.Store.PutAccessRequest(ctx, candidate)
		if errors.Is(e, store.ErrAccessQueueFull) {
			return control.DashboardSetupStatus{State: "not_recorded", Scope: r.Scope, Route: route, Notification: "queue_full", Message: "Pending request capacity is full. This request was not recorded; retry later. Access has not been granted."}, nil
		}
	} else if r.Reference == "" {
		p, e = s.Store.LatestAccessRequest(ctx, string(caller.Principal), caller.From, r.Scope)
	} else {
		p, e = s.Store.AccessRequest(ctx, r.Reference)
	}
	if store.IsMissingDashboardSetup(e) {
		return control.DashboardSetupStatus{}, control.ErrForbidden
	}
	if e != nil {
		return control.DashboardSetupStatus{}, errors.New("dashboard access: pending state unavailable")
	}
	if p.Requester != string(caller.Principal) || p.Identity != caller.From || (r.Scope != "" && r.Scope != p.Scope) {
		return control.DashboardSetupStatus{}, control.ErrForbidden
	}
	if !accessAuthorized(cfg, caller, p.Scope) {
		// A different conversation can restrict this invocation without
		// changing the stored identity's configured authorization.
		if p.Decision == "approved" && !accessAuthorized(cfg, grantCaller(grantOf(p)), p.Scope) {
			s.invalidateGrant(ctx, grantOf(p))
		}
		return control.DashboardSetupStatus{}, control.ErrForbidden
	}
	out := control.DashboardSetupStatus{Reference: p.Reference, Version: p.Version, State: p.State, Scope: p.Scope, Route: p.Route, Message: "Request recorded only. Dashboard sign-in requires the current owner's explicit decision; notification alone grants nothing. Use request-status or request-resume with this bot. Edited commands keep their first intent; send a new request to change it."}
	if p.State != "pending" {
		out.Notification = "superseded"
		out.Message = "This request version was superseded by a changed intent. No permission was granted."
		return out, nil
	}
	if p.Decision != "pending" {
		out = decisionStatus(p)
		out.Granted = false
		out.Message = "This request is " + p.Decision + ". It cannot send another owner notice or reuse a denied/revoked approval."
		if p.Decision == "approved" {
			g := grantOf(p)
			way := control.Way(p.Route)
			if s.VerifyGrant(ctx, g, way) != nil {
				out.State = "authorization_changed"
				out.Message = "Current authorization changed. This approval is no longer usable; no link was issued."
			} else {
				out.Granted, out.Grant = true, &g
				out.Ready = s.GrantReady != nil && s.GrantReady(way)
				out.Message = "Approved for this distinct identity and scope only. Resume explicitly for a newly revalidated personal link."
				if !out.Ready {
					out.Message += " The selected listener is not observed serving. Ask the operator to check it, then resume this same request."
				}
			}
		}
		return out, nil
	}
	now := s.accessNow()
	changed := p.SourceVersion != accessFingerprint(data) || p.Owner != cfg.People.Owner()
	if changed {
		out.State = "authorization_changed"
		out.Message = "Current configuration or authorization changed. Send a fresh request; this old version cannot notify or grant access."
	}
	if !changed && r.Action != "request-status" {
		d, a, e := s.Store.ReserveAccessNotice(ctx, p, now)
		if e != nil {
			return control.DashboardSetupStatus{}, errors.New("dashboard access: notice admission unavailable")
		}
		if d.Send {
			outcome := "owner_unreachable"
			// Revalidate the current identity/scope/owner immediately before any DM.
			fresh, current, e := s.accessSource()
			if e != nil || accessFingerprint(fresh) != p.SourceVersion || !accessAuthorized(current, caller, p.Scope) || current.People.Owner() != p.Owner {
				outcome = "not_delivered"
			} else {
				client, _, _ := people.Split(p.Identity)
				ids := current.People.IDs(p.Owner, client)
				if len(ids) > 0 && s.Notify != nil {
					notifyCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
					outcome = s.Notify(notifyCtx, AccessNotice{Owner: p.Owner, OwnerIdentity: people.Join(client, ids[0]), Requester: p.Requester, Identity: p.Identity, Scope: p.Scope, Route: p.Route, Reference: p.Reference, Version: p.Version})
					cancel()
				}
			}
			switch outcome {
			case "delivered", "not_delivered", "owner_unreachable", "delivery_unknown":
			default:
				outcome = "delivery_unknown"
			}
			if e := s.Store.FinishAccessNotice(ctx, a, outcome); e != nil {
				return control.DashboardSetupStatus{}, errors.New("dashboard access: notice outcome unconfirmed; resume status without reposting")
			}
		}
	}
	fresh, current, e := s.accessSource()
	if e != nil {
		return control.DashboardSetupStatus{}, e
	}
	if !accessAuthorized(current, caller, p.Scope) {
		return control.DashboardSetupStatus{}, control.ErrForbidden
	}
	if accessFingerprint(fresh) != p.SourceVersion || current.People.Owner() != p.Owner {
		out.State = "authorization_changed"
		out.Message = "Authorization changed after this intent. It remains recorded, but cannot notify or grant access; submit a fresh request."
	}
	d, e := s.Store.AccessNoticeStatus(ctx, p, now)
	if e != nil {
		return control.DashboardSetupStatus{}, errors.New("dashboard access: notice status unavailable")
	}
	out.Notification = d.State
	out.Attempts = d.Attempts
	out.NotificationOutcome = d.LastOutcome
	if out.State == "pending" && !d.RetryAt.IsZero() {
		out.RetryAt = d.RetryAt.Unix()
	}
	// The latest known failure is private and fixed, never a surface error.
	if out.State == "pending" && d.State == "deferred" {
		out.Message += " Owner notification is deferred; resume at or after retry_at. Status alone sends nothing."
	}
	if d.State == "delivery_unknown" {
		out.Message += " Owner delivery is unconfirmed. It is not automatically repeated after restart or ambiguous failure; an operator must check delivery. The pending request is retained."
	}
	if d.State == "retry_exhausted" {
		out.Message += " Owner notification retry limit reached. Delivery is not confirmed; the pending request is retained."
	}
	return out, nil
}
