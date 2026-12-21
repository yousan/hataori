package textcatalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"text/template"
	"unicode/utf8"
)

// Keep this family executable with only the standard library and its own data:
// go test command_data_test.go
// No catalog loader, sibling asset, driver, or runtime registration is needed.
type commandDataEntry struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

type commandOrigin struct {
	Path       string            `json:"path"`
	Symbol     string            `json:"symbol"`
	Expression string            `json:"expression"`
	Bindings   map[string]string `json:"bindings"`
}

type commandSource struct {
	commandOrigin
	ID           string          `json:"id"`
	SHA          string          `json:"sha"`
	FormatParams []string        `json:"format_params"`
	AlsoIn       []commandOrigin `json:"also_in,omitempty"`
}

type commandPart struct {
	ID     string            `json:"id"`
	Values map[string]string `json:"values"`
}

type commandExample struct {
	Name  string        `json:"name"`
	Parts []commandPart `json:"parts"`
	EN    string        `json:"en"`
	JA    string        `json:"ja"`
}

func commandReadJSON(t *testing.T, path string, out any) {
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

var commandField = regexp.MustCompile(`\{\{\.([A-Za-z_][A-Za-z0-9_]*)\}\}`)
var commandName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func commandValidate(entries []commandDataEntry) error {
	if len(entries) == 0 {
		return fmt.Errorf("empty command family")
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if !strings.HasPrefix(e.ID, "command.") || len(e.ID) == len("command.") || seen[e.ID] {
			return fmt.Errorf("invalid or duplicate ID %q", e.ID)
		}
		seen[e.ID] = true
		if e.Kind != "text" && e.Kind != "button" && e.Kind != "description" {
			return fmt.Errorf("%s: invalid kind", e.ID)
		}
		if e.Params == nil {
			return fmt.Errorf("%s: params must be an array", e.ID)
		}
		params := append([]string{}, e.Params...)
		slices.Sort(params)
		for i, p := range params {
			if !commandName.MatchString(p) || i > 0 && params[i-1] == p {
				return fmt.Errorf("%s: invalid or duplicate parameter", e.ID)
			}
		}
		for _, text := range []string{e.EN, e.JA} {
			if !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
				return fmt.Errorf("%s: missing language", e.ID)
			}
			rest := commandField.ReplaceAllString(text, "")
			if strings.Contains(rest, "{{") || strings.Contains(rest, "}}") {
				return fmt.Errorf("%s: only plain field substitutions are allowed", e.ID)
			}
			fields := []string{}
			for _, m := range commandField.FindAllStringSubmatch(text, -1) {
				fields = append(fields, m[1])
			}
			slices.Sort(fields)
			fields = slices.Compact(fields)
			if !reflect.DeepEqual(fields, params) {
				return fmt.Errorf("%s: template fields differ from declared parameters", e.ID)
			}
			if e.Kind == "description" && utf8.RuneCountInString(text) > 100 {
				return fmt.Errorf("%s: description exceeds 100 characters", e.ID)
			}
			// Slack's 75-rune button bound is stricter than Discord's 80.
			if e.Kind == "button" && utf8.RuneCountInString(text) > 75 {
				return fmt.Errorf("%s: button exceeds 75 characters", e.ID)
			}
		}
	}
	return nil
}

func commandRender(t *testing.T, text string, values map[string]string) string {
	t.Helper()
	tmpl, err := template.New("command").Option("missingkey=error").Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, values); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func commandExpr(t *testing.T, n ast.Node) string {
	t.Helper()
	var b bytes.Buffer
	if err := format.Node(&b, token.NewFileSet(), n); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// Locate the producer's expression in its named function/constant. Reading Go
// source avoids importing chat (which would defeat this asset's independence).
func commandProducer(t *testing.T, origin commandOrigin) ast.Expr {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), filepath.Join("../../..", origin.Path), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	want, err := parser.ParseExpr(origin.Expression)
	if err != nil {
		t.Fatal(err)
	}
	canonical := commandExpr(t, want)
	found := false
	for _, decl := range f.Decls {
		var scope ast.Node
		switch n := decl.(type) {
		case *ast.FuncDecl:
			if n.Name.Name == origin.Symbol {
				scope = n.Body
			}
		case *ast.GenDecl:
			for _, spec := range n.Specs {
				if v, ok := spec.(*ast.ValueSpec); ok {
					for _, name := range v.Names {
						if name.Name == origin.Symbol {
							scope = v
						}
					}
				}
			}
		}
		if scope != nil {
			ast.Inspect(scope, func(n ast.Node) bool {
				if e, ok := n.(ast.Expr); ok && commandExpr(t, e) == canonical {
					found = true
				}
				return true
			})
		}
	}
	if !found {
		t.Fatalf("source expression disappeared: %s %s: %s", origin.Path, origin.Symbol, canonical)
	}
	return want
}

// Evaluate only the producer's string literals/concatenations and explicitly
// bound already-formatted values. This is a separate English-byte oracle.
func commandOriginal(t *testing.T, expr ast.Expr, bindings, values map[string]string) string {
	t.Helper()
	if name, ok := bindings[commandExpr(t, expr)]; ok {
		v, exists := values[name]
		if !exists {
			t.Fatalf("missing source value %s", name)
		}
		return v
	}
	switch e := expr.(type) {
	case *ast.BasicLit:
		v, err := strconv.Unquote(e.Value)
		if err != nil {
			t.Fatal(err)
		}
		return v
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			return commandOriginal(t, e.X, bindings, values) + commandOriginal(t, e.Y, bindings, values)
		}
	}
	t.Fatalf("unsupported source expression %s", commandExpr(t, expr))
	return ""
}

func TestCommandCatalogData(t *testing.T) {
	var entries []commandDataEntry
	commandReadJSON(t, "data/command.json", &entries)
	if err := commandValidate(entries); err != nil {
		t.Fatal(err)
	}
	var sources []commandSource
	commandReadJSON(t, "testdata/command/source-inventory.json", &sources)
	byID := map[string]commandDataEntry{}
	origins := map[string]commandSource{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	for _, s := range sources {
		if _, ok := byID[s.ID]; !ok || origins[s.ID].ID != "" || s.SHA != "43c42e2dd63110de6c31099aa1d82a724ad3c984" {
			t.Fatalf("invalid inventory row %s", s.ID)
		}
		commandProducer(t, s.commandOrigin)
		for _, other := range s.AlsoIn {
			commandProducer(t, other)
		}
		origins[s.ID] = s
	}
	if len(origins) != len(byID) {
		t.Fatal("inventory must cover every catalog entry exactly once")
	}
	var examples []commandExample
	commandReadJSON(t, "testdata/command/examples.json", &examples)
	covered := map[string]bool{}
	for _, ex := range examples {
		t.Run(ex.Name, func(t *testing.T) {
			var en, ja, original strings.Builder
			for _, p := range ex.Parts {
				e, ok := byID[p.ID]
				if !ok || len(p.Values) != len(e.Params) {
					t.Fatalf("invalid example part %s", p.ID)
				}
				covered[p.ID] = true
				s := origins[p.ID]
				expr, err := parser.ParseExpr(s.Expression)
				if err != nil {
					t.Fatal(err)
				}
				text := commandOriginal(t, expr, s.Bindings, p.Values)
				if len(s.FormatParams) > 0 {
					var args []any
					for _, name := range s.FormatParams {
						v := p.Values[name]
						if name == "thread" || name == "count" {
							n, err := strconv.Atoi(v)
							if err != nil {
								t.Fatal(err)
							}
							args = append(args, n)
						} else {
							args = append(args, v)
						}
					}
					text = fmt.Sprintf(text, args...)
				}
				original.WriteString(text)
				for _, lang := range []struct {
					text string
					out  *strings.Builder
				}{{e.EN, &en}, {e.JA, &ja}} {
					got := commandRender(t, lang.text, p.Values)
					lang.out.WriteString(got)
					if e.Kind == "description" && utf8.RuneCountInString(got) > 100 {
						t.Fatalf("rendered description too long: %s", e.ID)
					}
				}
			}
			if en.String() != ex.EN || en.String() != original.String() || ja.String() != ex.JA {
				t.Fatalf("example differs:\nen %q\noriginal %q\nwant en %q\nja %q\nwant ja %q", en.String(), original.String(), ex.EN, ja.String(), ex.JA)
			}
		})
	}
	if len(covered) != len(byID) {
		t.Fatal("examples must cover every entry")
	}
	// Every value, including model/effort tokens and template-like input, is
	// inserted literally in both languages and is never evaluated again.
	for _, e := range entries {
		for _, value := range []string{"", "日本語\n\t\"quoted\"\\", "gpt-example-xhigh", `{{.thread}} {{printf "%s" .model}}`} {
			values := map[string]string{}
			for _, p := range e.Params {
				values[p] = value
			}
			for _, text := range []string{e.EN, e.JA} {
				want := commandField.ReplaceAllStringFunc(text, func(string) string { return value })
				if got := commandRender(t, text, values); got != want {
					t.Fatalf("%s did not preserve literal parameter bytes", e.ID)
				}
			}
		}
	}
}

func TestCommandCatalogRejectsIncompleteData(t *testing.T) {
	for _, change := range []struct {
		name string
		edit func([]commandDataEntry) []commandDataEntry
	}{
		{"missing_ja", func(e []commandDataEntry) []commandDataEntry { e[0].JA = ""; return e }},
		{"placeholder", func(e []commandDataEntry) []commandDataEntry { e[5].JA = "{{.other}}"; return e }},
		{"duplicate_id", func(e []commandDataEntry) []commandDataEntry { return append(e, e[0]) }},
		{"null_params", func(e []commandDataEntry) []commandDataEntry { e[0].Params = nil; return e }},
		{"function", func(e []commandDataEntry) []commandDataEntry { e[5].JA = `{{printf "%s" .efforts}}`; return e }},
		{"control_flow", func(e []commandDataEntry) []commandDataEntry { e[5].JA = "{{if .efforts}}x{{end}}"; return e }},
		{"long_description", func(e []commandDataEntry) []commandDataEntry { e[0].JA = strings.Repeat("界", 101); return e }},
		{"long_button", func(e []commandDataEntry) []commandDataEntry {
			e[0].Kind = "button"
			e[0].JA = strings.Repeat("界", 76)
			return e
		}},
	} {
		t.Run(change.name, func(t *testing.T) {
			var entries []commandDataEntry
			commandReadJSON(t, "data/command.json", &entries)
			if commandValidate(change.edit(entries)) == nil {
				t.Fatal("invalid catalog accepted")
			}
		})
	}
}

func TestCommandCatalogSourceCoverage(t *testing.T) {
	var sources []commandSource
	commandReadJSON(t, "testdata/command/source-inventory.json", &sources)
	// The /model command's spec is built by its own function in model.go.
	for _, scope := range []struct {
		paths, symbols []string
		prefix         string
	}{
		{[]string{"../commands.go", "../model.go"}, []string{"Commands", "modelCommandSpec"}, "command.description."},
		{[]string{"../../control/control.go"}, []string{"State"}, "command.state."},
	} {
		want := map[string]int{}
		for i, path := range scope.paths {
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			symbol := scope.symbols[i]
			for _, decl := range f.Decls {
				if symbol != "State" {
					fn, ok := decl.(*ast.FuncDecl)
					if !ok || fn.Name.Name != symbol {
						continue
					}
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						if kv, ok := n.(*ast.KeyValueExpr); ok {
							if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "Description" {
								want[commandExpr(t, kv.Value)]++
							}
						}
						return true
					})
				} else if gen, ok := decl.(*ast.GenDecl); ok && gen.Tok == token.CONST {
					for _, spec := range gen.Specs {
						v := spec.(*ast.ValueSpec)
						if typ, ok := v.Type.(*ast.Ident); ok && typ.Name == "State" {
							for _, expr := range v.Values {
								want[commandExpr(t, expr)]++
							}
						}
					}
				}
			}
		}
		got := map[string]int{}
		for _, s := range sources {
			if strings.HasPrefix(s.ID, scope.prefix) {
				expr, err := parser.ParseExpr(s.Expression)
				if err != nil {
					t.Fatal(err)
				}
				got[commandExpr(t, expr)]++
			}
		}
		if len(want) == 0 || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s inventory differs from all source descriptions/states: got %v, want %v", scope.prefix, got, want)
		}
	}
	// Keep the displayed list aligned with the current allowed effort tokens.
	f, err := parser.ParseFile(token.NewFileSet(), "../../control/control.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var efforts []string
	ast.Inspect(f, func(n ast.Node) bool {
		if v, ok := n.(*ast.ValueSpec); ok && len(v.Names) == 1 && v.Names[0].Name == "Efforts" {
			ast.Inspect(v, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					value, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatal(err)
					}
					efforts = append(efforts, value)
				}
				return true
			})
		}
		return true
	})
	var examples []commandExample
	commandReadJSON(t, "testdata/command/examples.json", &examples)
	for _, ex := range examples {
		for _, p := range ex.Parts {
			if value, ok := p.Values["efforts"]; ok && (len(efforts) == 0 || value != strings.Join(efforts, ", ")) {
				t.Fatalf("%s must preserve all effort tokens unchanged", p.ID)
			}
		}
	}
}
