package codex

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

func TestObservedVersionDoesNotAuthorizeConfinedLaunch(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("confined launch is Linux-only")
	}
	data, err := os.ReadFile("testdata/0.163.0/VERSION")
	if err != nil {
		t.Fatal(err)
	}
	line, _, _ := strings.Cut(string(data), "\n")
	// Synthetic version mismatch applied to the existing capture. Neither
	// bubblewrap nor a provider is executed; refusal precedes any auth check.
	line = strings.Replace(line, "0.163.0", "9.8.7", 1)
	dir := t.TempDir()
	cli := filepath.Join(dir, "cli-fixture")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\nprintf '%s\\n' '"+line+"'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bwrap"), []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	raw, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	a := raw.(*Adapter)
	a.command = cli
	a.environ = func() []string { return nil }
	// Constructor integration remains a separately coordinated hunk.
	a.reportVersion = new(agent.ObservedCLIVersion)
	launch, err := a.Launch(agent.Spec{Dir: t.TempDir(), StateDir: t.TempDir(), Model: confinedModel, Confine: &agent.Confinement{}})
	var refusal *agent.UnverifiedVersionError
	if !errors.As(err, &refusal) || refusal.Installed != line || len(launch.Argv) != 0 {
		t.Fatalf("observed version bypassed exact admission: %+v, %v", launch, err)
	}
	if got := a.ReportIdentity().Version; got != "9.8.7" {
		t.Fatalf("refused CLI version was not reportable: %q", got)
	}
}
