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
