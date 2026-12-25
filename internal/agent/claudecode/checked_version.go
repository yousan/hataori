package claudecode

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/yousan/hataori/internal/agent"
)

// checkedVersions are the Claude Code versions this build has captures of,
// the newest last: the version folders under testdata. TestCheckedVersionsAreTheCaptures keeps
// the two the same.
var checkedVersions = []string{
	"2.1.322",
	"2.1.326",
	"2.1.327",
	"2.1.328",
	"2.1.329",
	"2.1.330",
	"2.1.331",
	"2.1.332",
	"2.1.335",
	"2.1.339",
	"2.1.340",
	"2.1.341",
	"2.1.345",
	"2.1.346",
	"2.1.347",
	"2.1.348",
	"2.1.351",
	"2.1.352",
	"2.1.353",
	"2.1.354",
}

var _ agent.VersionChecker = (*Adapter)(nil)

// CheckedVersion reports whether this build has captures of Claude Code at
// version.
func (a *Adapter) CheckedVersion(version string) bool {
	return slices.Contains(checkedVersions, version)
}

// NewestChecked is the newest Claude Code version this build has captures of.
func (a *Adapter) NewestChecked() string { return checkedVersions[len(checkedVersions)-1] }

// CLIVersion reads the configured command's version with --version alone.
func (a *Adapter) CLIVersion(ctx context.Context) (string, error) {
	out, err := a.run(ctx, agent.Spec{}, "--version")
	if err != nil {
		return "", err
	}
	first, _, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	version := agent.CLIVersion(first)
	if version == "" {
		return "", fmt.Errorf("%s: --version printed no version number", Name)
	}
	return version, nil
}
