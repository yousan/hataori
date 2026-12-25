package workspace

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A repository that wants a password is an error, and nobody is asked for
// one, neither on a terminal nor in a window.
func TestCheckReachableAsksNobody(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	asked := filepath.Join(home, "asked")
	ask := filepath.Join(home, "ask")
	if err := os.WriteFile(ask, []byte("#!/bin/sh\ntouch '"+asked+"'\necho secret\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_ASKPASS", ask)
	t.Setenv("SSH_ASKPASS", ask)

	if err := CheckReachable(ctx, bareRepo(t)); err != nil {
		t.Errorf("a repository that is there: %v", err)
	}
	if err := CheckReachable(ctx, "file://"+home+"/none.git"); err == nil {
		t.Error("a repository that is not there passed")
	}
	if err := CheckReachable(ctx, "owner/repo"); err == nil {
		t.Error("half an address passed")
	}

	private := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("WWW-Authenticate", `Basic realm="private"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer private.Close()
	if err := CheckReachable(ctx, private.URL+"/o/r.git"); err == nil {
		t.Error("a repository that wants a password passed")
	}
	if _, err := os.Stat(asked); err == nil {
		t.Error("a person was asked for a password")
	}
	err := CheckReachable(ctx, strings.Replace(private.URL, "http://", "http://me:hunter2@", 1)+"/o/r.git")
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error of an address with a password: %v", err)
	}
}

func TestOriginLeavesCredentialsOut(t *testing.T) {
	ctx := context.Background()
	for remote, want := range map[string]string{
		"https://example.com/o/r.git":            "https://example.com/o/r.git",
		"https://me:hunter2@example.com/o/r.git": "https://example.com/o/r.git",
		"https://ghp_secret@example.com/o/r.git": "https://example.com/o/r.git",
		"git@example.com:o/r.git":                "git@example.com:o/r.git",
		"../beside.git":                          "", // no address an order could name
		"":                                       "",
	} {
		dir := t.TempDir()
		run := func(args ...string) {
			if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		run("init", "-q")
		if remote != "" {
			run("remote", "add", "origin", remote)
		}
		if got := Origin(ctx, dir); got != want {
			t.Errorf("origin %q: got %q, want %q", remote, got, want)
		}
	}
}

func TestSSHHost(t *testing.T) {
	for address, want := range map[string]string{
		"git@github.com:o/r.git":          "git@github.com",
		"ssh://git@example.com/o/r.git":   "git@example.com",
		"ssh://git@example.com:22/o/r":    "ssh://git@example.com:22",
		"https://github.com/o/r.git":      "",
		"file:///srv/r.git":               "",
		"https://me@example.com:8443/o/r": "",
	} {
		if got := SSHHost(address); got != want {
			t.Errorf("%s: got %q, want %q", address, got, want)
		}
	}
}
