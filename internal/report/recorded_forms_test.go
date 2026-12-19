package report

import (
	"os"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

// recordedForms is the table of every start/resume failure form recorded on a
// real instance in issue #1350, each read from its capture in testdata/. The
// expected text is what `hataori report` must show instead of <redacted>.
var recordedForms = []struct {
	file, operation, want string
}{
	{"blocked-at-start.txt", "start", "blocked at start"},
	{"cannot-resume.txt", "resume", "cannot resume"},
	{"confined-refusal.txt", "resume", "confined launch refused: requires the verified CLI <redacted>"},
	{"settings-required.txt", "start", `start: runner: the agent "<agent>" cannot start without the repository's settings; it was not started`},
	{"host-timeout.txt", "resume", "resume: runner: session <n>: its host is still running after 10s"},
	{"clone-exit.txt", "start", "start: workspace: git clone <url> failed: signal: terminated"},
}

func TestRecordedFormsStayReadable(t *testing.T) {
	if len(recordedForms) != 6 {
		t.Fatalf("issue #1350 records six forms, the table has %d", len(recordedForms))
	}
	seen := map[string]bool{}
	for _, tc := range recordedForms {
		if seen[tc.file] {
			t.Fatalf("duplicate capture %s", tc.file)
		}
		seen[tc.file] = true
		t.Run(tc.file, func(t *testing.T) {
			b, err := os.ReadFile("testdata/" + tc.file)
			if err != nil {
				t.Fatal(err)
			}
			reason := strings.TrimSuffix(string(b), "\n")
			if reason == "" || strings.Contains(reason, "\n") {
				t.Fatalf("a capture is one reason on one line: %q", reason)
			}
			got := Scrub(reason)
			if got != tc.want || strings.Contains(got, "<redacted> ") || got == "<redacted>" {
				t.Fatalf("Scrub: %q, want %q", got, tc.want)
			}
			assertScrubbed(t, got)
			d := Build(Failure{Operation: tc.operation, Reason: reason}, agent.ReportIdentity{Name: "test-agent"}, testIssueURL)
			if d.Reason != tc.want || !strings.Contains(d.Markdown, "\n"+tc.want+"\n") {
				t.Fatalf("draft reason %q, want %q", d.Reason, tc.want)
			}
		})
	}
}
