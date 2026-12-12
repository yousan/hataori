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
// may import this package or call the command's handlers, and no production
// file runs a service manager.
func TestOnlyExplicitCommandReachesInstallation(t *testing.T) {
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	const self = "github.com/yousan/hataori/internal/workerinstall"
	allowed := map[string]bool{"cmd/hataori/worker_install.go": true}
	handlers := map[string]bool{"workerInstallMain": true, "workerRunSelected": true, "workerServiceTemplateMain": true}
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
		// The command's handlers are called only from the worker command's
		// dispatcher, never from daemon, reconnect or runner code.
		for _, decl := range full.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && handlers[id.Name] && id != fn.Name && !(rel == "cmd/hataori/worker.go" && fn.Name.Name == "workerMain") {
					t.Errorf("%s: %s reaches %s outside the explicit worker command", rel, fn.Name.Name, id.Name)
				}
				return true
			})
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
