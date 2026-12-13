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
	// bubblewrap is looked up on the daemon's PATH.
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

// The CLI whose version is verified must be the file the confined launch
// runs, even when the session PATH and the daemon PATH name different ones.
func TestConfinedLaunchRunsTheProbedCLI(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("confined launch is Linux-only")
	}
	script := func(version string) []byte {
		return []byte("#!/bin/sh\nif [ \"$1\" = --version ]; then printf 'codex-cli " + version + "\\n'; else printf 'Logged in using ChatGPT\\n' >&2; fi\n")
	}
	for _, tc := range []struct {
		name, sessionVersion, daemonVersion string
		wantRefusal                         bool
	}{
		{"session CLI verified, daemon CLI not", strings.TrimPrefix(confinedVersion, "codex-cli "), "9.9.9", false},
		{"daemon CLI verified, session CLI not", "9.9.9", strings.TrimPrefix(confinedVersion, "codex-cli "), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			sessionBin, daemonBin := filepath.Join(root, "session-bin"), filepath.Join(root, "daemon-bin")
			login, state, work := filepath.Join(root, "login"), filepath.Join(root, "state"), filepath.Join(root, "work")
			for _, d := range []string{sessionBin, daemonBin, login, state, work} {
				if err := os.Mkdir(d, 0700); err != nil {
					t.Fatal(err)
				}
			}
			files := map[string][]byte{
				filepath.Join(sessionBin, "codex"): script(tc.sessionVersion),
				filepath.Join(daemonBin, "codex"):  script(tc.daemonVersion),
				filepath.Join(daemonBin, "bwrap"):  []byte("#!/bin/sh\nexit 99\n"), // never run here
				filepath.Join(login, "auth.json"):  []byte("synthetic-auth"),
			}
			for path, data := range files {
				if err := os.WriteFile(path, data, 0700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", daemonBin)
			x, err := New(nil)
			if err != nil {
				t.Fatal(err)
			}
			a := x.(*Adapter)
			a.environ = func() []string { return []string{"HOME=" + root, "CODEX_HOME=" + login, "PATH=" + sessionBin} }
			launch, err := a.Launch(agent.Spec{Dir: work, StateDir: state, Model: confinedModel, Confine: &agent.Confinement{}})
			if tc.wantRefusal {
				var unverified *agent.UnverifiedVersionError
				if !errors.As(err, &unverified) || len(launch.Argv) != 0 {
					t.Fatalf("got %+v, %v, want a version refusal for the session CLI", launch, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			resolvedSession, err := filepath.EvalSymlinks(filepath.Join(sessionBin, "codex"))
			if err != nil {
				t.Fatal(err)
			}
			argv := strings.Join(launch.Argv, " ")
			if !strings.Contains(argv, resolvedSession+" app-server") || strings.Contains(argv, filepath.Join(daemonBin, "codex")) {
				t.Fatalf("launch argv does not run the probed CLI %s: %s", resolvedSession, argv)
			}
		})
	}
}

func TestFirstLineMakesInvalidUTF8Valid(t *testing.T) {
	if got := firstLine([]byte("bad \xff byte\nnext")); got != "bad \uFFFD byte" {
		t.Fatalf("got %q", got)
	}
}
