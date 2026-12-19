// Package dashboardresume gives pure, non-authorizing advice for a retained
// member dashboard request. Callers supply normalized authenticated facts from
// one current observation, including the existing private URL/listener match
// verdict. This package does no URL matching, I/O, grant operation or delivery.
//
// Eventual link issuance MUST revalidate current identity, request, grant, scope
// and route readiness in its authority transaction. Neither advice nor its
// fingerprint is a credential, a readiness lease or permission to issue a link.
package dashboardresume

import (
	"crypto/sha256"
	"encoding/json"
	"time"
	"unicode/utf8"
)

// Binding contains exact non-secret UTF-8 identifiers/fingerprints. Requester and
// Identity are the authenticated member, never a substituted owner. Route and
// Listener identify the chosen plan and observed listener, not a URL or secret.
// Revision is the request revision; Config is the current configuration digest.
type Binding struct {
	Request, Instance, Requester, Identity, Scope string
	Revision, Config, Route, Listener             string
}

func (b Binding) complete() bool {
	for _, value := range []string{b.Request, b.Instance, b.Requester, b.Identity, b.Scope, b.Revision, b.Config, b.Route, b.Listener} {
		if value == "" || !utf8.ValidString(value) {
			return false
		}
	}
	return true
}

// Observation is caller-established freshness, not an authority constructed by
// this reducer. Any changed snapshot must change Generation, including revoke
// and scope removal even if approval is later restored. At is its observation
// time. The caller must supply the latest observation; no local clock can prove
// that a newer authoritative generation does not exist.
type Observation struct {
	Generation uint64
	At         time.Time
}

func (o Observation) same(other Observation) bool {
	return o.Generation == other.Generation && o.At.Equal(other.At)
}

// RequestFacts describes only a current retained request, not a delivered link.
type RequestFacts struct {
	Binding     Binding
	Observation Observation
	Active      bool
	ExpiresAt   time.Time
}

// GrantFacts is an explicit current authenticated grant verdict. A retained
// approval or a previously delivered/used/expired link is not a valid verdict.
// There is deliberately no delivery/link-history input or owner capability.
type GrantFacts struct {
	Binding     Binding
	Observation Observation
	Valid       bool
}

// RouteFacts carries normalized results of existing listener matching (e.g.
// dashboard.Server.CheckPrivateURL) and a separate current private-route
// verification. A matching listener alone cannot prove network privacy.
type RouteFacts struct {
	Binding                           Binding
	Observation                       Observation
	Matched, Serving, VerifiedPrivate bool
}

// Facts must be gathered from current authority, not copied from prior advice.
// ScopePresent and Authenticated refer to Current's exact member and scope in
// Observation. Request/grant/route observations must be that same snapshot.
type Facts struct {
	Current                     Binding
	Observation                 Observation
	Authenticated, ScopePresent bool
	Request                     RequestFacts
	Grant                       GrantFacts
	Route                       RouteFacts
}

type Reason string

const (
	Eligible            Reason = "eligible"
	Unknown             Reason = "unknown"
	Unauthenticated     Reason = "unauthenticated"
	ScopeRemoved        Reason = "scope_removed"
	BindingMismatch     Reason = "binding_mismatch"
	ObservationMismatch Reason = "observation_mismatch"
	RequestInactive     Reason = "request_inactive"
	RequestExpired      Reason = "request_expired"
	GrantInvalid        Reason = "grant_invalid"
	RouteNotReady       Reason = "route_not_ready"
)

// Advice carries only a fixed reason and a digest of the supplied facts; it
// cannot name an owner, mint a link or confer any dashboard/host capability.
// Fingerprint is a change detector, never an authenticity proof.
type Advice struct {
	Eligible    bool
	Reason      Reason
	Fingerprint [sha256.Size]byte
}

// Evaluate uses an explicit clock value for deterministic expiry checks. A
// positive result requires complete, identically bound current facts. Missing
// facts fail closed; a request expires exactly at ExpiresAt.
func Evaluate(f Facts, now time.Time) Advice {
	// JSON time offsets have minute precision. Canonical UTC preserves exact
	// instants even for supplied zones with second-resolution offsets.
	f.Observation.At = f.Observation.At.UTC()
	f.Request.Observation.At = f.Request.Observation.At.UTC()
	f.Grant.Observation.At = f.Grant.Observation.At.UTC()
	f.Route.Observation.At = f.Route.Observation.At.UTC()
	f.Request.ExpiresAt = f.Request.ExpiresAt.UTC()
	encoded, err := json.Marshal(f)
	if err != nil {
		return Advice{Reason: Unknown}
	}
	advice := Advice{Fingerprint: sha256.Sum256(encoded)}
	refuse := func(reason Reason) Advice { advice.Reason = reason; return advice }
	if now.IsZero() || f.Observation.Generation == 0 || f.Observation.At.IsZero() || f.Observation.At.After(now) || !f.Current.complete() {
		return refuse(Unknown)
	}
	if !f.Authenticated {
		return refuse(Unauthenticated)
	}
	if !f.ScopePresent {
		return refuse(ScopeRemoved)
	}
	if f.Request.Binding != f.Current || f.Grant.Binding != f.Current || f.Route.Binding != f.Current {
		return refuse(BindingMismatch)
	}
	if !f.Observation.same(f.Request.Observation) || !f.Observation.same(f.Grant.Observation) || !f.Observation.same(f.Route.Observation) {
		return refuse(ObservationMismatch)
	}
	if !f.Request.Active {
		return refuse(RequestInactive)
	}
	if f.Request.ExpiresAt.IsZero() || !now.Before(f.Request.ExpiresAt) {
		return refuse(RequestExpired)
	}
	if !f.Grant.Valid {
		return refuse(GrantInvalid)
	}
	if !f.Route.Matched || !f.Route.Serving || !f.Route.VerifiedPrivate {
		return refuse(RouteNotReady)
	}
	advice.Eligible, advice.Reason = true, Eligible
	return advice
}

// StillCurrent compares prior positive advice with freshly supplied facts and
// time, refusing expiry, revocation and any observation/generation change.
// Callers must obtain those facts again inside the eventual issuance transaction;
// checking a saved Facts value cannot establish current authority or readiness.
func StillCurrent(prior Advice, current Facts, now time.Time) bool {
	return prior.Eligible && prior.Reason == Eligible && prior == Evaluate(current, now)
}
