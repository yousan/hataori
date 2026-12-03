package report

import (
	"os"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

func hostTimeoutCapture(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/host-timeout.txt")
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(string(b), "\n")
}

func TestHostTimeoutCapture(t *testing.T) {
	reason := hostTimeoutCapture(t)
	want := "resume: runner: session <n>: its host is still running after 10s"
	if got := Scrub(reason); got != want {
		t.Fatalf("lost the diagnostic: %q", got)
	}
	d := Build(Failure{Operation: "resume", Reason: reason}, agent.ReportIdentity{Name: "test-agent"}, testIssueURL)
	if d.Reason != want || !strings.Contains(d.Markdown, "\n"+want+"\n") {
		t.Fatalf("draft: %+v", d)
	}
}

// These variants are generated invariants, not additional real captures.
func TestHostTimeoutVariants(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"start: runner: session 42: its host is still running after 10s", "start: runner: session <n>: its host is still running after 10s"},
		{"resume: runner: session 0: its host is still running after 1m0s", "resume: runner: session <n>: its host is still running after 1m0s"},
		{"resume: runner: session 7: its host is still running after 2h0m0s", "resume: runner: session <n>: its host is still running after 2h0m0s"},
		{"resume: runner: session 7: its host is still running after 500ms", "resume: runner: session <n>: its host is still running after 500ms"},
		{"resume: runner: session 7: its host is still running after 100µs", "resume: runner: session <n>: its host is still running after 100µs"},
		// The sensitive pass turns a fractional duration into a host marker.
		{"resume: runner: session 7: its host is still running after 1.5s", "resume: runner: session <n>: its host is still running after <duration>"},
		{"resume: runner: session 7: its host is still running after 1m30.5s", "resume: runner: session <n>: its host is still running after <duration>"},
		{"  resume: runner: session 7: its host is still running after 10s\n", "resume: runner: session <n>: its host is still running after 10s"},
	} {
		if got := Scrub(tc.in); got != tc.want {
			t.Errorf("%q: got %q want %q", tc.in, got, tc.want)
		}
		assertScrubbed(t, Scrub(tc.in))
	}
}

func TestHostTimeoutRejectsOtherForms(t *testing.T) {
	const base = "resume: runner: session 7: its host is still running after 10s"
	for _, in := range []string{
		base + " and the password is hunter2",
		base + "\nsecond line",
		base + ".",
		"private-prefix " + base,
		"user wrote: " + base,
		`"` + base + `"`,
		"turn: runner: session 7: its host is still running after 10s",
		"input: runner: session 7: its host is still running after 10s",
		"runner: session 7: its host is still running after 10s",
		"resume: runner: session 7 extra words: its host is still running after 10s",
		"resume: runner: session 7: its host is still running after 10s extra",
		"resume: runner: session seven: its host is still running after 10s",
		"resume: runner: session -7: its host is still running after 10s",
		"resume: runner: session : its host is still running after 10s",
		"resume: runner: session 1234567890123: its host is still running after 10s",
		"resume: runner: session 123456789012345678: its host is still running after 10s",
		"resume: runner: session <token>: its host is still running after 10s",
		"resume: runner: session <id>: its host is still running after 10s",
		"resume: runner: session 7: its host is still running after soon",
		"resume: runner: session 7: its host is still running after 10",
		"resume: runner: session 7: its host is still running after 0",
		"resume: runner: session 7: its host is still running after 0s",
		"resume: runner: session 7: its host is still running after -10s",
		"resume: runner: session 7: its host is still running after +10s",
		"resume: runner: session 7: its host is still running after 10x",
		"resume: runner: session 7: its host is still running after 10S",
		"resume: runner: session 7: its host is still running after 1.5.3s",
		"resume: runner: session 7: its host is still running after 1..5s",
		"resume: runner: session 7: its host is still running after .5s",
		"resume: runner: session 7: its host is still running after 5.s",
		"resume: runner: session 7: its host is still running after 10s,20s",
		"resume: runner: session 7: its host is still running after 99999999999999h",
		"resume: runner: session 7: its host is still running after 1h1m1s1ms1us1ns1h",
		"resume: runner: session 7: its host is still running after secret-host.example.com",
		"resume: runner: session 7: its host is still running after user@example.org",
		"resume: runner: session 7: its host is still running after https://private.example/a",
		"resume: runner: session 7: its host is still running after /home/alice/s",
		"resume: runner: session 7: its host is still running after " + strings.Repeat("1", 40) + "s",
		"resume: runner: session 7: its host is still running after 10s password=hunter2",
		"resume: runner: session 7: stopping its earlier agent has not ended after 10s",
		"resume: runner: session 7: its host is still running",
		"resume: runner: session 7: Its host is still running after 10s",
	} {
		got := Scrub(in)
		if !strings.HasPrefix(got, "<redacted>") {
			t.Errorf("%q became readable: %q", in, got)
		}
		assertScrubbed(t, got)
	}
}
