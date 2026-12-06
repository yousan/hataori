package workerinstall

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Installation and service actions are reachable only from the explicit
// operator command. Reconnect, readiness, placement and the resident must not
// be able to install, select or start anything, so no other production file
// may import this package, and no production file runs a service manager.
func TestOnlyExplicitCommandReachesInstallation(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	const self = "github.com/yousan/hataori/internal/workerinstall"
	allowed := map[string]bool{"cmd/hataori/worker_install.go": true}
	checked := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == "internal/workerinstall" || strings.HasPrefix(d.Name(), ".") || d.Name() == "testdata" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		checked++
		for _, spec := range file.Imports {
			if p, _ := strconv.Unquote(spec.Path.Value); p == self && !allowed[rel] {
				t.Errorf("%s reaches worker installation outside the explicit command", rel)
			}
		}
		full, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(full, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if v, _ := strconv.Unquote(lit.Value); strings.Contains(v, "systemctl") || strings.Contains(v, "launchctl") {
					t.Errorf("%s names a service manager command %q", rel, v)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 100 {
		t.Fatalf("checked only %d files", checked)
	}
	t.Log("ran: only the explicit worker install command imports installation; no production code runs systemctl or launchctl")
}
