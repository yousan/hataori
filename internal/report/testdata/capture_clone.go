//go:build ignore

// Run from the repository root:
// go run internal/report/testdata/capture_clone.go > internal/report/testdata/clone-refusals.txt
// One line per real git failure, as the core reports a failed start. It uses
// a loopback HTTP server, a missing local file and a PATH without ssh; no
// request leaves the machine.
package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/workspace"
)

func main() {
	// Left for inspection, as capture.go does.
	root, err := os.MkdirTemp("", "hataori-report-capture-")
	if err != nil {
		panic(err)
	}
	git, err := exec.LookPath("git")
	if err != nil {
		panic(err)
	}
	// git alone, so that it finds no ssh.
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		panic(err)
	}
	if err := os.Symlink(git, filepath.Join(bin, "git")); err != nil {
		panic(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/private") {
			w.Header().Set("WWW-Authenticate", `Basic realm="capture"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	for i, c := range []struct{ repo, path string }{
		{srv.URL + "/private/repo.git", os.Getenv("PATH")},
		{strings.Replace(srv.URL, "://", "://user:wrong@", 1) + "/private/repo.git", os.Getenv("PATH")},
		{srv.URL + "/missing/repo.git", os.Getenv("PATH")},
		{"file://" + filepath.Join(root, "missing.git"), os.Getenv("PATH")},
		{"git@git.example.com:owner/repo.git", bin},
	} {
		m := workspace.Maker{Root: root, Environ: func() []string {
			return []string{"PATH=" + c.path, "HOME=" + root, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
		}}
		_, err := m.Make(context.Background(), control.ThreadID(i+1), c.repo, func(core.Placement) error { return nil })
		if err == nil {
			panic("expected a failure for " + c.repo)
		}
		// Only the random directory and port are normalized.
		fmt.Println("start: " + strings.NewReplacer(root, "/tmp/report-capture", srv.URL, "http://git.example.com",
			strings.TrimPrefix(srv.URL, "http://"), "git.example.com").Replace(err.Error()))
	}
}
