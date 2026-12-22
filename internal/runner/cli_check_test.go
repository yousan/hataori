package runner

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

// reportsVersion is an adapter whose CLI was last read at a version.
type reportsVersion struct {
	agent.Adapter
	version string
}

func (a reportsVersion) ReportIdentity() agent.ReportIdentity {
	return agent.ReportIdentity{Name: "fake", Version: a.version}
}

// A start that fails as blocked at start, because it never reported its
// start, names the CLI version that was running (#2191).
func TestBlockedAtStartNamesTheCLIVersion(t *testing.T) {
	f := newFixture(t, options{instructions: "never-start", startTimeout: time.Second,
		wrap: func(a agent.Adapter) agent.Adapter { return reportsVersion{a, "2.1.999"} }})
	f.start("reply never")
	waitFor(t, "the failed start", 15*time.Second, func() bool {
		for _, d := range f.eventData("state") {
			if d["to"] == "failed" {
				return true
			}
		}
		return false
	})
	for _, d := range f.eventData("state") {
		if d["to"] == "failed" {
			detail := fmt.Sprint(d["detail"])
			if d["reason"] != string(agent.BlockedAtStart) || !strings.HasPrefix(detail, "CLI version: 2.1.999\n") || !strings.Contains(detail, "never reporting the start") {
				t.Fatalf("failed state event %v", d)
			}
		}
	}
}
