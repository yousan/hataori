package textcatalog

// This family is validated with only the standard library, independently of
// the loader and sibling assets. Producer source is read, never executed.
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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"text/template"
	"unicode/utf8"
)

type fileCatalogRow struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

func fileReadJSON(t *testing.T, path string, out any) {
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
		t.Fatalf("%s: trailing JSON: %v", path, err)
	}
}

var fileFieldRE = regexp.MustCompile(`^[ \t\r\n]*\.([A-Za-z_][A-Za-z0-9_]*)[ \t\r\n]*$`)

func fileFields(body string) ([]string, error) {
	var fields []string
	for {
		_, action, found := strings.Cut(body, "{{")
		if !found {
			slices.Sort(fields)
			return fields, nil
		}
		inner, rest, closed := strings.Cut(action, "}}")
		m := fileFieldRE.FindStringSubmatch(inner)
		if !closed || m == nil {
			return nil, fmt.Errorf("only literal field substitutions are allowed")
		}
		if !slices.Contains(fields, m[1]) {
			fields = append(fields, m[1])
		}
		body = rest
	}
}

func fileValidate(rows []fileCatalogRow) error {
	want := map[string][]string{
		"file.place_unchecked":      {"name"},
		"file.outside_roots":        {"name"},
		"file.outside_confined_dir": {"name"},
		"file.over_size_limit":      {"limit", "name", "size"},
		"file.unreadable":           {"name"},
	}
	if len(rows) != len(want) {
		return fmt.Errorf("expected exactly five outgoing file refusal notices")
	}
	seen := map[string]bool{}
	for _, r := range rows {
		params, ok := want[r.ID]
		if !ok || seen[r.ID] {
			return fmt.Errorf("invalid or duplicate ID %q", r.ID)
		}
		seen[r.ID] = true
		declared := slices.Clone(r.Params)
		slices.Sort(declared)
		if r.Kind != "text" || !slices.Equal(declared, params) {
			return fmt.Errorf("%s: unexpected kind or parameters", r.ID)
		}
		for _, body := range []string{r.EN, r.JA} {
			if !utf8.ValidString(body) || strings.TrimSpace(body) == "" {
				return fmt.Errorf("%s: requires UTF-8 text in both languages", r.ID)
			}
			fields, err := fileFields(body)
			if err != nil || !slices.Equal(fields, params) {
				return fmt.Errorf("%s: invalid or mismatched fields", r.ID)
			}
		}
	}
	return nil
}

func TestFileCatalogValidation(t *testing.T) {
	var rows []fileCatalogRow
	fileReadJSON(t, "data/file.json", &rows)
	if err := fileValidate(rows); err != nil {
		t.Fatal(err)
	}
	changes := map[string]func(*fileCatalogRow){
		"missing Japanese": func(r *fileCatalogRow) { r.JA = "" },
		"blank Japanese":   func(r *fileCatalogRow) { r.JA = " \n" },
		"missing English":  func(r *fileCatalogRow) { r.EN = "" },
		"changed Japanese field": func(r *fileCatalogRow) {
			r.JA = strings.ReplaceAll(r.JA, "{{.name}}", "{{.renamed}}")
		},
		"changed English field": func(r *fileCatalogRow) {
			r.EN = strings.ReplaceAll(r.EN, "{{.name}}", "{{.renamed}}")
		},
		"dropped field": func(r *fileCatalogRow) { r.JA = strings.ReplaceAll(r.JA, "{{.name}}", "") },
		"null params":   func(r *fileCatalogRow) { r.Params = nil },
		"duplicate parameter": func(r *fileCatalogRow) {
			r.Params = append(slices.Clone(r.Params), r.Params[0])
		},
		"wrong kind":      func(r *fileCatalogRow) { r.Kind = "button" },
		"wrong family":    func(r *fileCatalogRow) { r.ID = "other.notice" },
		"function":        func(r *fileCatalogRow) { r.JA += `{{printf "%s" .name}}` },
		"control flow":    func(r *fileCatalogRow) { r.EN += `{{if .name}}x{{end}}` },
		"nested field":    func(r *fileCatalogRow) { r.JA += `{{.name.field}}` },
		"trimming action": func(r *fileCatalogRow) { r.EN += `{{- .name}}` },
	}
	for name, change := range changes {
		for i := range rows {
			t.Run(name+"/"+rows[i].ID, func(t *testing.T) {
				broken := slices.Clone(rows)
				change(&broken[i])
				if fileValidate(broken) == nil {
					t.Fatal("invalid catalog accepted")
				}
			})
		}
	}
	broken := slices.Clone(rows)
	broken[1] = rows[0]
	if fileValidate(broken) == nil {
		t.Fatal("duplicate ID accepted")
	}
	if fileValidate(rows[:3]) == nil {
		t.Fatal("missing notice accepted")
	}
}

func fileExpression(t *testing.T, expr ast.Expr) string {
	t.Helper()
	var b bytes.Buffer
	if err := format.Node(&b, token.NewFileSet(), expr); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// Select every outgoing notice in fileRows, including branches not yet known
// to the catalog, so producer additions or wording changes fail this inventory.
func fileProducerNotices(t *testing.T) map[string]ast.Expr {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "../files.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	notices := map[string]ast.Expr{}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "fileRows" {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 1 {
				return true
			}
			fun, ok := call.Fun.(*ast.Ident)
			if !ok || fun.Name != "append" {
				return true
			}
			dst, ok := call.Args[0].(*ast.Ident)
			if !ok || dst.Name != "notices" {
				return true
			}
			if len(call.Args) != 2 {
				t.Fatal("unexpected notices append")
			}
			expr := call.Args[1]
			key := fileExpression(t, expr)
			if notices[key] != nil {
				t.Fatal("duplicate producer notice")
			}
			notices[key] = expr
			return true
		})
	}
	return notices
}

// fileNoticeCall is the producer's call that renders one notice from this
// family, f.fileNotice(scope, id, english, values): the entry's ID, its
// English words as the fallback, and its parameters. Only the English words
// are evaluated here; fileNoticeArgs checks the ID and the parameters
// against the entry.
func fileNoticeCall(expr ast.Expr) (*ast.CallExpr, bool) {
	call, ok := expr.(*ast.CallExpr)
	if !ok {
		return nil, false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "fileNotice" || len(call.Args) != 4 {
		return nil, false
	}
	return call, true
}

// fileNoticeKeys are the keys of the producer's values map literal.
func fileNoticeKeys(t *testing.T, expr ast.Expr) []string {
	t.Helper()
	lit, ok := expr.(*ast.CompositeLit)
	if !ok {
		t.Fatalf("the producer's values are not a map literal: %s", fileExpression(t, expr))
	}
	if _, ok := lit.Type.(*ast.MapType); !ok {
		t.Fatalf("the producer's values are not a map: %s", fileExpression(t, expr))
	}
	var keys []string
	for _, elt := range lit.Elts {
		kv, ok := elt.(*ast.KeyValueExpr)
		if !ok {
			t.Fatalf("the producer's values are not keyed: %s", fileExpression(t, elt))
		}
		key, ok := kv.Key.(*ast.BasicLit)
		if !ok || key.Kind != token.STRING {
			t.Fatalf("the producer's values keys are not string literals: %s", fileExpression(t, kv.Key))
		}
		name, err := strconv.Unquote(key.Value)
		if err != nil {
			t.Fatalf("the producer's values keys are not strings: %s", key.Value)
		}
		keys = append(keys, name)
	}
	return keys
}

// fileNoticeArgs checks that the producer's call names the entry and supplies
// exactly the parameters the entry declares.
func fileNoticeArgs(t *testing.T, row fileCatalogRow, call *ast.CallExpr) {
	t.Helper()
	id, ok := call.Args[1].(*ast.BasicLit)
	if !ok || id.Kind != token.STRING {
		t.Fatalf("%s: the producer's entry ID is not a string literal", row.ID)
	}
	got, err := strconv.Unquote(id.Value)
	if err != nil || got != row.ID {
		t.Fatalf("%s: the producer's entry ID is %q", row.ID, got)
	}
	keys := fileNoticeKeys(t, call.Args[3])
	slices.Sort(keys)
	declared := slices.Clone(row.Params)
	slices.Sort(declared)
	if !slices.Equal(keys, declared) {
		t.Fatalf("%s: the producer supplies %v, the entry declares %v", row.ID, keys, declared)
	}
}

// Evaluate only the existing forms: the concatenation/Sprintf ones, and the
// catalog render call, whose English words are evaluated as before. File names
// and the two size() results are supplied as opaque strings, without
// path/size logic.
func fileProducerText(t *testing.T, expr ast.Expr, values map[string]string) string {
	t.Helper()
	key := map[string]string{"name": "name", "size(n)": "size", "size(lim.MaxFileBytes)": "limit"}[fileExpression(t, expr)]
	if key != "" {
		value, ok := values[key]
		if !ok {
			t.Fatalf("no value for %s", key)
		}
		return value
	}
	switch n := expr.(type) {
	case *ast.BasicLit:
		if n.Kind == token.STRING {
			value, err := strconv.Unquote(n.Value)
			if err == nil {
				return value
			}
		}
	case *ast.BinaryExpr:
		if n.Op == token.ADD {
			return fileProducerText(t, n.X, values) + fileProducerText(t, n.Y, values)
		}
	case *ast.CallExpr:
		if call, ok := fileNoticeCall(n); ok {
			return fileProducerText(t, call.Args[2], values) // the English words
		}
		if fileExpression(t, n.Fun) == "fmt.Sprintf" && len(n.Args) == 4 {
			return fmt.Sprintf(fileProducerText(t, n.Args[0], values), fileProducerText(t, n.Args[1], values), fileProducerText(t, n.Args[2], values), fileProducerText(t, n.Args[3], values))
		}
	}
	t.Fatalf("unrecognized producer expression %s", fileExpression(t, expr))
	return ""
}

func TestFileCatalogInventoryAndExamples(t *testing.T) {
	var rows []fileCatalogRow
	fileReadJSON(t, "data/file.json", &rows)
	if err := fileValidate(rows); err != nil {
		t.Fatal(err)
	}
	byID := map[string]fileCatalogRow{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	var inventory struct {
		InspectedSHA string `json:"inspected_sha"`
		File         string `json:"file"`
		Function     string `json:"function"`
		Entries      []struct {
			ID     string `json:"id"`
			Source string `json:"source"`
		} `json:"entries"`
		Parameters map[string]string `json:"parameters"`
		Exclusions []string          `json:"exclusions"`
	}
	fileReadJSON(t, "testdata/file/inventory.json", &inventory)
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(inventory.InspectedSHA) || inventory.File != "internal/chat/files.go" || inventory.Function != "(*FrontEnd).fileRows" || len(inventory.Exclusions) == 0 {
		t.Fatal("incomplete source inventory")
	}
	for _, name := range []string{"name", "size", "limit"} {
		if strings.TrimSpace(inventory.Parameters[name]) == "" {
			t.Fatalf("undocumented parameter %s", name)
		}
	}
	producer := fileProducerNotices(t)
	sources := map[string]ast.Expr{}
	for _, entry := range inventory.Entries {
		expr, err := parser.ParseExpr(entry.Source)
		if err != nil {
			t.Fatal(err)
		}
		key := fileExpression(t, expr)
		if _, ok := byID[entry.ID]; !ok || sources[entry.ID] != nil || producer[key] == nil {
			t.Fatalf("unknown, repeated or stale source for %s", entry.ID)
		}
		sources[entry.ID] = producer[key]
		if call, ok := fileNoticeCall(sources[entry.ID]); ok {
			fileNoticeArgs(t, byID[entry.ID], call)
		}
		delete(producer, key)
	}
	if len(sources) != len(rows) || len(producer) != 0 {
		t.Fatal("inventory does not cover exactly the producer notices")
	}
	var examples []struct {
		Name   string            `json:"name"`
		ID     string            `json:"id"`
		Params map[string]string `json:"params"`
		EN     string            `json:"en"`
		JA     string            `json:"ja"`
	}
	fileReadJSON(t, "testdata/file/examples.json", &examples)
	covered := map[string]bool{}
	for _, ex := range examples {
		t.Run(ex.Name, func(t *testing.T) {
			r, ok := byID[ex.ID]
			if !ok || covered[ex.Name] || len(ex.Params) != len(r.Params) {
				t.Fatal("unknown ID, repeated example or incorrect parameter count")
			}
			covered[ex.Name] = true
			for _, name := range r.Params {
				if _, ok := ex.Params[name]; !ok {
					t.Fatalf("missing parameter %s", name)
				}
			}
			for _, lang := range []struct{ name, body, want string }{{"en", r.EN, ex.EN}, {"ja", r.JA, ex.JA}} {
				tmpl, err := template.New(ex.ID).Option("missingkey=error").Parse(lang.body)
				if err != nil {
					t.Fatal(err)
				}
				var b bytes.Buffer
				if err := tmpl.Execute(&b, ex.Params); err != nil {
					t.Fatal(err)
				}
				got := b.String()
				if got != lang.want {
					t.Fatalf("%s bytes differ: got %q, want %q", lang.name, got, lang.want)
				}
				if lang.name == "en" && got != fileProducerText(t, sources[ex.ID], ex.Params) {
					t.Fatalf("English differs from fileRows: %q", got)
				}
				for _, value := range ex.Params {
					if !strings.Contains(got, value) {
						t.Fatalf("%s did not preserve parameter %q literally", lang.name, value)
					}
				}
			}
		})
	}
	for id := range byID {
		for _, kind := range []string{"ordinary", "opaque"} {
			if !covered[id+"."+kind] {
				t.Errorf("missing %s %s example", id, kind)
			}
		}
	}
}
