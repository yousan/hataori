package textcatalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"text/template"
	"text/template/parse"
	"unicode/utf8"
)

// These tests intentionally depend only on this family's data and the standard
// library. They work before the catalog loader or any sibling family is added.
type versionCatalogEntry struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

type versionExample struct {
	Name      string `json:"name"`
	Agent     string `json:"agent"`
	Installed string `json:"installed"`
	Verified  string `json:"verified"`
	EN        string `json:"en"`
	JA        string `json:"ja"`
}

func versionReadJSON(t *testing.T, path string, out any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(b) {
		t.Fatalf("%s is not UTF-8", path)
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		t.Fatal(err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		t.Fatalf("%s has trailing JSON: %v", path, err)
	}
}

func versionFields(text string) ([]string, error) {
	t, err := template.New("version").Parse(text)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, node := range t.Tree.Root.Nodes {
		switch n := node.(type) {
		case *parse.TextNode:
		case *parse.ActionNode:
			p := n.Pipe
			if len(p.Decl) != 0 || len(p.Cmds) != 1 || len(p.Cmds[0].Args) != 1 {
				return nil, fmt.Errorf("only plain field substitution is allowed")
			}
			f, ok := p.Cmds[0].Args[0].(*parse.FieldNode)
			if !ok || len(f.Ident) != 1 {
				return nil, fmt.Errorf("only one-level fields are allowed")
			}
			names = append(names, f.Ident[0])
		default:
			return nil, fmt.Errorf("unexpected template node %T", node)
		}
	}
	if len(t.Templates()) != 1 {
		return nil, fmt.Errorf("template definitions are not allowed")
	}
	slices.Sort(names)
	return names, nil
}

func versionValidate(entries []versionCatalogEntry) error {
	seen := make(map[string]bool)
	for _, e := range entries {
		if !strings.HasPrefix(e.ID, "version.") || seen[e.ID] {
			return fmt.Errorf("invalid or duplicate ID %q", e.ID)
		}
		seen[e.ID] = true
		if e.Kind != "text" || strings.TrimSpace(e.EN) == "" || strings.TrimSpace(e.JA) == "" {
			return fmt.Errorf("%s requires text in both languages", e.ID)
		}
		params := slices.Clone(e.Params)
		slices.Sort(params)
		if !reflect.DeepEqual(params, []string{"agent", "installed", "verified"}) {
			return fmt.Errorf("%s has unexpected parameters", e.ID)
		}
		for _, text := range []string{e.EN, e.JA} {
			fields, err := versionFields(text)
			if err != nil {
				return fmt.Errorf("%s has invalid template fields: %v", e.ID, err)
			}
			if !reflect.DeepEqual(fields, params) {
				return fmt.Errorf("%s has template fields %v, want %v", e.ID, fields, params)
			}
		}
	}
	if len(entries) != 1 || entries[0].ID != "version.confined_launch_refused" {
		return fmt.Errorf("expected exactly the existing unverified-CLI notice")
	}
	return nil
}

// Read the actual producer's format without importing or executing runner code.
// An independent fmt.Sprintf call then supplies the byte-compatibility oracle.
func versionProducerFormat(t *testing.T) string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "../../runner/version_notice.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var formats []string
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "sendVersionNotices" {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			a, ok := n.(*ast.AssignStmt)
			if !ok || len(a.Lhs) != 1 || len(a.Rhs) != 1 {
				return true
			}
			name, ok := a.Lhs[0].(*ast.Ident)
			if !ok || name.Name != "text" {
				return true
			}
			call, ok := a.Rhs[0].(*ast.CallExpr)
			if !ok || len(call.Args) != 4 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "Sprintf" {
				return true
			}
			pkg, ok := sel.X.(*ast.Ident)
			if !ok || pkg.Name != "fmt" {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			format, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Fatal(err)
			}
			formats = append(formats, format)
			return true
		})
	}
	if len(formats) != 1 {
		t.Fatalf("expected one sendVersionNotices message format, got %d", len(formats))
	}
	return formats[0]
}

func TestVersionCatalogExamples(t *testing.T) {
	var entries []versionCatalogEntry
	versionReadJSON(t, "data/version.json", &entries)
	if err := versionValidate(entries); err != nil {
		t.Fatal(err)
	}
	var examples []versionExample
	versionReadJSON(t, "testdata/version/examples.json", &examples)
	if len(examples) != 5 {
		t.Fatalf("expected the five scoped examples, got %d", len(examples))
	}
	format := versionProducerFormat(t)
	for _, ex := range examples {
		t.Run(ex.Name, func(t *testing.T) {
			// %s stays raw; the two %q operands are quoted exactly once before
			// substitution. The catalog itself never formats or evaluates values.
			values := map[string]string{
				"agent": ex.Agent, "installed": strconv.Quote(ex.Installed), "verified": strconv.Quote(ex.Verified),
			}
			for _, lang := range []struct{ name, text, want string }{
				{"en", entries[0].EN, ex.EN}, {"ja", entries[0].JA, ex.JA},
			} {
				t.Run(lang.name, func(t *testing.T) {
					tmpl, err := template.New("version").Option("missingkey=error").Parse(lang.text)
					if err != nil {
						t.Fatal(err)
					}
					var b bytes.Buffer
					if err := tmpl.Execute(&b, values); err != nil {
						t.Fatal(err)
					}
					got := b.String()
					if got != lang.want {
						t.Fatalf("rendered bytes differ:\ngot  %q\nwant %q", got, lang.want)
					}
					if lang.name == "en" && got != fmt.Sprintf(format, ex.Agent, ex.Installed, ex.Verified) {
						t.Fatalf("English differs from sendVersionNotices fmt.Sprintf output: %q", got)
					}
					for name, value := range values {
						if !strings.Contains(got, value) {
							t.Errorf("%s parameter was not preserved literally", name)
						}
					}
					if !utf8.ValidString(got) {
						t.Fatal("rendered text is not UTF-8")
					}
				})
			}
		})
	}
}

func TestVersionCatalogRejectsIncompleteData(t *testing.T) {
	cases := []struct {
		name   string
		change func([]versionCatalogEntry) []versionCatalogEntry
	}{
		{"missing_ja", func(e []versionCatalogEntry) []versionCatalogEntry { e[0].JA = ""; return e }},
		{"mismatched_placeholder", func(e []versionCatalogEntry) []versionCatalogEntry {
			e[0].JA = strings.ReplaceAll(e[0].JA, "{{.verified}}", "{{.other}}")
			return e
		}},
		{"duplicate_id", func(e []versionCatalogEntry) []versionCatalogEntry { return append(e, e[0]) }},
		{"missing_parameter", func(e []versionCatalogEntry) []versionCatalogEntry { e[0].Params = e[0].Params[:2]; return e }},
		{"template_function", func(e []versionCatalogEntry) []versionCatalogEntry {
			e[0].EN = strings.ReplaceAll(e[0].EN, "{{.agent}}", "{{printf \"%s\" .agent}}")
			return e
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var entries []versionCatalogEntry
			versionReadJSON(t, "data/version.json", &entries)
			if err := versionValidate(tc.change(entries)); err == nil {
				t.Fatal("invalid catalog was accepted")
			}
		})
	}
}
