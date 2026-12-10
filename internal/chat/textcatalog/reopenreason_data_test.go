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
	"io/fs"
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

// This family can be tested as a single file, without the loader or siblings.
type reopenReasonEntry struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

type reopenReasonExample struct {
	ID     string            `json:"id"`
	Values map[string]string `json:"values"`
	EN     string            `json:"en"`
	JA     string            `json:"ja"`
}

type reopenReasonSite struct {
	ID string `json:"id"`
	// Code is the stable code the site sets on the refusal: the ID's suffix,
	// and the key of the chat's mapping to the entry.
	Code       string            `json:"code"`
	Case       string            `json:"case"`
	Path       string            `json:"path"`
	Function   string            `json:"function"`
	Expression string            `json:"expression"`
	Literals   []string          `json:"literals"`
	Operands   map[string]string `json:"operands"`
}

type reopenReasonExclusion struct {
	Path       string `json:"path"`
	Function   string `json:"function"`
	Expression string `json:"expression"`
	Why        string `json:"why"`
}

// reopenReasonFallback is an entry no producer's words came from: the chat
// shows it for a refusal it cannot map, so it has no English-byte oracle.
type reopenReasonFallback struct {
	ID        string `json:"id"`
	Consumers []struct {
		Path       string `json:"path"`
		Function   string `json:"function"`
		Expression string `json:"expression"`
	} `json:"consumers"`
	Why string `json:"why"`
}

type reopenReasonInventory struct {
	SHA      string `json:"sha"`
	Consumer struct {
		Path       string `json:"path"`
		Function   string `json:"function"`
		Expression string `json:"expression"`
		Wrapper    string `json:"wrapper"`
	} `json:"consumer"`
	Sites      []reopenReasonSite      `json:"sites"`
	Exclusions []reopenReasonExclusion `json:"exclusions"`
	Fallbacks  []reopenReasonFallback  `json:"fallbacks"`
}

const reopenReasonRoot = "../../../"

func reopenReasonRead(t *testing.T, path string, dst any) {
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

func reopenReasonLoad(t *testing.T) ([]reopenReasonEntry, []reopenReasonExample, reopenReasonInventory) {
	t.Helper()
	var entries []reopenReasonEntry
	reopenReasonRead(t, "data/reopenreason.json", &entries)
	var examples []reopenReasonExample
	reopenReasonRead(t, "testdata/reopenreason/examples.json", &examples)
	var inv reopenReasonInventory
	reopenReasonRead(t, "testdata/reopenreason/inventory.json", &inv)
	return entries, examples, inv
}

var reopenReasonField = regexp.MustCompile(`\{\{\.[A-Za-z_][A-Za-z0-9_]*\}\}`)
var reopenReasonName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func reopenReasonValidate(entries []reopenReasonEntry) error {
	if len(entries) == 0 {
		return fmt.Errorf("empty reopen reason catalog")
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if !strings.HasPrefix(e.ID, "reopenreason.") || e.ID == "reopenreason." || seen[e.ID] {
			return fmt.Errorf("invalid or duplicate ID %q", e.ID)
		}
		seen[e.ID] = true
		// A reason is a fragment of a chat message, after the wrapper of
		// thread.reopen.refused. No entry is a button label.
		if e.Kind != "text" {
			return fmt.Errorf("%s: a refusal reason is text", e.ID)
		}
		if e.Params == nil {
			return fmt.Errorf("%s: params must be an array", e.ID)
		}
		declared := map[string]bool{}
		for _, p := range e.Params {
			if !reopenReasonName.MatchString(p) || declared[p] {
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
			literal := reopenReasonField.ReplaceAllString(text, "")
			if strings.Contains(literal, "{{") || strings.Contains(literal, "}}") {
				return fmt.Errorf("%s: only literal text and plain fields are allowed", e.ID)
			}
			fields := map[string]bool{}
			for _, field := range reopenReasonField.FindAllString(text, -1) {
				fields[field[3:len(field)-2]] = true
			}
			if !reflect.DeepEqual(fields, declared) {
				return fmt.Errorf("%s: template and declared parameters differ", e.ID)
			}
			// The reason follows "Not reopened: " on one line.
			if strings.ContainsAny(text, "\r\n") {
				return fmt.Errorf("%s: a refusal reason is one line", e.ID)
			}
		}
	}
	return nil
}

func reopenReasonRender(t *testing.T, text string, values map[string]string) string {
	t.Helper()
	tmpl, err := template.New("reopenreason").Option("missingkey=error").Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, values); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestReopenReasonDataExamples(t *testing.T) {
	entries, examples, _ := reopenReasonLoad(t)
	if err := reopenReasonValidate(entries); err != nil {
		t.Fatal(err)
	}
	byID := map[string]reopenReasonEntry{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	covered := map[string]bool{}
	for i, ex := range examples {
		t.Run(fmt.Sprintf("%s#%d", ex.ID, i), func(t *testing.T) {
			e, ok := byID[ex.ID]
			if !ok {
				t.Fatal("unknown example")
			}
			covered[ex.ID] = true
			if ex.Values == nil || len(ex.Values) != len(e.Params) {
				t.Fatal("example must supply exactly the declared parameters")
			}
			for _, lang := range []struct{ text, want string }{{e.EN, ex.EN}, {e.JA, ex.JA}} {
				if got := reopenReasonRender(t, lang.text, ex.Values); got != lang.want {
					t.Errorf("rendered bytes = %q, want %q", got, lang.want)
				}
				// Check every placeholder independently with values that would
				// change if escaped, translated or evaluated a second time.
				for _, p := range e.Params {
					for _, value := range []string{"", "日本語 \"quoted\"\n\t<&>", "{{.thread}} {{printf \"%s\" .detail}}"} {
						values := map[string]string{}
						for _, name := range e.Params {
							values[name] = ex.Values[name]
						}
						values[p] = value
						// A single regex pass is an independent literal oracle;
						// supplied strings are never parsed as templates.
						want := reopenReasonField.ReplaceAllStringFunc(lang.text, func(field string) string {
							return values[field[3:len(field)-2]]
						})
						if got := reopenReasonRender(t, lang.text, values); got != want {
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
	// The cases the issue names explicitly.
	for _, id := range []string{"reopenreason.occupied", "reopenreason.other_supervisor", "reopenreason.personal_gone", "reopenreason.restore_failed"} {
		if !covered[id] {
			t.Errorf("missing required example %s", id)
		}
	}
}

// A producer site: one reason a reopen refusal is constructed with.
type reopenReasonFound struct {
	path, function, expression string
	expr                       ast.Expr
	// lit is the refusal the reason is built in; nil for a reason passed
	// to a refuse closure that builds the refusal itself, which sets no code.
	lit *ast.CompositeLit
}

func (f reopenReasonFound) key() string { return f.path + " " + f.function + " " + f.expression }

func reopenReasonCode(t *testing.T, node ast.Node) string {
	t.Helper()
	var b bytes.Buffer
	if err := format.Node(&b, token.NewFileSet(), node); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// reopenReasonProducers finds, in every non-test Go file of the repository,
// each reason a *control.ReopenRefused is built with, and each first argument
// of a call to a function-local refuse closure that builds one. It parses
// source only; no runtime code is executed or imported.
func reopenReasonProducers(t *testing.T) []reopenReasonFound {
	t.Helper()
	var found []reopenReasonFound
	isRefused := func(lit *ast.CompositeLit) bool {
		if lit.Type == nil {
			return false // an element of an outer literal
		}
		code := reopenReasonCode(t, lit.Type)
		return code == "control.ReopenRefused" || code == "ReopenRefused"
	}
	for _, dir := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(reopenReasonRoot+dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == "testdata" {
				return filepath.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			rel := filepath.ToSlash(strings.TrimPrefix(path, reopenReasonRoot))
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				// A local closure named refuse whose body builds a refusal.
				closure := false
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					a, ok := n.(*ast.AssignStmt)
					if !ok || len(a.Lhs) != 1 || len(a.Rhs) != 1 || reopenReasonCode(t, a.Lhs[0]) != "refuse" {
						return true
					}
					if lit, ok := a.Rhs[0].(*ast.FuncLit); ok {
						ast.Inspect(lit, func(n ast.Node) bool {
							if c, ok := n.(*ast.CompositeLit); ok && isRefused(c) {
								closure = true
							}
							return true
						})
					}
					return true
				})
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					var reason ast.Expr
					var refusal *ast.CompositeLit
					switch x := n.(type) {
					case *ast.CompositeLit:
						if !isRefused(x) {
							return true
						}
						refusal = x
						for _, elt := range x.Elts {
							if kv, ok := elt.(*ast.KeyValueExpr); ok && reopenReasonCode(t, kv.Key) == "Reason" {
								reason = kv.Value
							}
						}
						if reason == nil {
							t.Errorf("%s %s: a refusal without a Reason", rel, fn.Name.Name)
							return true
						}
					case *ast.CallExpr:
						if !closure || reopenReasonCode(t, x.Fun) != "refuse" || len(x.Args) == 0 {
							return true
						}
						reason = x.Args[0]
					default:
						return true
					}
					found = append(found, reopenReasonFound{rel, fn.Name.Name, reopenReasonCode(t, reason), reason, refusal})
					return true
				})
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return found
}

// reopenReasonSourceText evaluates only a reason's string literals,
// concatenation, fmt.Sprintf with %s/%d, and the operands the inventory maps
// to already formatted parameter values.
func reopenReasonSourceText(t *testing.T, expr ast.Expr, operands map[string]string, values map[string]string) (string, error) {
	t.Helper()
	if param, ok := operands[reopenReasonCode(t, expr)]; ok {
		v, ok := values[param]
		if !ok {
			return "", fmt.Errorf("no example value for %s", param)
		}
		return v, nil
	}
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			return strconv.Unquote(e.Value)
		}
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			x, err := reopenReasonSourceText(t, e.X, operands, values)
			if err != nil {
				return "", err
			}
			y, err := reopenReasonSourceText(t, e.Y, operands, values)
			return x + y, err
		}
	case *ast.CallExpr:
		if reopenReasonCode(t, e.Fun) == "fmt.Sprintf" && len(e.Args) >= 1 {
			lit, ok := e.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				break
			}
			layout, err := strconv.Unquote(lit.Value)
			if err != nil {
				return "", err
			}
			verbs := regexp.MustCompile(`%.`).FindAllString(layout, -1)
			if len(verbs) != len(e.Args)-1 {
				return "", fmt.Errorf("verb count differs in %s", reopenReasonCode(t, e))
			}
			parts := regexp.MustCompile(`%.`).Split(layout, -1)
			out := parts[0]
			for i, verb := range verbs {
				if verb != "%s" && verb != "%d" {
					return "", fmt.Errorf("unsupported verb %s", verb)
				}
				arg, err := reopenReasonSourceText(t, e.Args[i+1], operands, values)
				if err != nil {
					return "", err
				}
				out += arg + parts[i+1]
			}
			return out, nil
		}
	}
	return "", fmt.Errorf("unsupported producer expression: %s", reopenReasonCode(t, expr))
}

// reopenReasonCompare checks every current producer site against the
// inventory, in both directions, and every site's English output against the
// examples and the catalog. It returns the first difference.
func reopenReasonCompare(t *testing.T, entries []reopenReasonEntry, examples []reopenReasonExample, inv reopenReasonInventory, found []reopenReasonFound) error {
	t.Helper()
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(inv.SHA) {
		return fmt.Errorf("inventory needs the inspected commit")
	}
	byID := map[string]reopenReasonEntry{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	// Both lists are multisets: one reason may be built at several sites.
	listed := map[string]int{}
	for _, s := range inv.Sites {
		if _, ok := byID[s.ID]; !ok || len(s.Literals) == 0 || (s.Case != "local" && s.Case != "delegated") {
			return fmt.Errorf("unknown ID or incomplete site: %+v", s)
		}
		listed[s.Path+" "+s.Function+" "+s.Expression]++
	}
	for _, x := range inv.Exclusions {
		if strings.TrimSpace(x.Why) == "" {
			return fmt.Errorf("exclusion without a reason: %+v", x)
		}
		listed[x.Path+" "+x.Function+" "+x.Expression]++
	}
	current := map[string]int{}
	exprs := map[string]ast.Expr{}
	for _, f := range found {
		current[f.key()]++
		exprs[f.key()] = f.expr
	}
	for k, n := range current {
		if listed[k] != n {
			return fmt.Errorf("current producer site %q occurs %d times, inventory lists %d: inventory it or exclude it", k, n, listed[k])
		}
	}
	for k, n := range listed {
		if current[k] != n {
			return fmt.Errorf("inventory lists %q %d times, the source has %d: review wording and inventory", k, n, current[k])
		}
	}
	covered := map[string]bool{}
	for _, s := range inv.Sites {
		covered[s.ID] = true
		e := byID[s.ID]
		expr := exprs[s.Path+" "+s.Function+" "+s.Expression]
		var lits []string
		ast.Inspect(expr, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				v, _ := strconv.Unquote(lit.Value)
				lits = append(lits, v)
			}
			return true
		})
		if !slices.Equal(lits, s.Literals) {
			return fmt.Errorf("%s: literals %q differ from source %q", s.ID, s.Literals, lits)
		}
		params := map[string]bool{}
		for _, p := range s.Operands {
			params[p] = true
		}
		declared := map[string]bool{}
		for _, p := range e.Params {
			declared[p] = true
		}
		if !reflect.DeepEqual(params, declared) {
			return fmt.Errorf("%s: source operands %v differ from parameters %v", s.ID, s.Operands, e.Params)
		}
		for _, ex := range examples {
			if ex.ID != s.ID {
				continue
			}
			got, err := reopenReasonSourceText(t, expr, s.Operands, ex.Values)
			if err != nil {
				return fmt.Errorf("%s: %v", s.ID, err)
			}
			if got != ex.EN {
				return fmt.Errorf("%s: English example %q differs from producer %q", s.ID, ex.EN, got)
			}
			// The catalog's English is the producer's, independent of the example.
			want := reopenReasonField.ReplaceAllStringFunc(e.EN, func(field string) string {
				return ex.Values[field[3:len(field)-2]]
			})
			if got != want {
				return fmt.Errorf("%s: catalog English %q differs from producer %q", s.ID, want, got)
			}
		}
	}
	for _, fb := range inv.Fallbacks {
		e, ok := byID[fb.ID]
		if !ok || covered[fb.ID] || len(e.Params) != 0 || strings.TrimSpace(fb.Why) == "" || len(fb.Consumers) == 0 {
			return fmt.Errorf("invalid fallback row %s", fb.ID)
		}
		covered[fb.ID] = true
	}
	if len(covered) != len(entries) {
		return fmt.Errorf("entries without a producer site")
	}
	return reopenReasonCodes(t, byID, inv, found)
}

// reopenReasonCodes checks that every producer site sets its inventory code,
// the ID's suffix, and exactly the entry's parameters, each built from the
// operand the inventory binds to it; and that the chat maps exactly these
// codes to their entries.
func reopenReasonCodes(t *testing.T, byID map[string]reopenReasonEntry, inv reopenReasonInventory, found []reopenReasonFound) error {
	t.Helper()
	sites := map[string]reopenReasonSite{}
	codes := map[string]string{}
	for _, s := range inv.Sites {
		if s.Code == "" || s.ID != "reopenreason."+s.Code {
			return fmt.Errorf("%s: code %q does not name its entry", s.ID, s.Code)
		}
		// Sites with one expression are one reason: they share an ID.
		sites[s.Path+" "+s.Function+" "+s.Expression] = s
		codes[s.Code] = s.ID
	}
	for _, f := range found {
		s, ok := sites[f.key()]
		if !ok {
			continue // an exclusion
		}
		if f.lit == nil {
			return fmt.Errorf("%s: %s %s sets no code", s.ID, f.function, f.expression)
		}
		var code, params ast.Expr
		for _, elt := range f.lit.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				switch reopenReasonCode(t, kv.Key) {
				case "Code":
					code = kv.Value
				case "Params":
					params = kv.Value
				}
			}
		}
		if code == nil || reopenReasonCode(t, code) != strconv.Quote(s.Code) {
			return fmt.Errorf("%s: %s %s does not set code %q", s.ID, f.function, f.expression, s.Code)
		}
		bound := map[string]string{}
		for operand, param := range s.Operands {
			bound[param] = operand
		}
		got := map[string]bool{}
		if params != nil {
			lit, ok := params.(*ast.CompositeLit)
			if !ok || reopenReasonCode(t, lit.Type) != "map[string]string" {
				return fmt.Errorf("%s: parameters are not a literal map", s.ID)
			}
			for _, elt := range lit.Elts {
				kv, ok := elt.(*ast.KeyValueExpr)
				if !ok {
					return fmt.Errorf("%s: parameters are not a literal map", s.ID)
				}
				name, err := strconv.Unquote(reopenReasonCode(t, kv.Key))
				operand, declared := bound[name]
				if err != nil || !declared || got[name] {
					return fmt.Errorf("%s: parameter %s is not the entry's", s.ID, reopenReasonCode(t, kv.Key))
				}
				got[name] = true
				// The value is the operand the English formats, as it is or
				// converted to a string.
				uses := false
				ast.Inspect(kv.Value, func(n ast.Node) bool {
					if e, ok := n.(ast.Expr); ok && reopenReasonCode(t, e) == operand {
						uses = true
					}
					return !uses
				})
				if !uses {
					return fmt.Errorf("%s: parameter %s is not built from %s", s.ID, name, operand)
				}
			}
		}
		if len(got) != len(byID[s.ID].Params) {
			return fmt.Errorf("%s: %s %s sets parameters %v, the entry declares %v", s.ID, f.function, f.expression, got, byID[s.ID].Params)
		}
	}
	mapped, err := reopenReasonChatCodes(t)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(mapped, codes) {
		return fmt.Errorf("chat maps reopen codes %v; producers set %v", mapped, codes)
	}
	return nil
}

// reopenReasonChatCodes reads the chat's mapping of reopen codes to entries,
// the map literal reopenReasonIDs.
func reopenReasonChatCodes(t *testing.T) (map[string]string, error) {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), reopenReasonRoot+"internal/chat/reopen_reason.go", nil, 0)
	if err != nil {
		return nil, err
	}
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			v := spec.(*ast.ValueSpec)
			if len(v.Names) != 1 || v.Names[0].Name != "reopenReasonIDs" || len(v.Values) != 1 {
				continue
			}
			lit, ok := v.Values[0].(*ast.CompositeLit)
			if !ok {
				return nil, fmt.Errorf("reopenReasonIDs is not a map literal")
			}
			m := map[string]string{}
			for _, el := range lit.Elts {
				kv, ok := el.(*ast.KeyValueExpr)
				if !ok {
					return nil, fmt.Errorf("reopenReasonIDs is not a map literal")
				}
				k, err1 := strconv.Unquote(reopenReasonCode(t, kv.Key))
				id, err2 := strconv.Unquote(reopenReasonCode(t, kv.Value))
				if err1 != nil || err2 != nil {
					return nil, fmt.Errorf("reopenReasonIDs holds a value that is not a literal")
				}
				m[k] = id
			}
			return m, nil
		}
	}
	return nil, fmt.Errorf("reopenReasonIDs disappeared")
}

// Check the inventory against the actual producers without importing
// runtime core or chat code. Examples are application-owned wording, not
// service or agent captures.
func TestReopenReasonDataSourceInventory(t *testing.T) {
	entries, examples, inv := reopenReasonLoad(t)
	found := reopenReasonProducers(t)
	if err := reopenReasonCompare(t, entries, examples, inv, found); err != nil {
		t.Fatal(err)
	}
	// The consumer still wraps the reason as thread.reopen.refused does.
	f, err := parser.ParseFile(token.NewFileSet(), reopenReasonRoot+inv.Consumer.Path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	consumed := false
	for _, decl := range f.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == inv.Consumer.Function {
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if e, ok := n.(ast.Expr); ok && reopenReasonCode(t, e) == inv.Consumer.Expression {
					consumed = true
				}
				return true
			})
		}
	}
	if !consumed {
		t.Fatalf("consumer %s %s no longer shows %s; review the wrapper", inv.Consumer.Path, inv.Consumer.Function, inv.Consumer.Expression)
	}
	for _, fb := range inv.Fallbacks {
		for _, c := range fb.Consumers {
			f, err := parser.ParseFile(token.NewFileSet(), reopenReasonRoot+c.Path, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			shown := false
			for _, decl := range f.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == c.Function {
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						if e, ok := n.(ast.Expr); ok && reopenReasonCode(t, e) == c.Expression {
							shown = true
						}
						return true
					})
				}
			}
			if !shown {
				t.Fatalf("fallback %s: %s %s no longer shows %s", fb.ID, c.Path, c.Function, c.Expression)
			}
		}
	}
}

func TestReopenReasonDataDetectsDrift(t *testing.T) {
	changes := map[string]func([]reopenReasonEntry, []reopenReasonExample, *reopenReasonInventory, []reopenReasonFound) []reopenReasonFound{
		"new producer site": func(_ []reopenReasonEntry, _ []reopenReasonExample, _ *reopenReasonInventory, f []reopenReasonFound) []reopenReasonFound {
			return append(f, reopenReasonFound{"internal/core/reopen.go", "reopen", `"a new reason"`, &ast.BasicLit{Kind: token.STRING, Value: `"a new reason"`}, nil})
		},
		"removed producer site": func(_ []reopenReasonEntry, _ []reopenReasonExample, _ *reopenReasonInventory, f []reopenReasonFound) []reopenReasonFound {
			return f[1:]
		},
		"changed English baseline": func(e []reopenReasonEntry, _ []reopenReasonExample, _ *reopenReasonInventory, f []reopenReasonFound) []reopenReasonFound {
			for i := range e {
				if e[i].ID == "reopenreason.occupied" {
					e[i].EN = strings.TrimSuffix(e[i].EN, "overwritten") + "overwritten."
				}
			}
			return f
		},
		"changed English parameter": func(e []reopenReasonEntry, _ []reopenReasonExample, _ *reopenReasonInventory, f []reopenReasonFound) []reopenReasonFound {
			for i := range e {
				if e[i].ID == "reopenreason.restore_failed" {
					e[i].EN = "its directory could not be taken back from trash:{{.detail}}"
				}
			}
			return f
		},
		"changed English example": func(_ []reopenReasonEntry, ex []reopenReasonExample, _ *reopenReasonInventory, f []reopenReasonFound) []reopenReasonFound {
			ex[0].EN += " "
			return f
		},
		"added exclusion": func(_ []reopenReasonEntry, _ []reopenReasonExample, inv *reopenReasonInventory, f []reopenReasonFound) []reopenReasonFound {
			inv.Exclusions = append(inv.Exclusions, reopenReasonExclusion{"internal/core/reopen.go", "reopen", "reason", "gone"})
			return f
		},
		"wrong code": func(_ []reopenReasonEntry, _ []reopenReasonExample, inv *reopenReasonInventory, f []reopenReasonFound) []reopenReasonFound {
			inv.Sites[0].Code = "changed"
			return f
		},
		"site without a code": func(_ []reopenReasonEntry, _ []reopenReasonExample, _ *reopenReasonInventory, f []reopenReasonFound) []reopenReasonFound {
			return reopenReasonEditLit(t, f, "reopenreason.occupied", func(lit *ast.CompositeLit) {
				lit.Elts = slices.DeleteFunc(lit.Elts, func(e ast.Expr) bool { return reopenReasonCode(t, e.(*ast.KeyValueExpr).Key) == "Code" })
			})
		},
		"site without its parameters": func(_ []reopenReasonEntry, _ []reopenReasonExample, _ *reopenReasonInventory, f []reopenReasonFound) []reopenReasonFound {
			return reopenReasonEditLit(t, f, "reopenreason.not_closed", func(lit *ast.CompositeLit) {
				lit.Elts = slices.DeleteFunc(lit.Elts, func(e ast.Expr) bool { return reopenReasonCode(t, e.(*ast.KeyValueExpr).Key) == "Params" })
			})
		},
		"parameter from another operand": func(_ []reopenReasonEntry, _ []reopenReasonExample, _ *reopenReasonInventory, f []reopenReasonFound) []reopenReasonFound {
			return reopenReasonEditLit(t, f, "reopenreason.restore_failed", func(lit *ast.CompositeLit) {
				for _, e := range lit.Elts {
					if kv := e.(*ast.KeyValueExpr); reopenReasonCode(t, kv.Key) == "Params" {
						kv.Value.(*ast.CompositeLit).Elts[0].(*ast.KeyValueExpr).Value = ast.NewIdent("other")
					}
				}
			})
		},
		"missing fallback": func(_ []reopenReasonEntry, _ []reopenReasonExample, inv *reopenReasonInventory, f []reopenReasonFound) []reopenReasonFound {
			inv.Fallbacks = nil
			return f
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			entries, examples, inv := reopenReasonLoad(t)
			found := change(entries, examples, &inv, reopenReasonProducers(t))
			if err := reopenReasonCompare(t, entries, examples, inv, found); err == nil {
				t.Fatal("accepted a catalog or inventory that differs from the source")
			}
		})
	}
}

// reopenReasonEditLit returns found with a copy of the refusal literal of the
// first site that builds reason id, changed by edit.
func reopenReasonEditLit(t *testing.T, found []reopenReasonFound, id string, edit func(*ast.CompositeLit)) []reopenReasonFound {
	t.Helper()
	_, _, inv := reopenReasonLoad(t)
	for _, s := range inv.Sites {
		if s.ID != id {
			continue
		}
		for i, f := range found {
			if f.key() == s.Path+" "+s.Function+" "+s.Expression && f.lit != nil {
				// Parse the literal again: the scan's tree is not shared.
				expr, err := parser.ParseExpr(reopenReasonCode(t, f.lit))
				if err != nil {
					t.Fatal(err)
				}
				lit := expr.(*ast.CompositeLit)
				edit(lit)
				out := slices.Clone(found)
				out[i].lit = lit
				return out
			}
		}
	}
	t.Fatalf("no refusal literal builds %s", id)
	return nil
}

func TestReopenReasonDataRejectsBrokenCatalog(t *testing.T) {
	param := func(e []reopenReasonEntry) int {
		for i := range e {
			if len(e[i].Params) == 1 {
				return i
			}
		}
		return -1
	}
	changes := map[string]func([]reopenReasonEntry) []reopenReasonEntry{
		"missing Japanese":     func(e []reopenReasonEntry) []reopenReasonEntry { e[0].JA = ""; return e },
		"blank Japanese":       func(e []reopenReasonEntry) []reopenReasonEntry { e[0].JA = " "; return e },
		"missing English":      func(e []reopenReasonEntry) []reopenReasonEntry { e[1].EN = ""; return e },
		"changed placeholder":  func(e []reopenReasonEntry) []reopenReasonEntry { e[param(e)].JA = "{{.other}}"; return e },
		"missing field":        func(e []reopenReasonEntry) []reopenReasonEntry { e[param(e)].JA = "エラー"; return e },
		"extra field":          func(e []reopenReasonEntry) []reopenReasonEntry { e[0].JA += "{{.detail}}"; return e },
		"duplicate ID":         func(e []reopenReasonEntry) []reopenReasonEntry { return append(e, e[0]) },
		"foreign prefix":       func(e []reopenReasonEntry) []reopenReasonEntry { e[0].ID = "thread.reopen.x"; return e },
		"missing params array": func(e []reopenReasonEntry) []reopenReasonEntry { e[1].Params = nil; return e },
		"duplicate param": func(e []reopenReasonEntry) []reopenReasonEntry {
			i := param(e)
			e[i].Params = append(e[i].Params, e[i].Params[0])
			return e
		},
		"function": func(e []reopenReasonEntry) []reopenReasonEntry {
			e[param(e)].JA = "{{printf \"%s\" .detail}}"
			return e
		},
		"flow": func(e []reopenReasonEntry) []reopenReasonEntry {
			e[param(e)].JA = "{{if .detail}}拒否{{end}}"
			return e
		},
		"button":     func(e []reopenReasonEntry) []reopenReasonEntry { e[0].Kind = "button"; return e },
		"two lines":  func(e []reopenReasonEntry) []reopenReasonEntry { e[1].JA = "一行目\n二行目"; return e },
		"empty file": func(e []reopenReasonEntry) []reopenReasonEntry { return nil },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			var entries []reopenReasonEntry
			reopenReasonRead(t, "data/reopenreason.json", &entries)
			if err := reopenReasonValidate(change(entries)); err == nil {
				t.Fatal("accepted broken reopen reason catalog")
			}
		})
	}
}
