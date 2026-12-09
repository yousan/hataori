package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

// A configured codex that exists but cannot run, like a Windows npm launcher
// on WSL2 whose node is missing, must be reported by the path that ran and
// what it wrote to stderr, not as a missing or wrong-version CLI.
func TestBrokenLauncherNamesPathAndStderr(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script launcher")
	}
	bin := t.TempDir()
	cli := filepath.Join(bin, "codex")
	script := "#!/bin/sh\necho 'node: not found' >&2\necho 'second line' >&2\nexit 127\n"
	if err := os.WriteFile(cli, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	// The daemon's PATH also finds it, which confinedLaunch's own lookup needs.
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	x, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	a := x.(*Adapter)
	a.environ = func() []string { return []string{"PATH=" + bin} }

	h, err := a.Probe(context.Background(), agent.Spec{})
	if err != nil {
		t.Fatal(err)
	}
	want := cli + ": exit status 127: node: not found"
	if h.Installed || !strings.Contains(h.Detail, want) || strings.Contains(h.Detail, "second line") || strings.HasPrefix(h.Detail, "not installed") {
		t.Fatalf("probe detail: got %+v, want not installed and detail containing %q and only the first stderr line", h, want)
	}

	if runtime.GOOS == "linux" {
		root := t.TempDir()
		state, work := filepath.Join(root, "state"), filepath.Join(root, "work")
		for _, d := range []string{state, work} {
			if err := os.Mkdir(d, 0700); err != nil {
				t.Fatal(err)
			}
		}
		// confinedLaunch looks for bubblewrap before probing; it is never run here.
		if err := os.WriteFile(filepath.Join(bin, "bwrap"), []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
			t.Fatal(err)
		}
		_, err = a.Launch(agent.Spec{Dir: work, StateDir: state, Model: confinedModel, Confine: &agent.Confinement{}})
		var unverified *agent.UnverifiedVersionError
		if err == nil || errors.As(err, &unverified) {
			t.Fatalf("confined launch: got %v, want a probe failure", err)
		}
		msg := err.Error()
		if !strings.Contains(msg, "--version probe failed") || !strings.Contains(msg, cli) || !strings.Contains(msg, "node: not found") || strings.Contains(msg, "requires the verified CLI") {
			t.Fatalf("confined launch refusal: got %q, want the probe failure naming %s", msg, cli)
		}
	}

	long := strings.Repeat("é", stderrLimit)
	if err := os.WriteFile(cli, []byte("#!/bin/sh\necho '"+long+"' >&2\nexit 127\n"), 0700); err != nil {
		t.Fatal(err)
	}
	h, err = a.Probe(context.Background(), agent.Spec{})
	if err != nil {
		t.Fatal(err)
	}
	quoted := strings.TrimPrefix(h.Detail, "--version failed: "+cli+": exit status 127: ")
	if quoted == h.Detail || len(quoted) > stderrLimit || !strings.HasPrefix(long, quoted) || quoted == "" {
		t.Fatalf("long stderr: got detail %q, want at most %d bytes of the first line", h.Detail, stderrLimit)
	}
}
