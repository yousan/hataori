package codex

import (
	"os"
	"strings"
	"testing"
)

func TestReportedCLIVersionFromCapture(t *testing.T) {
	data, err := os.ReadFile("testdata/0.163.0/VERSION")
	if err != nil {
		t.Fatal(err)
	}
	line, _, _ := strings.Cut(string(data), "\n")
	// Explicit banner/oversize/unknown-output fault injections into the
	// captured version line, not claims of additional real CLI captures.
	for _, tc := range []struct{ output, want string }{
		{line + "\n", line},
		{line + "\n" + strings.Repeat("banner", 1000), line},
		{strings.Replace(line, "0.163.0", "0.172.0", 1), "codex-cli 0.172.0"},
		{line + strings.Repeat("0", 65), "unrecognized output"},
		{"banner\n" + line, "unrecognized output"},
		{"", "unrecognized output"},
	} {
		if got := reportedCLIVersion([]byte(tc.output)); got != tc.want {
			t.Errorf("reported version %q, want %q", got, tc.want)
		}
	}
}
