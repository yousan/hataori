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
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"text/template"
	"unicode/utf8"
)

// This family can be tested as a single file, without the loader or siblings.
type threadDataEntry struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

type threadDataExample struct {
	ID     string            `json:"id"`
	Values map[string]string `json:"values"`
	EN     string            `json:"en"`
	JA     string            `json:"ja"`
}

type threadDataSource struct {
	ID         string   `json:"id"`
	Path       string   `json:"path"`
	Symbol     string   `json:"symbol"`
	SHA        string   `json:"sha"`
	Literals   []string `json:"literals"`
	Expression string   `json:"expression"`
	// Catalog names the issue since which the producer renders this entry
	// from the catalog. Its source no longer holds the expression, so the
	// record keeps it, with the constants it read, as the English oracle.
	Catalog   string            `json:"catalog,omitempty"`
	Constants map[string]string `json:"constants,omitempty"`
}

func threadDataRead(t *testing.T, path string, dst any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(data) {
		t.Fatalf("%s is not UTF-8", path)
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		t.Fatal(err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		t.Fatalf("%s: trailing JSON: %v", path, err)
	}
}

var threadDataField = regexp.MustCompile(`\{\{\.[A-Za-z_][A-Za-z0-9_]*\}\}`)
var threadDataName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func threadDataValidate(entries []threadDataEntry) error {
	if len(entries) == 0 {
		return fmt.Errorf("empty thread catalog")
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if !strings.HasPrefix(e.ID, "thread.") || e.ID == "thread." || seen[e.ID] {
			return fmt.Errorf("invalid or duplicate ID %q", e.ID)
		}
		seen[e.ID] = true
		if e.Kind != "text" && e.Kind != "button" && e.Kind != "description" {
			return fmt.Errorf("%s: invalid kind", e.ID)
		}
		if e.Params == nil {
			return fmt.Errorf("%s: params must be an array", e.ID)
		}
		declared := map[string]bool{}
		for _, p := range e.Params {
			if !threadDataName.MatchString(p) || declared[p] {
				return fmt.Errorf("%s: invalid or duplicate parameter", e.ID)
			}
			declared[p] = true
		}
		for _, text := range []string{e.EN, e.JA} {
			if !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
				return fmt.Errorf("%s: both languages must be nonempty UTF-8", e.ID)
			}
			// Strip only the contract's single-field actions. Any remaining
			// delimiter rejects functions, flow, comments, definitions and trim.
			literal := threadDataField.ReplaceAllString(text, "")
			if strings.Contains(literal, "{{") || strings.Contains(literal, "}}") {
				return fmt.Errorf("%s: only literal text and plain fields are allowed", e.ID)
			}
			fields := map[string]bool{}
			for _, field := range threadDataField.FindAllString(text, -1) {
				fields[field[3:len(field)-2]] = true
			}
			if !reflect.DeepEqual(fields, declared) {
				return fmt.Errorf("%s: template and declared parameters differ", e.ID)
			}
			// Committed drivers count Unicode code points: Slack 75,
			// Discord 80. These five labels have no dynamic parameters.
			if e.Kind == "button" && (len(e.Params) != 0 || utf8.RuneCountInString(text) > 75) {
				return fmt.Errorf("%s: button exceeds the committed driver limits", e.ID)
			}
		}
	}
	return nil
}

func threadDataRender(t *testing.T, text string, values map[string]string) string {
	t.Helper()
	tmpl, err := template.New("thread").Option("missingkey=error").Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, values); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestThreadDataExamples(t *testing.T) {
	var entries []threadDataEntry
	threadDataRead(t, "data/thread.json", &entries)
	if err := threadDataValidate(entries); err != nil {
		t.Fatal(err)
	}
	var examples []threadDataExample
	threadDataRead(t, "testdata/thread/examples.json", &examples)
	byID := map[string]threadDataEntry{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	covered := map[string]bool{}
	for _, ex := range examples {
		t.Run(ex.ID, func(t *testing.T) {
			e, ok := byID[ex.ID]
			if !ok || covered[ex.ID] {
				t.Fatal("unknown or duplicate example")
			}
			covered[ex.ID] = true
			if len(ex.Values) != len(e.Params) {
				t.Fatal("example must supply exactly the declared parameters")
			}
			for _, lang := range []struct{ text, want string }{{e.EN, ex.EN}, {e.JA, ex.JA}} {
				if got := threadDataRender(t, lang.text, ex.Values); got != lang.want {
					t.Errorf("rendered bytes = %q, want %q", got, lang.want)
				}
				// Check every placeholder independently with values that would
				// change if escaped, translated or evaluated a second time.
				for _, p := range e.Params {
					for _, value := range []string{"", "日本語 \"quoted\"\n\t<&>", "{{.who}} {{printf \"%s\" .reason}}"} {
						values := map[string]string{}
						for _, name := range e.Params {
							values[name] = ex.Values[name]
						}
						values[p] = value
						// A single regex pass is an independent literal oracle;
						// supplied strings are never parsed as templates.
						want := threadDataField.ReplaceAllStringFunc(lang.text, func(field string) string {
							return values[field[3:len(field)-2]]
						})
						if got := threadDataRender(t, lang.text, values); got != want {
							t.Errorf("parameter %s was not preserved literally: %q, want %q", p, got, want)
						}
					}
				}
			}
		})
	}
	if len(covered) != len(entries) {
		t.Fatal("every catalog entry needs an exact bilingual example")
	}
}

// Check the inventory against the actual producer's literals without importing
// runtime chat code. Fixtures are application-owned wording, not agent captures.
func TestThreadDataSourceInventory(t *testing.T) {
	var entries []threadDataEntry
	threadDataRead(t, "data/thread.json", &entries)
	var sources []threadDataSource
	threadDataRead(t, "testdata/thread/inventory.json", &sources)
	var examples []threadDataExample
	threadDataRead(t, "testdata/thread/examples.json", &examples)
	byID := map[string]threadDataExample{}
	for _, ex := range examples {
		byID[ex.ID] = ex
	}
	constants := map[string]ast.Expr{}
	for _, path := range []string{"frontend.go", "trustbutton.go", "show.go", "reopen.go", "stopbutton.go"} {
		f, err := parser.ParseFile(token.NewFileSet(), "../"+path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			if d, ok := decl.(*ast.GenDecl); ok && d.Tok == token.CONST {
				for _, spec := range d.Specs {
					if v, ok := spec.(*ast.ValueSpec); ok && len(v.Names) == 1 && len(v.Values) == 1 {
						constants[v.Names[0].Name] = v.Values[0]
					}
				}
			}
		}
	}
	ids := map[string]bool{}
	for _, e := range entries {
		ids[e.ID] = true
	}
	for _, src := range sources {
		if !ids[src.ID] || !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(src.SHA) || len(src.Literals) == 0 {
			t.Fatalf("missing, duplicate or incomplete inventory: %s", src.ID)
		}
		delete(ids, src.ID)
		if src.Catalog != "" {
			threadDataRecordedSource(t, src, byID[src.ID])
			continue
		}
		if len(src.Constants) != 0 {
			t.Fatalf("%s: recorded constants without catalog", src.ID)
		}
		f, err := parser.ParseFile(token.NewFileSet(), "../../../"+src.Path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		var literals []string
		var producer ast.Expr
		var config ast.Expr
		collect := func(node ast.Node) {
			ast.Inspect(node, func(n ast.Node) bool {
				if e, ok := n.(ast.Expr); ok && threadDataCode(t, e) == src.Expression {
					producer = e
				}
				if a, ok := n.(*ast.AssignStmt); ok && len(a.Lhs) == 1 && len(a.Rhs) == 1 && threadDataCode(t, a.Lhs[0]) == "config" {
					config = a.Rhs[0]
				}
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					s, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatal(err)
					}
					literals = append(literals, s)
				}
				return true
			})
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Name.Name == src.Symbol {
					collect(d.Body)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if v, ok := spec.(*ast.ValueSpec); ok {
						for _, name := range v.Names {
							if name.Name == src.Symbol {
								collect(v)
							}
						}
					}
				}
			}
		}
		for _, want := range src.Literals {
			if !slices.Contains(literals, want) {
				t.Errorf("%s: producer %s/%s no longer contains %q; review wording and inventory", src.ID, src.Path, src.Symbol, want)
			}
		}
		if producer == nil {
			t.Fatalf("%s: original expression changed; inspect producer and examples", src.ID)
		}
		if call, ok := producer.(*ast.CallExpr); ok && threadDataCode(t, call.Fun) == "catalog.Render" {
			// Rendered from this catalog (#1961): the entry is the English
			// now, and the producer's tests pin it to the words before.
			if len(call.Args) == 0 || threadDataCode(t, call.Args[0]) != strconv.Quote(src.ID) {
				t.Errorf("%s: producer %s/%s renders another entry", src.ID, src.Path, src.Symbol)
			}
			continue
		}
		if config != nil {
			constants["config"] = config
		} else {
			delete(constants, "config")
		}
		ex := byID[src.ID]
		if got := threadDataSourceText(t, producer, constants, threadDataValues(ex)); got != ex.EN {
			t.Errorf("%s: English example %q differs from producer %q", src.ID, ex.EN, got)
		}
	}
	if len(ids) != 0 {
		t.Fatalf("entries without source inventory: %v", ids)
	}
}

// threadDataValues are an example's values as the producers' operands.
func threadDataValues(ex threadDataExample) map[string]string {
	values := map[string]string{}
	for k, v := range ex.Values {
		values[k] = v
	}
	values["sf.reason"] = ex.Values["reason"]
	values["sf.scope"] = ex.Values["scope"]
	values["refusal.Reason"] = ex.Values["reason"]
	values["err.Error()"] = ex.Values["reason"]
	return values
}

// threadDataRecordedSource checks an entry whose producer renders it from
// the catalog against the producer recorded before: the recorded
// expression and constants hold every recorded literal and give the
// English example. The chat's own tests check the text it delivers.
func threadDataRecordedSource(t *testing.T, src threadDataSource, ex threadDataExample) {
	t.Helper()
	if !regexp.MustCompile(`^#[0-9]+$`).MatchString(src.Catalog) {
		t.Fatalf("%s: catalog must name an issue", src.ID)
	}
	parse := func(code string) ast.Expr {
		e, err := parser.ParseExpr(code)
		if err != nil {
			t.Fatalf("%s: recorded expression: %v", src.ID, err)
		}
		return e
	}
	producer := parse(src.Expression)
	constants := map[string]ast.Expr{}
	nodes := []ast.Node{producer}
	for name, code := range src.Constants {
		constants[name] = parse(code)
		nodes = append(nodes, constants[name])
	}
	var literals []string
	for _, n := range nodes {
		ast.Inspect(n, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				literals = append(literals, s)
			}
			return true
		})
	}
	for _, want := range src.Literals {
		if !slices.Contains(literals, want) {
			t.Errorf("%s: recorded producer does not contain %q", src.ID, want)
		}
	}
	if got := threadDataSourceText(t, producer, constants, threadDataValues(ex)); got != ex.EN {
		t.Errorf("%s: English example %q differs from recorded producer %q", src.ID, ex.EN, got)
	}
}

func threadDataCode(t *testing.T, node ast.Node) string {
	t.Helper()
	var b bytes.Buffer
	if err := format.Node(&b, token.NewFileSet(), node); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// Evaluate only the producer's string concatenation, constants and preformatted
// operands. This never executes chat, driver, or agent code.
func threadDataSourceText(t *testing.T, expr ast.Expr, constants map[string]ast.Expr, values map[string]string) string {
	t.Helper()
	if value, ok := values[threadDataCode(t, expr)]; ok {
		return value
	}
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			value, err := strconv.Unquote(e.Value)
			if err != nil {
				t.Fatal(err)
			}
			return value
		}
	case *ast.Ident:
		if value, ok := constants[e.Name]; ok {
			return threadDataSourceText(t, value, constants, values)
		}
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			return threadDataSourceText(t, e.X, constants, values) + threadDataSourceText(t, e.Y, constants, values)
		}
	case *ast.CallExpr:
		// The caller supplies already formatted/verbatim strings.
		if threadDataCode(t, e.Fun) == "f.verbatim" && len(e.Args) == 1 {
			return threadDataSourceText(t, e.Args[0], constants, values)
		}
	}
	t.Fatalf("unsupported producer expression: %s", threadDataCode(t, expr))
	return ""
}

func TestThreadDataRejectsBrokenCatalog(t *testing.T) {
	changes := map[string]func([]threadDataEntry) []threadDataEntry{
		"missing Japanese":     func(e []threadDataEntry) []threadDataEntry { e[0].JA = ""; return e },
		"changed placeholder":  func(e []threadDataEntry) []threadDataEntry { e[5].JA = "{{.other}}"; return e },
		"missing field":        func(e []threadDataEntry) []threadDataEntry { e[5].JA = "エラー"; return e },
		"duplicate ID":         func(e []threadDataEntry) []threadDataEntry { return append(e, e[0]) },
		"missing params array": func(e []threadDataEntry) []threadDataEntry { e[0].Params = nil; return e },
		"duplicate param":      func(e []threadDataEntry) []threadDataEntry { e[5].Params = []string{"reason", "reason"}; return e },
		"function":             func(e []threadDataEntry) []threadDataEntry { e[5].JA = "{{printf \"%s\" .reason}}"; return e },
		"flow":                 func(e []threadDataEntry) []threadDataEntry { e[5].JA = "{{if .reason}}拒否{{end}}"; return e },
		"long button": func(e []threadDataEntry) []threadDataEntry {
			e[0].Kind = "button"
			e[0].JA = strings.Repeat("界", 76)
			return e
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			var entries []threadDataEntry
			threadDataRead(t, "data/thread.json", &entries)
			if err := threadDataValidate(change(entries)); err == nil {
				t.Fatal("accepted broken thread catalog")
			}
		})
	}
}
