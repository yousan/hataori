package dashboardresume

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// All fixtures are normalized domain facts, never fabricated service payloads.
type fakeClock struct{ now time.Time }

func (c *fakeClock) advance(d time.Duration) { c.now = c.now.Add(d) }
func resumeFixture() (Facts, *fakeClock) {
	clock := &fakeClock{now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
	binding := Binding{Request: "request", Instance: "instance", Requester: "member", Identity: "distinct-identity", Scope: "scope", Revision: "revision", Config: "config-digest", Route: "route-digest", Listener: "listener-digest"}
	observation := Observation{Generation: 1, At: clock.now}
	return Facts{
		Current: binding, Observation: observation, Authenticated: true, ScopePresent: true,
		Request: RequestFacts{Binding: binding, Observation: observation, Active: true, ExpiresAt: clock.now.Add(time.Minute)},
		Grant:   GrantFacts{Binding: binding, Observation: observation, Valid: true},
		Route:   RouteFacts{Binding: binding, Observation: observation, Matched: true, Serving: true, VerifiedPrivate: true},
	}, clock
}
func nextObservation(f *Facts, clock *fakeClock) {
	clock.advance(time.Second)
	f.Observation = Observation{Generation: f.Observation.Generation + 1, At: clock.now}
	f.Request.Observation, f.Grant.Observation, f.Route.Observation = f.Observation, f.Observation, f.Observation
}
func requireRefused(t *testing.T, f Facts, now time.Time, reason Reason) {
	t.Helper()
	advice := Evaluate(f, now)
	if advice.Eligible || advice.Reason != reason {
		t.Fatalf("advice=%+v, want refusal %q", advice, reason)
	}
	if StillCurrent(advice, f, now) {
		t.Fatal("negative advice is reusable")
	}
}
func TestResumeRequiresCompleteCurrentFacts(t *testing.T) {
	f, clock := resumeFixture()
	if advice := Evaluate(f, clock.now); !advice.Eligible || advice.Reason != Eligible || !StillCurrent(advice, f, clock.now) {
		t.Fatal(advice)
	}
	cases := []struct {
		name   string
		change func(*Facts)
		reason Reason
	}{
		{"unauthenticated", func(f *Facts) { f.Authenticated = false }, Unauthenticated},
		{"scope removed", func(f *Facts) { f.ScopePresent = false }, ScopeRemoved},
		{"inactive request", func(f *Facts) { f.Request.Active = false }, RequestInactive},
		{"revoked grant", func(f *Facts) { f.Grant.Valid = false }, GrantInvalid},
		{"missing grant", func(f *Facts) { f.Grant = GrantFacts{} }, BindingMismatch},
		{"missing request", func(f *Facts) { f.Request = RequestFacts{} }, BindingMismatch},
		{"missing route", func(f *Facts) { f.Route = RouteFacts{} }, BindingMismatch},
		{"listener mismatch", func(f *Facts) { f.Route.Matched = false }, RouteNotReady},
		{"stopped listener", func(f *Facts) { f.Route.Serving = false }, RouteNotReady},
		{"unverified private route", func(f *Facts) { f.Route.VerifiedPrivate = false }, RouteNotReady},
		{"unknown generation", func(f *Facts) { f.Observation.Generation = 0 }, Unknown},
		{"unknown observation time", func(f *Facts) { f.Observation.At = time.Time{} }, Unknown},
		{"future observation", func(f *Facts) { f.Observation.At = clock.now.Add(time.Nanosecond) }, Unknown},
	}
	prior := Evaluate(f, clock.now)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			changed := f
			tc.change(&changed)
			requireRefused(t, changed, clock.now, tc.reason)
			if StillCurrent(prior, changed, clock.now) {
				t.Fatal("stale positive advice survived changed facts")
			}
		})
	}
	requireRefused(t, Facts{}, clock.now, Unknown)
	requireRefused(t, f, time.Time{}, Unknown)
}

func TestResumeEveryBindingFieldMustMatch(t *testing.T) {
	fields := []string{"Request", "Instance", "Requester", "Identity", "Scope", "Revision", "Config", "Route", "Listener"}
	for _, source := range []string{"current", "request", "grant", "route"} {
		for _, field := range fields {
			for _, value := range []string{"", "different"} {
				t.Run(source+"/"+field+"/"+value, func(t *testing.T) {
					f, clock := resumeFixture()
					prior := Evaluate(f, clock.now)
					binding := &f.Current
					switch source {
					case "request":
						binding = &f.Request.Binding
					case "grant":
						binding = &f.Grant.Binding
					case "route":
						binding = &f.Route.Binding
					}
					reflect.ValueOf(binding).Elem().FieldByName(field).SetString(value)
					reason := BindingMismatch
					if source == "current" && value == "" {
						reason = Unknown
					}
					requireRefused(t, f, clock.now, reason)
					if StillCurrent(prior, f, clock.now) {
						t.Fatal("mismatched fact reused prior advice")
					}
				})
			}
		}
	}
}

func TestResumeIndependentStaleObservationsRefuse(t *testing.T) {
	for _, source := range []string{"request", "grant", "route"} {
		for _, change := range []string{"generation", "time", "missing"} {
			t.Run(source+"/"+change, func(t *testing.T) {
				f, clock := resumeFixture()
				prior := Evaluate(f, clock.now)
				observation := &f.Request.Observation
				switch source {
				case "grant":
					observation = &f.Grant.Observation
				case "route":
					observation = &f.Route.Observation
				}
				switch change {
				case "generation":
					observation.Generation++
				case "time":
					observation.At = observation.At.Add(-time.Nanosecond)
				case "missing":
					*observation = Observation{}
				}
				requireRefused(t, f, clock.now, ObservationMismatch)
				if StillCurrent(prior, f, clock.now) {
					t.Fatal("stale observation reused advice")
				}
			})
		}
	}
}

func TestResumeClockExpiryBoundary(t *testing.T) {
	f, clock := resumeFixture()
	prior := Evaluate(f, clock.now)
	clock.advance(time.Minute - time.Nanosecond)
	if !StillCurrent(prior, f, clock.now) {
		t.Fatal("request expired early")
	}
	clock.advance(time.Nanosecond)
	requireRefused(t, f, clock.now, RequestExpired)
	if StillCurrent(prior, f, clock.now) {
		t.Fatal("advice survived expiry boundary")
	}
	clock.advance(time.Hour)
	requireRefused(t, f, clock.now, RequestExpired)
	f.Request.ExpiresAt = time.Time{}
	requireRefused(t, f, clock.now, RequestExpired)
}

func TestResumeRevokeBetweenObservationsCannotReviveOldAdvice(t *testing.T) {
	f, clock := resumeFixture()
	prior := Evaluate(f, clock.now)
	nextObservation(&f, clock)
	f.Grant.Valid = false
	// Retained verified routing, active request and previous positive advice do
	// not substitute for a current grant, even after successful prior delivery.
	requireRefused(t, f, clock.now, GrantInvalid)
	if StillCurrent(prior, f, clock.now) {
		t.Fatal("revocation retained old advice")
	}
	nextObservation(&f, clock)
	f.Grant.Valid = true
	if !Evaluate(f, clock.now).Eligible {
		t.Fatal("new current approval refused")
	}
	if StillCurrent(prior, f, clock.now) {
		t.Fatal("reapproval revived old observation")
	}
	fresh := Evaluate(f, clock.now)
	nextObservation(&f, clock)
	f.ScopePresent = false
	requireRefused(t, f, clock.now, ScopeRemoved)
	if StillCurrent(fresh, f, clock.now) {
		t.Fatal("scope removal retained advice")
	}
}

func TestResumeAnyNewObservationInvalidatesPriorAdvice(t *testing.T) {
	for _, change := range []string{"generation-only", "time-only", "both"} {
		t.Run(change, func(t *testing.T) {
			f, clock := resumeFixture()
			prior := Evaluate(f, clock.now)
			switch change {
			case "generation-only":
				f.Observation.Generation++
			case "time-only":
				clock.advance(time.Second)
				f.Observation.At = clock.now
			case "both":
				nextObservation(&f, clock)
			}
			f.Request.Observation, f.Grant.Observation, f.Route.Observation = f.Observation, f.Observation, f.Observation
			if !Evaluate(f, clock.now).Eligible {
				t.Fatal("current snapshot refused")
			}
			if StillCurrent(prior, f, clock.now) {
				t.Fatal("changed observation reused advice")
			}
		})
	}
}

func TestResumeChangedExactBindingRequiresNewAdvice(t *testing.T) {
	for _, field := range []string{"Request", "Instance", "Requester", "Identity", "Scope", "Revision", "Config", "Route", "Listener"} {
		t.Run(field, func(t *testing.T) {
			f, clock := resumeFixture()
			prior := Evaluate(f, clock.now)
			reflect.ValueOf(&f.Current).Elem().FieldByName(field).SetString("new-current-fingerprint")
			f.Request.Binding, f.Grant.Binding, f.Route.Binding = f.Current, f.Current, f.Current
			if !Evaluate(f, clock.now).Eligible {
				t.Fatal("new complete binding refused")
			}
			if StillCurrent(prior, f, clock.now) {
				t.Fatal("changed binding reused prior advice")
			}
		})
	}
}

func TestResumeAdviceContainsNoRawFactsOrCapability(t *testing.T) {
	f, clock := resumeFixture()
	for i := 0; i < reflect.TypeOf(f.Current).NumField(); i++ {
		reflect.ValueOf(&f.Current).Elem().Field(i).SetString("sensitive-opaque-fingerprint")
	}
	f.Request.Binding, f.Grant.Binding, f.Route.Binding = f.Current, f.Current, f.Current
	advice := Evaluate(f, clock.now)
	encoded, err := json.Marshal(advice)
	if err != nil || !advice.Eligible {
		t.Fatal(advice, err)
	}
	if strings.Contains(string(encoded), "sensitive") || strings.Contains(string(encoded), "http") {
		t.Fatal("advice leaked supplied identifiers")
	}
	// An altered public advice value is not accepted even for unchanged facts.
	altered := advice
	altered.Fingerprint[0] ^= 1
	if StillCurrent(altered, f, clock.now) {
		t.Fatal("changed advice accepted")
	}
	altered = advice
	altered.Eligible = false
	if StillCurrent(altered, f, clock.now) {
		t.Fatal("ineligible advice accepted")
	}
	altered = advice
	altered.Reason = Unknown
	if StillCurrent(altered, f, clock.now) {
		t.Fatal("unknown advice accepted")
	}
}

func TestResumeInvalidTimeFactsFailWithoutRawDiagnostic(t *testing.T) {
	f, clock := resumeFixture()
	f.Request.ExpiresAt = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	requireRefused(t, f, clock.now, Unknown)
}

func TestResumeInvalidUTF8BindingsCannotAliasAdvice(t *testing.T) {
	for _, field := range []string{"Request", "Instance", "Requester", "Identity", "Scope", "Revision", "Config", "Route", "Listener"} {
		t.Run(field, func(t *testing.T) {
			// JSON replaces both invalid byte sequences with U+FFFD. Refusing them
			// keeps the digest from aliasing two distinct supplied identifiers.
			for _, value := range []string{string([]byte{0xff}), string([]byte{0xfe})} {
				f, clock := resumeFixture()
				reflect.ValueOf(&f.Current).Elem().FieldByName(field).SetString(value)
				f.Request.Binding, f.Grant.Binding, f.Route.Binding = f.Current, f.Current, f.Current
				requireRefused(t, f, clock.now, Unknown)
			}
		})
	}
}

func TestResumeFingerprintPreservesExactTimeInstants(t *testing.T) {
	for _, field := range []string{"observation", "expiry"} {
		t.Run(field, func(t *testing.T) {
			f, clock := resumeFixture()
			set := func(offset int) {
				minute := 4
				if field == "expiry" {
					minute = 5
				}
				at := time.Date(2026, 1, 2, 3, minute, 4, 0, time.FixedZone("normalized-test-zone", offset))
				if field == "expiry" {
					f.Request.ExpiresAt = at
				} else {
					f.Observation.At = at
					f.Request.Observation, f.Grant.Observation, f.Route.Observation = f.Observation, f.Observation, f.Observation
				}
			}
			set(1)
			prior := Evaluate(f, clock.now)
			if !prior.Eligible {
				t.Fatal(prior)
			}
			set(2)
			if !Evaluate(f, clock.now).Eligible {
				t.Fatal("changed current facts refused")
			}
			if StillCurrent(prior, f, clock.now) {
				t.Fatal("distinct instants aliased in advice")
			}
		})
	}
	// An equivalent representation of the same instant is the same fact.
	f, clock := resumeFixture()
	prior := Evaluate(f, clock.now)
	zone := time.FixedZone("equivalent-zone", 1)
	f.Observation.At = f.Observation.At.In(zone)
	f.Request.Observation, f.Grant.Observation, f.Route.Observation = f.Observation, f.Observation, f.Observation
	f.Request.ExpiresAt = f.Request.ExpiresAt.In(zone)
	if !StillCurrent(prior, f, clock.now) {
		t.Fatal("same instants changed fingerprint")
	}
}
