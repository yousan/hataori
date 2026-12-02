package codex

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	reportdraft "github.com/yousan/hataori/internal/report"
)

func TestReportVersionObservationFromCapture(t *testing.T) {
	data, err := os.ReadFile("testdata/0.163.0/VERSION")
	if err != nil {
		t.Fatal(err)
	}
	line, _, _ := strings.Cut(string(data), "\n")
	data = []byte(line + "\n")
	// All altered outputs below are fault injections, not additional captures.
	dir := t.TempDir()
	output, status, calls := filepath.Join(dir, "output"), filepath.Join(dir, "status"), filepath.Join(dir, "calls")
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }
	script := filepath.Join(dir, "version-fixture")
	body := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + quote(calls) + "\n/bin/cat " + quote(output) + "\nexit \"$(/bin/cat " + quote(status) + ")\"\n"
	if err := os.WriteFile(script, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	a := raw.(*Adapter)
	a.command = script
	a.environ = func() []string { return nil }
	// Constructor initialization is a separately coordinated integration hunk.
	a.reportVersion = new(agent.ObservedCLIVersion)
	if got := a.ReportIdentity(); got.Name != Name || got.Version != "" {
		t.Fatal("unread version is known")
	}
	if _, err := os.Stat(calls); !os.IsNotExist(err) {
		t.Fatal("reading identity ran a command")
	}
	run := func(out []byte, code string, args ...string) {
		t.Helper()
		if err := os.WriteFile(output, out, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(status, []byte(code), 0600); err != nil {
			t.Fatal(err)
		}
		got, stderr, err := a.run(context.Background(), agent.Spec{}, args...)
		if len(stderr) != 0 {
			t.Fatalf("stderr changed: %q", stderr)
		}
		if !bytes.Equal(got, out) || (err != nil) != (code != "0") {
			t.Fatalf("observer changed output/error: %q, %v", got, err)
		}
	}
	run(data, "0", "--version")
	if got := a.reportVersion.Load(); got != "0.163.0" {
		t.Fatalf("observed version = %q; want 0.163.0", got)
	}
	if got := a.ReportIdentity(); got.Name != Name || got.Version != a.reportVersion.Load() {
		t.Errorf("report identity lost observed version: %+v", got)
	}
	draft := reportdraft.Build(reportdraft.Failure{}, a.ReportIdentity(), nil)
	if !strings.Contains(draft.Markdown, "CLI version: 0.163.0\n") {
		t.Fatal("captured version missing from draft")
	}
	local := a.ForWorker().(*Adapter)
	if got := local.reportVersion.Load(); got != "0.163.0" {
		t.Fatalf("same-CLI copy lost version: %q", got)
	}
	// Failure and non-version command results cannot replace known information.
	for _, args := range [][]string{{"login", "status"}, {"--version", "extra"}, {}} {
		run([]byte("private-output"), "0", args...)
		if a.reportVersion.Load() != "0.163.0" {
			t.Fatal("non-version command changed observation")
		}
	}
	run([]byte("private-failure"), "1", "--version")
	if a.reportVersion.Load() != "0.163.0" {
		t.Fatal("failed command changed observation")
	}
	run(bytes.Replace(data, []byte("0.163.0"), []byte("9.8.7"), 1), "0", "--version")
	if a.reportVersion.Load() != "9.8.7" || local.reportVersion.Load() != "9.8.7" {
		t.Fatal("last read did not replace previous observation")
	}
	for _, invalid := range [][]byte{[]byte("private-output\n"), []byte("/private/cli\n"), []byte("https://private.example\n"), []byte("1.2.3\nprivate-line"), nil} {
		run(invalid, "0", "--version")
		if got := a.ReportIdentity().Version; got != "" {
			t.Fatalf("invalid output retained version %q", got)
		}
		if draft := reportdraft.Build(reportdraft.Failure{}, a.ReportIdentity(), nil); !strings.Contains(draft.Markdown, "CLI version: unknown\n") {
			t.Fatal("invalid output entered draft")
		}
	}
	other, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if other.(*Adapter).reportVersion.Load() != "" {
		t.Fatal("separate adapter inherited another CLI's version")
	}
}
