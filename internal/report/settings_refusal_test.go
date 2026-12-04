package report

import (
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

const settingsHidden = `start: runner: the agent "<agent>" cannot start without the repository's settings; it was not started`

func settingsCapture(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/settings-required.txt")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(string(b), "\n")
}

func TestSettingsRefusalCapture(t *testing.T) {
	reason := settingsCapture(t)
	if got := Scrub(reason); got != settingsHidden {
		t.Fatalf("lost fixed diagnostic or inferred identity: %q", got)
	}
	// The name comes from the fixture, never from a generic-core adapter list.
	name := strings.Split(reason, `"`)[1]
	d := Build(Failure{Operation: "start", Reason: reason}, agent.ReportIdentity{Name: name}, testIssueURL)
	assertSettingsDraft(t, d, reason)
	resume := strings.Replace(reason, "start:", "resume:", 1)
	if got := Scrub(resume); got != strings.Replace(settingsHidden, "start:", "resume:", 1) {
		t.Fatalf("resume diagnostic: %q", got)
	}
	assertSettingsDraft(t, Build(Failure{Operation: "resume", Reason: resume}, agent.ReportIdentity{Name: name}, testIssueURL), resume)
}

func assertSettingsDraft(t *testing.T, d Draft, want string) {
	t.Helper()
	u, err := url.Parse(d.URL)
	if err != nil {
		t.Fatal(err)
	}
	if d.Reason != want || !strings.Contains(d.Markdown, "\n"+want+"\n") || u.Query().Get("body") != d.Markdown {
		t.Fatalf("draft or encoded reason mismatch: %+v; want %q", d, want)
	}
}

func TestSettingsRefusalIdentityBoundary(t *testing.T) {
	capture := settingsCapture(t)
	for _, tc := range []struct {
		name, trusted, want string
	}{
		{"test-agent", "test-agent", "test-agent"},
		{"unregistered-secret", "", "<agent>"},
		{"unregistered-secret", "test-agent", "<agent>"},
		{"test-agent", "TEST-AGENT", "<agent>"},
		{"test-agent", "", "<agent>"},
		{"unknown", "", "<agent>"},
		{"<agent>", "test-agent", "<agent>"},
		{"<token>", "test-agent", "<agent>"},
		{"private.example", "test-agent", "<agent>"},
		{"https://private.example/repo", "test-agent", "<agent>"},
		{"/private/settings", "test-agent", "<agent>"},
		{"person@private.example", "test-agent", "<agent>"},
		{"1234567890123456789", "test-agent", "<agent>"},
		{strings.Repeat("a", 24), strings.Repeat("a", 24), "<agent>"},
	} {
		t.Run(tc.name+":"+tc.trusted, func(t *testing.T) {
			reason := strings.Replace(capture, strings.Split(capture, `"`)[1], tc.name, 1)
			if got := Scrub(reason); got != settingsHidden {
				t.Fatalf("context-free output: %q", got)
			}
			d := Build(Failure{Operation: "start", Reason: reason}, agent.ReportIdentity{Name: tc.trusted}, testIssueURL)
			assertSettingsDraft(t, d, strings.Replace(settingsHidden, "<agent>", tc.want, 1))
			assertScrubbed(t, d.Reason)
		})
	}
}

func TestSettingsRefusalRejectsExtraProse(t *testing.T) {
	capture := settingsCapture(t)
	name := strings.Split(capture, `"`)[1]
	for _, reason := range []string{
		"private-prefix " + capture, capture + " private-suffix", capture + "\nprivate-line",
		`"` + capture + `"`, "user wrote: " + capture,
		strings.Replace(capture, name, "quoted private prose", 1),
		strings.Replace(capture, name, `name\" private prose`, 1),
		strings.Replace(capture, name, "name\nprivate-line", 1),
		strings.Replace(capture, name, "name\tprivate-word", 1),
		strings.Replace(capture, name, "<agent>private-marker", 1),
		strings.Replace(capture, name, "<private-marker>", 1),
		strings.Replace(capture, "start:", "turn:", 1),
		strings.Replace(capture, "runner: ", "", 1),
		strings.Replace(capture, "it was not started", "private-tail", 1),
	} {
		if got := Scrub(reason); got != "<redacted>" {
			t.Errorf("accepted partial or malformed form %q: %q", reason, got)
		}
		d := Build(Failure{Operation: "start", Reason: reason}, agent.ReportIdentity{Name: name}, testIssueURL)
		assertSettingsDraft(t, d, "<redacted>")
		if strings.Contains(d.Markdown, "private-") || strings.Contains(d.URL, "private-") {
			t.Fatal("private prose escaped into report")
		}
	}
	// Sensitive syntax must still contribute markers to the unknown fallback.
	if got := Scrub(capture + " https://private.example/secret"); got != "<redacted> <url>" {
		t.Fatalf("sensitive-syntax fallback changed: %q", got)
	}
}
