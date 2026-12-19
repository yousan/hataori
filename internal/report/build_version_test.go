package report

import (
	"net/url"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/version"
)

func TestBuildVersionInDraft(t *testing.T) {
	beforeVersion, beforeRead := version.Version, version.ReadBuild
	t.Cleanup(func() { version.Version, version.ReadBuild = beforeVersion, beforeRead })
	version.ReadBuild = func() version.Build {
		return version.Build{Commit: strings.Repeat("a", 40), Modified: true}
	}
	for _, label := range []string{
		"dev", "1.2.3", "v1.2.3", "main-3e04feb177d6", "fix-1406-0123456789ab",
		"private-label", "main-3e04feb177d", "main-3e04feb177d67", "main-3E04FEB177D6",
		"feature/private-3e04feb177d6", "private.example-3e04feb177d6", "person@example-3e04feb177d6",
		"main-3e04feb177d6\nprivate", "[private](url)-3e04feb177d6", strings.Repeat("a", 65) + "-3e04feb177d6",
	} {
		version.Version = label
		d := Build(Failure{Reason: "private-reason /private/file"}, agent.ReportIdentity{Version: "1.2.3\nprivate"}, testIssueURL)
		want := "unknown"
		switch label {
		case "dev", "1.2.3", "v1.2.3", "main-3e04feb177d6", "fix-1406-0123456789ab":
			want = label
		}
		if d.Version != "hataori "+want+" (commit "+strings.Repeat("a", 40)+", modified)" {
			t.Errorf("build label %q rendered as %q", label, d.Version)
		}
		u, err := url.Parse(d.URL)
		if err != nil || u.Query().Get("body") != d.Markdown || !strings.Contains(d.Markdown, "- Hataori: "+d.Version+"\n") {
			t.Fatal("build metadata disagrees with draft/URL")
		}
		if strings.Contains(d.Markdown, "private") || !strings.Contains(d.Markdown, "CLI version: unknown\n") {
			t.Fatal("untrusted metadata or reason escaped filtering")
		}
	}
}
