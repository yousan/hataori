package agent

import "fmt"

// UnverifiedVersionError refuses a confined launch whose installed CLI differs
// from the version verified by its adapter. It is not a login failure.
type UnverifiedVersionError struct {
	Agent     string
	Installed string
	Verified  string
}

func (e *UnverifiedVersionError) Error() string {
	return fmt.Sprintf("%s: confined launch refused: installed CLI %q; requires the verified CLI %s", e.Agent, e.Installed, e.Verified)
}

// VersionVerifiedError reports a later launch prerequisite's failure after the
// adapter verified its CLI version. This ends a version outage even when, for
// example, authentication still prevents the launch. It grants no launch.
type VersionVerifiedError struct{ Err error }

func (e *VersionVerifiedError) Error() string { return e.Err.Error() }
func (e *VersionVerifiedError) Unwrap() error { return e.Err }

// LoginError refuses a launch because the agent's stored login cannot be
// used, and renewing it failed. The runner records it as the login's outage,
// the same one a turn that fails with reason Login opens.
type LoginError struct {
	Agent string
	Err   error
}

func (e *LoginError) Error() string {
	return fmt.Sprintf("%s: the stored login cannot be used: %v", e.Agent, e.Err)
}
func (e *LoginError) Unwrap() error { return e.Err }
