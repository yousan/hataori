//go:build ignore

// Run from the repository root: go run internal/report/testdata/capture.go.
// This uses only a newly created empty directory and a missing local file URL.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/workspace"
)

func main() {
	root, err := os.MkdirTemp("", "hataori-report-capture-")
	if err != nil {
		panic(err)
	}
	// Leave this disposable capture directory for inspection. The capture
	// helper does not implement workspace removal or recursive cleanup.
	m := workspace.Maker{Root: root, Environ: func() []string {
		return []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
	}}
	_, err = m.Make(context.Background(), 1, "file://"+filepath.Join(root, "missing.git"), func(core.Placement) error { return nil })
	if err == nil {
		panic("expected missing repository failure")
	}
	// Normalize only the disposable directory, retaining path/URL syntax.
	fmt.Println(strings.ReplaceAll(err.Error(), root, "/tmp/report-capture"))
	// A second actual failure contains an absolute path outside a URL.
	err = workspace.CheckAddress(filepath.Join(root, "missing.git"))
	if err == nil {
		panic("expected unsupported repository address")
	}
	pathFailure := strings.ReplaceAll(err.Error(), root, "/tmp/report-capture")
	if err := os.WriteFile("internal/report/testdata/absolute-path.txt", []byte(pathFailure+"\n"), 0600); err != nil {
		panic(err)
	}
}
