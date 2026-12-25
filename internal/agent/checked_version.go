package agent

import "context"

// VersionChecker is an optional Adapter interface: an adapter whose package
// keeps captures of the CLI versions it was checked against. A CLI of
// another version may still work; it may also start in a way this build does
// not read, so that every start fails.
type VersionChecker interface {
	// CLIVersion reads the configured CLI's version now, as CLIVersion
	// (the function) allows it. It runs only the CLI's version command,
	// which reads and changes nothing.
	CLIVersion(ctx context.Context) (string, error)
	// CheckedVersion reports whether this build has captures of the CLI at
	// version.
	CheckedVersion(version string) bool
	// NewestChecked is the newest CLI version this build has captures of.
	NewestChecked() string
}
