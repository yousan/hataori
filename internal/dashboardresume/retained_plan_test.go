package dashboardresume

import (
	"encoding/json"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/dashboardplan"
	"github.com/yousan/hataori/internal/instance"
)

// These are local configuration and normalized authority fixtures, not captured
// service output. The owner deliberately differs from the requesting member.
const retainedPlanConfig = `{"owner":"owner-only","trigger":"!go","idle":"30m","scopes":[{"key":"scope","client":"chat","enabled":true,"model":"m","effort":"high","posters":["hook"]}]}`

type retainedPlanFixture struct {
	t       *testing.T
	dir     string
	repo    *dashboardplan.Repository
	request dashboardplan.Request
	facts   Facts
	now     time.Time
}

func newRetainedPlanFixture(t *testing.T) *retainedPlanFixture {
	t.Helper()
	f := &retainedPlanFixture{t: t, dir: t.TempDir(), now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	if err := os.Chmod(f.dir, 0700); err != nil {
		t.Fatal(err)
	}
	binding := dashboardplan.Binding{Instance: strings.Repeat("1", 64), Scope: strings.Repeat("2", 64), Requester: strings.Repeat("3", 64)}
	plan, err := instance.PlanRemoteDashboard([]byte(retainedPlanConfig), instance.RemoteDashboardChoice{
		Route: instance.RemoteRouteHTTPS, Device: instance.RemoteDevicePhone, URL: "https://dashboard.example",
	})
	if err != nil {
		t.Fatal(err)
	}
	f.repo, err = dashboardplan.Create(f.dir, binding.Instance)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := f.repo.Close(); err != nil {
			t.Error(err)
		}
	})
	f.request, err = f.repo.Save(binding, strings.Repeat("a", 32), 0, []byte(retainedPlanConfig), plan, f.now.Add(time.Minute), f.now)
	if err != nil {
		t.Fatal(err)
	}
	f.reopen()
	current := Binding{
		Request: f.request.ID, Instance: binding.Instance, Requester: binding.Requester,
		Identity: "authenticated-member", Scope: binding.Scope, Revision: strconv.FormatUint(f.request.Revision, 10),
		Config: plan.BaseVersion, Route: plan.Version, Listener: "observed-private-listener",
	}
	observation := Observation{Generation: 1, At: f.now}
	// No authority is derived from the stored plan, its status or its URL.
	f.facts = Facts{
		Current: current, Observation: observation, Authenticated: true, ScopePresent: true,
		Grant: GrantFacts{Binding: current, Observation: observation, Valid: true},
		Route: RouteFacts{Binding: current, Observation: observation, Matched: true, Serving: true, VerifiedPrivate: true},
	}
	return f
}

func (f *retainedPlanFixture) reopen() {
	f.t.Helper()
	if err := f.repo.Close(); err != nil {
		f.t.Fatal(err)
	}
	repo, err := dashboardplan.Open(f.dir, f.request.Binding.Instance)
	if err != nil {
		f.t.Fatal(err)
	}
	f.repo = repo
}

// composeRetainedPlan is test-only boundary wiring, not an issuance operation.
// The current authenticated binding and grant/route observations are supplied
// independently. A failed exact load must not leave a previous request usable.
func composeRetainedPlan(repo *dashboardplan.Repository, facts Facts, data []byte, now time.Time) (Facts, error) {
	facts.Request = RequestFacts{}
	b := facts.Current
	revision, err := strconv.ParseUint(b.Revision, 10, 64)
	if err != nil {
		return facts, err
	}
	request, err := repo.Load(dashboardplan.Binding{Instance: b.Instance, Scope: b.Scope, Requester: b.Requester}, b.Request, revision, data, now)
	if err != nil {
		return facts, err
	}
	facts.Request = RequestFacts{
		Binding: Binding{
			Request: request.ID, Instance: request.Binding.Instance, Requester: request.Binding.Requester,
			Identity: b.Identity, Scope: request.Binding.Scope, Revision: strconv.FormatUint(request.Revision, 10),
			Config: request.Plan.BaseVersion, Route: request.Plan.Version, Listener: b.Listener,
		},
		Observation: facts.Observation, Active: request.State == dashboardplan.Unverified,
		ExpiresAt: time.UnixMilli(request.ExpiresMS),
	}
	return facts, nil
}

func (f *retainedPlanFixture) compose() Facts {
	f.t.Helper()
	facts, err := composeRetainedPlan(f.repo, f.facts, []byte(retainedPlanConfig), f.now)
	if err != nil {
		f.t.Fatal(err)
	}
	return facts
}

func requireRetainedEligible(t *testing.T, facts Facts, now time.Time) Advice {
	t.Helper()
	advice := Evaluate(facts, now)
	if !advice.Eligible || advice.Reason != Eligible || !StillCurrent(advice, facts, now) {
		t.Fatalf("exact reopened request with current authority refused: %+v", advice)
	}
	return advice
}

func TestRetainedPlanRequiresIndependentMemberAuthority(t *testing.T) {
	f := newRetainedPlanFixture(t)
	facts := f.compose()
	advice := requireRetainedEligible(t, facts, f.now)
	if facts.Current.Identity != "authenticated-member" || facts.Request.Binding.Requester != f.request.Binding.Requester {
		t.Fatal("composition substituted an owner for the authenticated member")
	}
	encoded, err := json.Marshal(advice)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{f.request.Plan.Choice.URL, "https://", "owner-only", "authenticated-member", f.request.ID} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatal("advice exposed a URL or raw identity instead of non-authorizing advice")
		}
	}
	for _, tc := range []struct {
		name   string
		change func(*Facts)
		reason Reason
	}{
		{"unauthenticated", func(f *Facts) { f.Authenticated = false }, Unauthenticated},
		{"scope_removed", func(f *Facts) { f.ScopePresent = false }, ScopeRemoved},
		{"grant_not_supplied", func(f *Facts) { f.Grant.Valid = false }, GrantInvalid},
		{"owner_grant_identity", func(f *Facts) { f.Grant.Binding.Identity = "owner-only" }, BindingMismatch},
		{"other_member_grant", func(f *Facts) { f.Grant.Binding.Requester = strings.Repeat("4", 64) }, BindingMismatch},
		{"private_route_not_verified", func(f *Facts) { f.Route.VerifiedPrivate = false }, RouteNotReady},
		{"listener_not_matched", func(f *Facts) { f.Route.Matched = false }, RouteNotReady},
		{"listener_not_serving", func(f *Facts) { f.Route.Serving = false }, RouteNotReady},
	} {
		t.Run(tc.name, func(t *testing.T) {
			external := f.facts
			tc.change(&external)
			got, err := composeRetainedPlan(f.repo, external, []byte(retainedPlanConfig), f.now)
			if err != nil {
				t.Fatal(err)
			}
			requireRefused(t, got, f.now, tc.reason)
			if StillCurrent(advice, got, f.now) {
				t.Fatal("stored intent substituted for current authority")
			}
		})
	}
	status, err := f.repo.Status(f.request.Binding, f.request.ID, f.now)
	if err != nil || status.State != dashboardplan.Unverified {
		t.Fatal(status, err)
	}
	// Status recovers metadata only: even explicit grant/route facts cannot
	// replace an exact Load; conversely Load alone grants no authority.
	requireRefused(t, f.facts, f.now, BindingMismatch)
	intentOnly := Facts{Current: facts.Current, Observation: facts.Observation, Request: facts.Request}
	requireRefused(t, intentOnly, f.now, Unauthenticated)
}

func TestRetainedPlanRepositoryBindingAndFreshness(t *testing.T) {
	for _, field := range []string{"requester", "instance", "scope", "request", "revision", "config"} {
		t.Run(field, func(t *testing.T) {
			f := newRetainedPlanFixture(t)
			priorFacts := f.compose()
			prior := requireRetainedEligible(t, priorFacts, f.now)
			current := priorFacts
			data := []byte(retainedPlanConfig)
			want := dashboardplan.ErrBinding
			switch field {
			case "requester":
				current.Current.Requester = strings.Repeat("4", 64)
			case "instance":
				current.Current.Instance = strings.Repeat("4", 64)
			case "scope":
				current.Current.Scope = strings.Repeat("4", 64)
			case "request":
				current.Current.Request = strings.Repeat("b", 32)
			case "revision":
				current.Current.Revision = "2"
				want = dashboardplan.ErrConflict
			case "config":
				data = append(data, '\n')
				plan, err := instance.PlanRemoteDashboard(data, f.request.Plan.Choice)
				if err != nil {
					t.Fatal(err)
				}
				current.Current.Config = plan.BaseVersion
				want = dashboardplan.ErrConflict
			}
			// All independent authority agrees with the caller, so the repository
			// must itself enforce the retained request's binding and freshness.
			current.Grant.Binding, current.Route.Binding = current.Current, current.Current
			got, err := composeRetainedPlan(f.repo, current, data, f.now)
			if !errors.Is(err, want) {
				t.Fatalf("exact repository load accepted %s mismatch: %v, want %v", field, err, want)
			}
			requireRefused(t, got, f.now, BindingMismatch)
			if StillCurrent(prior, got, f.now) {
				t.Fatal("failed reload retained earlier eligible advice")
			}
		})
	}
}

func TestRetainedPlanCancelAndExpiryAfterReopen(t *testing.T) {
	for _, state := range []string{dashboardplan.Cancelled, dashboardplan.Expired} {
		t.Run(state, func(t *testing.T) {
			f := newRetainedPlanFixture(t)
			facts := f.compose()
			prior := requireRetainedEligible(t, facts, f.now)
			if state == dashboardplan.Cancelled {
				if _, err := f.repo.Cancel(f.request.Binding, f.request.ID, f.request.Revision, f.now); err != nil {
					t.Fatal(err)
				}
			} else {
				f.now = time.UnixMilli(f.request.ExpiresMS)
				requireRefused(t, facts, f.now, RequestExpired)
				if StillCurrent(prior, facts, f.now) {
					t.Fatal("advice survived the exact expiry boundary")
				}
			}
			status, err := f.repo.Status(f.request.Binding, f.request.ID, f.now)
			if err != nil || status.State != state {
				t.Fatal(status, err)
			}
			f.reopen()
			f.facts.Current.Revision = strconv.FormatUint(status.Revision, 10)
			f.facts.Observation = Observation{Generation: 2, At: f.now}
			f.facts.Grant.Binding, f.facts.Route.Binding = f.facts.Current, f.facts.Current
			f.facts.Grant.Observation, f.facts.Route.Observation = f.facts.Observation, f.facts.Observation
			got := f.compose()
			requireRefused(t, got, f.now, RequestInactive)
			if StillCurrent(prior, got, f.now) {
				t.Fatal("terminal request retained earlier advice after reopen")
			}
		})
	}
}

func TestRetainedPlanRevokeAndReapproveRejectsOldObservation(t *testing.T) {
	f := newRetainedPlanFixture(t)
	initial := f.compose()
	prior := requireRetainedEligible(t, initial, f.now)
	// Multiple authoritative changes can share a clock instant. Generation,
	// not a timestamp alone, distinguishes revoke and subsequent reapproval.
	f.facts.Observation.Generation++
	f.facts.Grant.Observation, f.facts.Route.Observation = f.facts.Observation, f.facts.Observation
	f.facts.Grant.Valid = false
	f.reopen()
	revoked := f.compose()
	requireRefused(t, revoked, f.now, GrantInvalid)
	if StillCurrent(prior, revoked, f.now) {
		t.Fatal("revoke retained earlier advice")
	}
	f.facts.Observation.Generation++
	f.facts.Grant.Observation, f.facts.Route.Observation = f.facts.Observation, f.facts.Observation
	f.facts.Grant.Valid = true
	fresh := f.compose()
	requireRetainedEligible(t, fresh, f.now)
	if StillCurrent(prior, fresh, f.now) {
		t.Fatal("reapproval revived earlier advice")
	}
	for _, source := range []string{"request", "grant", "route"} {
		t.Run(source, func(t *testing.T) {
			stale := fresh
			switch source {
			case "request":
				stale.Request = initial.Request
			case "grant":
				stale.Grant = initial.Grant
			case "route":
				stale.Route = initial.Route
			}
			requireRefused(t, stale, f.now, ObservationMismatch)
			if StillCurrent(prior, stale, f.now) {
				t.Fatal("an old independently observed fact survived reapproval")
			}
		})
	}
}
