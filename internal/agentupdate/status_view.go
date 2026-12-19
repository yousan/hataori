package agentupdate

import "time"

// Eligibility describes automatic-update policy only, not artifact trust or
// availability. In particular, eligible does not certify a candidate.
type Eligibility string

const (
	EligibilityEligible Eligibility = "eligible"
	EligibilityDisabled Eligibility = "disabled"
	EligibilityExternal Eligibility = "external"
	EligibilityUnknown  Eligibility = "unknown"
	EligibilityInvalid  Eligibility = "invalid"

	InstallationUnknown Installation = "unknown"
	ReasonStatusUnknown Reason       = "unknown_status"
)

// StatusView is a provider-neutral projection of supplied policy and trusted
// Coordinator.Status facts. It neither reads storage nor verifies artifacts.
// Zero identities remain absent; Candidate is always untrusted, even if its
// digest equals one of the independently supplied selections.
type StatusView struct {
	Policy        Policy
	AdapterPolicy AdapterPolicy
	Eligibility   Eligibility
	Selections
	Candidate    ArtifactID
	Active       bool
	Attempt      int
	AttemptKnown bool
	RetryAt      time.Time
	Blocked      Reason
}

// ProjectStatus keeps the configured interval (including invalid values)
// visible, but never grants automatic eligibility to invalid policy. Callers
// must supply selections from Coordinator.Status, not discovery metadata.
func ProjectStatus(p Policy, a AdapterPolicy, s Status) StatusView {
	v := StatusView{
		Policy: p, AdapterPolicy: a, Selections: s.Selections,
		Candidate: s.Candidate, Active: s.Active,
		RetryAt: s.RetryAt.UTC(), Blocked: boundedStatusReason(s.Blocked),
		AttemptKnown: s.Attempt >= 0 && s.Attempt <= 5,
	}
	if v.AttemptKnown {
		v.Attempt = s.Attempt
	}
	// Normalize open string types before exposing them to a presentation layer.
	switch a.Installation {
	case Managed, External:
	default:
		v.AdapterPolicy.Installation = InstallationUnknown
	}
	switch {
	case v.AdapterPolicy.Installation == InstallationUnknown:
		v.Eligibility = EligibilityUnknown
	case p.CheckInterval < MinCheckInterval || p.CheckInterval > MaxCheckInterval:
		v.Eligibility = EligibilityInvalid
	case !p.Enabled || !a.AutoUpdate:
		v.Eligibility = EligibilityDisabled
	case a.Installation == External:
		v.Eligibility = EligibilityExternal
	default:
		v.Eligibility = EligibilityEligible
	}
	return v
}

func boundedStatusReason(r Reason) Reason {
	switch r {
	case ReasonNone, ReasonUnknown, ReasonInvalid, ReasonDisabled, ReasonBusy,
		ReasonStopped, ReasonCanceled, ReasonTimeout, ReasonDiscovery,
		ReasonStaging, ReasonInstall, ReasonValidation, ReasonPromotion,
		ReasonCleanup, ReasonSelection:
		return r
	default:
		return ReasonStatusUnknown
	}
}
