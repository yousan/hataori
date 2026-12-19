package agent

import (
	"regexp"
	"sync/atomic"
)

// Keep the report draft's numeric CLI-version allowlist at this earlier
// boundary too: an adapter identity must never expose arbitrary CLI output.
var reportCLIVersion = regexp.MustCompile(`^v?[0-9]{1,3}(?:\.[0-9]{1,3}){1,3}$`)

// ObservedCLIVersion holds only the last successfully read --version value.
// Share its pointer when copying an adapter for the same CLI. The zero value
// and a nil pointer mean unknown; reading it never runs a command.
type ObservedCLIVersion struct{ value atomic.Pointer[string] }

func (v *ObservedCLIVersion) Store(version string) {
	if v == nil {
		return
	}
	version = CLIVersion(version)
	v.value.Store(&version)
}

// CLIVersion is version when it is a plain version number, as a CLI's
// --version reports it, and "" otherwise: what may be shown to a person or
// put in a report.
func CLIVersion(version string) string {
	if !reportCLIVersion.MatchString(version) {
		return ""
	}
	return version
}

func (v *ObservedCLIVersion) Load() string {
	if v != nil {
		if value := v.value.Load(); value != nil {
			return *value
		}
	}
	return ""
}
