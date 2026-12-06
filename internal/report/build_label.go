package report

import "regexp"

// Build labels carry a bounded ASCII branch label and an exact short commit.
// Paths, dotted host names and arbitrary linker-provided text are not labels.
var branchBuildLabel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}-[0-9a-f]{12}$`)

func validBuildLabel(v string) bool {
	return v == "dev" || cliVersion.MatchString(v) || branchBuildLabel.MatchString(v)
}
