package claudecode

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

// The list of checked versions is the version folders of captures: a new
// capture folder without the list, or the list without its captures, fails.
func TestCheckedVersionsAreTheCaptures(t *testing.T) {
	entries, err := os.ReadDir("testdata")
	if err != nil {
		t.Fatal(err)
	}
	var folders []string
	for _, e := range entries {
		if e.IsDir() && agent.CLIVersion(e.Name()) != "" {
			folders = append(folders, e.Name())
		}
	}
	if len(folders) == 0 {
		t.Fatal("no version folders under testdata")
	}
	order := func(v string) (n int) {
		for _, part := range strings.Split(v, ".") {
			i, err := strconv.Atoi(part)
			if err != nil {
				t.Fatal(err)
			}
			n = n*10000 + i
		}
		return n
	}
	if !slices.IsSortedFunc(checkedVersions, func(a, b string) int { return order(a) - order(b) }) {
		t.Errorf("checkedVersions = %v, want the newest last", checkedVersions)
	}
	list := slices.Clone(checkedVersions)
	slices.Sort(list)
	slices.Sort(folders)
	if !slices.Equal(list, folders) {
		t.Fatalf("checkedVersions = %v, version folders under testdata = %v", checkedVersions, folders)
	}
	a := &Adapter{}
	if got := a.NewestChecked(); got != checkedVersions[len(checkedVersions)-1] {
		t.Errorf("NewestChecked() = %q", got)
	}
	for _, v := range folders {
		if !a.CheckedVersion(v) {
			t.Errorf("CheckedVersion(%q) = false", v)
		}
	}
	if a.CheckedVersion("2.1.999") {
		t.Error("CheckedVersion of a version without captures is true")
	}
}

// A start refused at the trust dialog names the CLI version last read, and
// says nothing of a version when none was (#2191).
func TestBlockedAtStartNamesTheCLIVersion(t *testing.T) {
	a := &Adapter{reportVersion: new(agent.ObservedCLIVersion)}
	_, events := replayTrustWith(t, a, "2.1.328", "trust_files_refused", agent.Spec{})
	if len(events) != 1 || events[0].Reason != agent.BlockedAtStart || strings.Contains(events[0].Text, "Claude Code version") {
		t.Fatalf("no version read: events %+v", events)
	}
	a.reportVersion.Store("2.1.328")
	_, events = replayTrustWith(t, a, "2.1.328", "trust_files_refused", agent.Spec{})
	if len(events) != 1 || events[0].Reason != agent.BlockedAtStart || !strings.HasSuffix(events[0].Text, "\nClaude Code version: 2.1.328") {
		t.Fatalf("events %+v; want the version named", events)
	}
}
