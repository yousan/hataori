package codex

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

// RenewFixture is a confined launch's login directory with an auth.json of
// the given age, and the CLI stand-in testdata/renew_cli.py in mode.
type renewFixture struct {
	root, login, auth, state, work string
	adapter                        *Adapter
}

func newRenewFixture(t *testing.T, age time.Duration, mode string) renewFixture {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("Linux launch only")
	}
	root := t.TempDir()
	f := renewFixture{root: root, login: filepath.Join(root, "login"), state: filepath.Join(root, "state"), work: filepath.Join(root, "work")}
	for _, d := range []string{f.login, f.state, f.work} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	f.auth = filepath.Join(f.login, "auth.json")
	if err := os.WriteFile(f.auth, []byte("synthetic-auth"), 0600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-age)
	if err := os.Chtimes(f.auth, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "fixture-mode"), []byte(mode), 0600); err != nil {
		t.Fatal(err)
	}
	cli, err := filepath.Abs("testdata/renew_cli.py")
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(root, "bin")
	os.Mkdir(bin, 0700)
	// No bubblewrap is executed by these tests.
	os.WriteFile(filepath.Join(bin, "bwrap"), []byte("#!/bin/sh\nexit 99\n"), 0700)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	x, _ := New(nil)
	f.adapter = x.(*Adapter)
	f.adapter.command = cli
	path := os.Getenv("PATH")
	f.adapter.environ = func() []string { return []string{"PATH=" + path, "HOME=" + root, "CODEX_HOME=" + f.login} }
	return f
}

func (f renewFixture) spec() agent.Spec {
	return agent.Spec{Dir: f.work, StateDir: f.state, Model: confinedModel, Confine: &agent.Confinement{}}
}

func (f renewFixture) refreshes(t *testing.T) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.root, "fixture-refreshes"))
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Count(b, []byte("\n"))
}

func (f renewFixture) methods(t *testing.T) []string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(f.root, "fixture-requests.jsonl"))
	var out []string
	for _, line := range bytes.Split(bytes.TrimSpace(b), []byte("\n")) {
		var m struct {
			Method string
			Params map[string]any
		}
		if json.Unmarshal(line, &m) == nil {
			if m.Method == "account/read" && m.Params["refreshToken"] != true {
				t.Fatal("account/read asked for no refresh", string(line))
			}
			out = append(out, m.Method)
		}
	}
	return out
}

// An expired login is refreshed once, outside the confinement, and the
// confined launch still mounts it read-only.
func TestConfinedLaunchRenewsExpiredLogin(t *testing.T) {
	f := newRenewFixture(t, 9*24*time.Hour, "refresh")
	launch, err := f.adapter.Launch(f.spec())
	if err != nil {
		t.Fatal(err)
	}
	if !launch.Confined {
		t.Fatal("no confined launch")
	}
	if n := f.refreshes(t); n != 1 {
		t.Fatalf("login refreshed %d times, want 1", n)
	}
	if got := strings.Join(f.methods(t), ","); got != "initialize,initialized,account/read" {
		t.Fatalf("app-server was sent %s", got)
	}
	if b, _ := os.ReadFile(f.auth); string(b) != "synthetic-refreshed-auth" {
		t.Fatal("stored login not updated")
	}
	if !strings.Contains(strings.Join(launch.Argv, " "), "--ro-bind "+f.auth+" "+filepath.Join(f.state, confinedHome, "auth.json")) {
		t.Fatal("authentication is not mounted read-only")
	}
	if _, ok := launch.Files[confinedHome+"/auth.json"]; ok {
		t.Fatal("launch would write authentication")
	}
	// Renewed, it is not refreshed again by the next launch.
	if _, err := f.adapter.Launch(f.spec()); err != nil {
		t.Fatal(err)
	}
	if n := f.refreshes(t); n != 1 {
		t.Fatalf("login refreshed %d times, want 1", n)
	}
}

// A refresh that fails, or that does not write the login again, starts no
// confined session and is a login failure.
func TestConfinedLaunchRefusedWhenRenewalFails(t *testing.T) {
	for _, mode := range []string{"fail", "stale"} {
		t.Run(mode, func(t *testing.T) {
			f := newRenewFixture(t, 9*24*time.Hour, mode)
			launch, err := f.adapter.Launch(f.spec())
			var lost *agent.LoginError
			if !errors.As(err, &lost) || lost.Agent != Name {
				t.Fatalf("want a login error, got %v", err)
			}
			if launch.Confined || len(launch.Argv) != 0 {
				t.Fatal("a confined session would start", launch.Argv)
			}
			if n := f.refreshes(t); n != 1 {
				t.Fatalf("login refreshed %d times, want 1", n)
			}
			if b, _ := os.ReadFile(f.auth); string(b) != "synthetic-auth" {
				t.Fatal("stored login changed")
			}
		})
	}
}

// A refresh that hangs ends at the timeout as a login failure, even when a
// child of the CLI still holds its output open: the launch does not hang.
func TestConfinedLaunchRenewalTimesOut(t *testing.T) {
	f := newRenewFixture(t, 9*24*time.Hour, "hang")
	defer func(d time.Duration) { renewTimeout = d }(renewTimeout)
	renewTimeout = time.Second
	done := make(chan error, 1)
	go func() {
		_, err := f.adapter.Launch(f.spec())
		done <- err
	}()
	select {
	case err := <-done:
		var lost *agent.LoginError
		if !errors.As(err, &lost) {
			t.Fatalf("want a login error, got %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the launch hangs on a refresh that does not answer")
	}
	if b, _ := os.ReadFile(f.auth); string(b) != "synthetic-auth" {
		t.Fatal("stored login changed")
	}
}

// A login not near its expiry is used as it is: app-server is not started.
func TestConfinedLaunchKeepsRecentLogin(t *testing.T) {
	f := newRenewFixture(t, time.Hour, "refresh")
	launch, err := f.adapter.Launch(f.spec())
	if err != nil || !launch.Confined {
		t.Fatal(err)
	}
	if n := f.refreshes(t); n != 0 {
		t.Fatalf("login refreshed %d times, want 0", n)
	}
	if m := f.methods(t); len(m) != 0 {
		t.Fatal("app-server was started", m)
	}
	if b, _ := os.ReadFile(f.auth); string(b) != "synthetic-auth" {
		t.Fatal("stored login changed")
	}
}
