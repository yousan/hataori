package agentupdate

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

// These normalized coordinator facts are not provider output or certification
// evidence. No external service is involved in this pure projection.
func TestStatusViewIndependentSelections(t *testing.T) {
	p, a := DefaultPolicy(), AdapterPolicy{Installation: Managed, AutoUpdate: true}
	old, ordinary, confined, working, candidate := ArtifactID{1}, ArtifactID{2}, ArtifactID{3}, ArtifactID{4}, ArtifactID{5}
	s := Status{Selections: Selections{Current: old, Confined: confined, LastWorking: working, LastVerified: confined}}
	check := func() StatusView {
		t.Helper()
		before := s
		v := ProjectStatus(p, a, s)
		if v.Selections != s.Selections || v.Candidate != s.Candidate || s != before {
			t.Fatalf("projection changed identities or input: %+v", v)
		}
		return v
	}
	check()
	s.Current = ordinary
	check()
	s.Confined, s.LastVerified = ArtifactID{6}, ArtifactID{7}
	check()
	s.Candidate, s.Blocked = candidate, ReasonInstall
	v := check()
	if v.Current != ordinary || v.Confined != (ArtifactID{6}) || v.Blocked != ReasonInstall {
		t.Fatalf("failure lost retained selections: %+v", v)
	}
}

func TestStatusViewCandidateNeverVerified(t *testing.T) {
	p, a := DefaultPolicy(), AdapterPolicy{Installation: Managed, AutoUpdate: true}
	for _, current := range []ArtifactID{{}, {1}, {2}} {
		s := Status{Selections: Selections{Current: current}, Candidate: ArtifactID{1}}
		v := ProjectStatus(p, a, s)
		if v.Candidate != s.Candidate || v.Current != current || v.Confined != (ArtifactID{}) || v.LastVerified != (ArtifactID{}) || v.LastWorking != (ArtifactID{}) {
			t.Fatalf("candidate/current became a trusted selection: %+v", v)
		}
	}
}

func TestStatusViewPolicy(t *testing.T) {
	p, a := DefaultPolicy(), AdapterPolicy{Installation: Managed, AutoUpdate: true}
	for _, tt := range []struct {
		name string
		p    Policy
		a    AdapterPolicy
		want Eligibility
	}{
		{"eligible", p, a, EligibilityEligible},
		{"global disabled", Policy{CheckInterval: p.CheckInterval}, a, EligibilityDisabled},
		{"adapter disabled", p, AdapterPolicy{Installation: Managed}, EligibilityDisabled},
		{"external", p, DefaultAdapterPolicy(), EligibilityExternal},
		{"zero policy", Policy{}, a, EligibilityInvalid},
		{"negative interval", Policy{Enabled: true, CheckInterval: -1}, a, EligibilityInvalid},
		{"too short", Policy{Enabled: true, CheckInterval: MinCheckInterval - 1}, a, EligibilityInvalid},
		{"too long", Policy{Enabled: true, CheckInterval: MaxCheckInterval + 1}, a, EligibilityInvalid},
		{"minimum", Policy{Enabled: true, CheckInterval: MinCheckInterval}, a, EligibilityEligible},
		{"maximum", Policy{Enabled: true, CheckInterval: MaxCheckInterval}, a, EligibilityEligible},
		{"missing installation", p, AdapterPolicy{AutoUpdate: true}, EligibilityUnknown},
		{"unknown installation", p, AdapterPolicy{Installation: "https://private.invalid/path", AutoUpdate: true}, EligibilityUnknown},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := Status{Selections: Selections{Current: ArtifactID{1}, Confined: ArtifactID{2}}, Active: true, Attempt: 2}
			v := ProjectStatus(tt.p, tt.a, s)
			if v.Eligibility != tt.want || (v.Eligibility == EligibilityEligible) != tt.p.Automatic(tt.a) || v.Policy != tt.p || v.Selections != s.Selections || !v.Active {
				t.Fatalf("policy projection: %+v", v)
			}
			if tt.want == EligibilityUnknown && v.AdapterPolicy.Installation != InstallationUnknown {
				t.Fatalf("raw installation exposed: %+v", v)
			}
		})
	}
}

func TestStatusViewBoundedReasons(t *testing.T) {
	known := []Reason{ReasonNone, ReasonUnknown, ReasonInvalid, ReasonDisabled, ReasonBusy, ReasonStopped, ReasonCanceled, ReasonTimeout, ReasonDiscovery, ReasonStaging, ReasonInstall, ReasonValidation, ReasonPromotion, ReasonCleanup, ReasonSelection}
	for _, r := range known {
		if got := ProjectStatus(DefaultPolicy(), DefaultAdapterPolicy(), Status{Blocked: r}).Blocked; got != r {
			t.Errorf("reason %q became %q", r, got)
		}
	}
	// Adversarial mutations of normalized facts, not captured service output.
	for _, raw := range []string{"new_future_reason", "https://private.invalid/token", "/private/path", "run secret-command", strings.Repeat("x", 10000)} {
		v := ProjectStatus(DefaultPolicy(), AdapterPolicy{Installation: Installation(raw)}, Status{Blocked: Reason(raw)})
		if v.Blocked != ReasonStatusUnknown || strings.Contains(fmt.Sprint(v), raw) {
			t.Fatal("unbounded status text escaped the projection")
		}
	}
}

func TestStatusViewAttemptAndRetry(t *testing.T) {
	retry := time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("private-provider-text", 3600))
	for _, attempt := range []int{-1, 0, 1, 5, 6, 1000000} {
		s := Status{Active: true, Attempt: attempt, RetryAt: retry, Blocked: ReasonInstall}
		before := s
		v := ProjectStatus(DefaultPolicy(), DefaultAdapterPolicy(), s)
		known := attempt >= 0 && attempt <= 5
		if v.AttemptKnown != known || (known && v.Attempt != attempt) || (!known && v.Attempt != 0) || !v.Active || !v.RetryAt.Equal(retry) || v.RetryAt.Location() != time.UTC || !reflect.DeepEqual(s, before) {
			t.Fatalf("attempt/retry projection: %+v", v)
		}
	}
	if v := ProjectStatus(Policy{}, AdapterPolicy{}, Status{}); !v.RetryAt.IsZero() || v.Active {
		t.Fatalf("zero status invented activity: %+v", v)
	}
}
