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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"text/template"
	"unicode/utf8"
)

// This family is tested with the standard library and its own files only:
// no loader, sibling family, producer package or chat driver is imported.
type attachmentReasonEntry struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

type attachmentReasonExample struct {
	ID      string            `json:"id"`
	Outcome string            `json:"outcome"`
	Values  map[string]string `json:"values"`
	EN      string            `json:"en"`
	JA      string            `json:"ja"`
}

type attachmentReasonRecord struct {
	ID          string `json:"id,omitempty"`
	Outcome     string `json:"outcome"`
	Path        string `json:"path"`
	Symbol      string `json:"symbol"`
	SHA         string `json:"sha"`
	Format      string `json:"format"`
	Literal     string `json:"literal"`
	Occurrences int    `json:"occurrences"`
	Consumer    string `json:"consumer,omitempty"`
	Excluded    string `json:"excluded,omitempty"`
}

// attachmentReasonFallback is an entry no producer's words came from: the
// consumer shows it in place of a reason it cannot name. Symbol, in Path,
// must name its ID.
type attachmentReasonFallback struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Symbol string `json:"symbol"`
	Why    string `json:"why"`
}

type attachmentReasonInventory struct {
	SHA        string                     `json:"sha"`
	Entries    []attachmentReasonRecord   `json:"entries"`
	Exclusions []attachmentReasonRecord   `json:"exclusions"`
	Fallbacks  []attachmentReasonFallback `json:"fallbacks"`
}

const attachmentReasonRoot = "../../../"

// The producers of every incoming-attachment reason and refusal. Each branch
// they contain must be inventoried as an entry or an explicit exclusion.
var attachmentReasonProducers = []string{
	"internal/core/attachments.go",
	"internal/attachments/attachments.go",
	"internal/attachments/copies.go",
	"internal/attachments/new_session.go",
	"internal/attachments/rollback.go",
}

func attachmentReasonRead(t *testing.T, path string, dst any) {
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
		t.Fatalf("%s: %v", path, err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		t.Fatalf("%s: trailing JSON: %v", path, err)
	}
}

func attachmentReasonLoad(t *testing.T) ([]attachmentReasonEntry, []attachmentReasonExample, attachmentReasonInventory) {
	t.Helper()
	var entries []attachmentReasonEntry
	attachmentReasonRead(t, "data/attachmentreason.json", &entries)
	var examples []attachmentReasonExample
	attachmentReasonRead(t, "testdata/attachmentreason/examples.json", &examples)
	var inv attachmentReasonInventory
	attachmentReasonRead(t, "testdata/attachmentreason/inventory.json", &inv)
	return entries, examples, inv
}

var attachmentReasonField = regexp.MustCompile(`\{\{\.[A-Za-z_][A-Za-z0-9_]*\}\}`)
var attachmentReasonName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// attachmentReasonValidate checks the schema, both languages and parameters.
func attachmentReasonValidate(entries []attachmentReasonEntry) error {
	if len(entries) == 0 {
		return fmt.Errorf("empty attachmentreason catalog")
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if !strings.HasPrefix(e.ID, "attachmentreason.") || e.ID == "attachmentreason." || seen[e.ID] {
			return fmt.Errorf("invalid or duplicate ID %q", e.ID)
		}
		seen[e.ID] = true
		// Reasons are message text. The family has no button or command
		// description labels, so no driver label limit applies to it.
		if e.Kind != "text" {
			return fmt.Errorf("%s: reasons are text, not labels", e.ID)
		}
		if e.Params == nil {
			return fmt.Errorf("%s: params must be an array", e.ID)
		}
		declared := map[string]bool{}
		for _, p := range e.Params {
			if !attachmentReasonName.MatchString(p) || declared[p] {
				return fmt.Errorf("%s: invalid or duplicate parameter", e.ID)
			}
			declared[p] = true
		}
		for _, text := range []string{e.EN, e.JA} {
			if !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
				return fmt.Errorf("%s: both languages must be nonempty UTF-8", e.ID)
			}
			literal := attachmentReasonField.ReplaceAllString(text, "")
			if strings.Contains(literal, "{{") || strings.Contains(literal, "}}") {
				return fmt.Errorf("%s: only literal text and plain fields are allowed", e.ID)
			}
			fields := map[string]bool{}
			for _, f := range attachmentReasonField.FindAllString(text, -1) {
				fields[f[3:len(f)-2]] = true
			}
			if len(fields) != len(declared) {
				return fmt.Errorf("%s: template and declared parameters differ", e.ID)
			}
			for f := range fields {
				if !declared[f] {
					return fmt.Errorf("%s: template and declared parameters differ", e.ID)
				}
			}
		}
	}
	return nil
}

func attachmentReasonRender(text string, values map[string]string) (string, error) {
	tmpl, err := template.New("attachmentreason").Option("missingkey=error").Parse(text)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, values); err != nil {
		return "", err
	}
	return out.String(), nil
}

// attachmentReasonOutcome is the outcome an ID's group stands for: a skipped
// file (the rest of the input is delivered), an entirely refused input, or
// the generic reason, which states neither.
func attachmentReasonOutcome(id string) string {
	switch {
	case id == "attachmentreason.unknown":
		return "unknown"
	case strings.HasPrefix(id, "attachmentreason.skip."):
		return "skipped"
	case strings.HasPrefix(id, "attachmentreason.refused."):
		return "refused"
	}
	return ""
}

// attachmentReasonCheck compares the catalog with its exact bilingual examples
// and its source inventory. Baselines are the inventoried source literals.
func attachmentReasonCheck(entries []attachmentReasonEntry, examples []attachmentReasonExample, inv attachmentReasonInventory) error {
	if err := attachmentReasonValidate(entries); err != nil {
		return err
	}
	byID := map[string]attachmentReasonEntry{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	covered := map[string]bool{}
	for _, ex := range examples {
		e, ok := byID[ex.ID]
		if !ok || covered[ex.ID] {
			return fmt.Errorf("%s: unknown or duplicate example", ex.ID)
		}
		covered[ex.ID] = true
		if ex.Outcome == "" || ex.Outcome != attachmentReasonOutcome(ex.ID) {
			return fmt.Errorf("%s: outcome %q does not match its group", ex.ID, ex.Outcome)
		}
		if len(ex.Values) != len(e.Params) {
			return fmt.Errorf("%s: example must supply exactly the declared parameters", ex.ID)
		}
		for _, lang := range []struct{ text, want string }{{e.EN, ex.EN}, {e.JA, ex.JA}} {
			got, err := attachmentReasonRender(lang.text, ex.Values)
			if err != nil {
				return fmt.Errorf("%s: %v", ex.ID, err)
			}
			if got != lang.want {
				return fmt.Errorf("%s: rendered %q, want %q", ex.ID, got, lang.want)
			}
		}
	}
	if len(covered) != len(entries) {
		return fmt.Errorf("every entry needs an exact bilingual example")
	}
	sources := map[string]bool{}
	for _, r := range inv.Entries {
		e, ok := byID[r.ID]
		if !ok {
			return fmt.Errorf("inventory names unknown entry %q", r.ID)
		}
		sources[r.ID] = true
		if (r.Outcome != "skipped" && r.Outcome != "refused") || r.Outcome != attachmentReasonOutcome(r.ID) || r.Consumer == "" || r.Excluded != "" {
			return fmt.Errorf("%s: inventory record needs its outcome and consumer", r.ID)
		}
		// The producer passes these reasons on whole: the English baseline is
		// the source literal, byte for byte.
		if len(e.Params) != 0 || e.EN != r.Literal {
			return fmt.Errorf("%s: English %q differs from source literal %q", r.ID, e.EN, r.Literal)
		}
	}
	// A fallback has no producer, so no English baseline: its example still
	// fixes both languages.
	for _, fb := range inv.Fallbacks {
		if _, ok := byID[fb.ID]; !ok || sources[fb.ID] {
			return fmt.Errorf("fallback %q is unknown or also has a source", fb.ID)
		}
		sources[fb.ID] = true
		if attachmentReasonOutcome(fb.ID) != "unknown" || fb.Path == "" || fb.Symbol == "" || fb.Why == "" {
			return fmt.Errorf("fallback %s needs the generic group, its consumer and why", fb.ID)
		}
	}
	if len(sources) != len(entries) {
		return fmt.Errorf("every entry needs a source inventory record or a fallback record")
	}
	delivered := 0
	for _, r := range inv.Exclusions {
		if r.ID != "" || r.Excluded == "" || r.Consumer != "" {
			return fmt.Errorf("exclusion %s/%s %q needs a reason and no ID", r.Path, r.Symbol, r.Literal)
		}
		switch r.Outcome {
		case "delivered":
			delivered++
		case "skipped", "refused":
		default:
			return fmt.Errorf("exclusion %s/%s: unknown outcome %q", r.Path, r.Symbol, r.Outcome)
		}
	}
	if delivered != 1 {
		return fmt.Errorf("the delivered-file branch must be recorded exactly once")
	}
	return nil
}

func TestAttachmentReasonDataExamples(t *testing.T) {
	entries, examples, inv := attachmentReasonLoad(t)
	if err := attachmentReasonCheck(entries, examples, inv); err != nil {
		t.Fatal(err)
	}
	// A reason never states the other outcome: a skipped file's Japanese
	// text does not say the input was withheld, and the refusals say what
	// could not be done, as their English does.
	for _, e := range entries {
		if strings.Contains(e.JA, "送信") || strings.Contains(e.EN, "nothing was sent") {
			t.Errorf("%s: reason text claims an outcome of its own", e.ID)
		}
	}
}

// Every value is inserted once and literally. The family's reasons have no
// parameters today; the same check is applied to each entry extended with one
// field, so a future parameter cannot change substitution semantics unnoticed.
func TestAttachmentReasonDataSubstitution(t *testing.T) {
	entries, _, _ := attachmentReasonLoad(t)
	values := []string{"", "日本語の理由", "\"quoted\"\n\t<&>", "{{.value}} {{printf \"%s\" .reason}}"}
	for _, e := range entries {
		for _, text := range []string{e.EN, e.JA} {
			if _, err := attachmentReasonRender(text, map[string]string{}); err != nil {
				t.Fatalf("%s: %v", e.ID, err)
			}
			extended := text + " ({{.value}})"
			for _, v := range values {
				got, err := attachmentReasonRender(extended, map[string]string{"value": v})
				if err != nil {
					t.Fatal(err)
				}
				if want := text + " (" + v + ")"; got != want {
					t.Errorf("%s: value %q was not inserted literally once: %q", e.ID, v, got)
				}
			}
			if _, err := attachmentReasonRender(extended, map[string]string{}); err == nil {
				t.Errorf("%s: a missing value was accepted", e.ID)
			}
		}
	}
}

func TestAttachmentReasonDataRejectsBrokenCatalog(t *testing.T) {
	type data struct {
		entries  []attachmentReasonEntry
		examples []attachmentReasonExample
		inv      attachmentReasonInventory
	}
	changes := map[string]func(*data){
		"missing Japanese":      func(d *data) { d.entries[0].JA = "" },
		"blank Japanese":        func(d *data) { d.entries[3].JA = " \n" },
		"changed English":       func(d *data) { d.entries[5].EN = "too many files (limit 11)" },
		"changed baseline":      func(d *data) { d.entries[7].EN += "."; d.examples[7].EN += "." },
		"changed Japanese":      func(d *data) { d.entries[1].JA += "。" },
		"added parameter":       func(d *data) { d.entries[2].EN += " {{.name}}"; d.entries[2].JA += " {{.name}}" },
		"declared parameter":    func(d *data) { d.entries[2].Params = []string{"name"} },
		"parameter parity":      func(d *data) { d.entries[2].EN += " {{.name}}"; d.entries[2].Params = []string{"name"} },
		"missing params":        func(d *data) { d.entries[0].Params = nil },
		"duplicate ID":          func(d *data) { d.entries = append(d.entries, d.entries[0]) },
		"foreign prefix":        func(d *data) { d.entries[0].ID = "thread.skip.confined" },
		"function":              func(d *data) { d.entries[4].JA = "{{printf \"%s\" .x}}" },
		"button":                func(d *data) { d.entries[0].Kind = "button" },
		"missing example":       func(d *data) { d.examples = d.examples[1:] },
		"wrong outcome":         func(d *data) { d.examples[0].Outcome = "refused" },
		"missing inventory":     func(d *data) { d.inv.Entries = d.inv.Entries[1:] },
		"missing delivered":     func(d *data) { d.inv.Exclusions = d.inv.Exclusions[:len(d.inv.Exclusions)-1] },
		"unexplained exclusion": func(d *data) { d.inv.Exclusions[0].Excluded = "" },
		"missing fallback":      func(d *data) { d.inv.Fallbacks = nil },
		"fallback without why":  func(d *data) { d.inv.Fallbacks[0].Why = "" },
		"fallback as a source": func(d *data) {
			r := d.inv.Entries[0]
			r.ID, r.Outcome = "attachmentreason.unknown", "unknown"
			d.inv.Entries = append(d.inv.Entries, r)
		},
		"source as a fallback": func(d *data) { d.inv.Fallbacks[0].ID = "attachmentreason.skip.confined" },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			var d data
			d.entries, d.examples, d.inv = attachmentReasonLoad(t)
			if err := attachmentReasonCheck(d.entries, d.examples, d.inv); err != nil {
				t.Fatal(err)
			}
			change(&d)
			if err := attachmentReasonCheck(d.entries, d.examples, d.inv); err == nil {
				t.Fatal("accepted a broken attachmentreason catalog")
			}
		})
	}
}

type attachmentReasonBranch struct{ path, symbol, literal string }

var attachmentReasonSQL = regexp.MustCompile(`reason='([^']+)'`)

// attachmentReasonBranches collects every fixed reason or refusal a producer
// file can give: literals assigned to a reason, set as control.InputFile.Reason,
// passed to skipped, returned as read's reason, written as a ledger reason, or
// used as an error text. Producer code is parsed, never executed.
func attachmentReasonBranches(t *testing.T, path string) map[attachmentReasonBranch]int {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), attachmentReasonRoot+path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := map[attachmentReasonBranch]int{}
	str := func(e ast.Expr) (string, bool) {
		lit, ok := e.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(lit.Value)
		if err != nil {
			t.Fatal(err)
		}
		return s, true
	}
	scan := func(symbol string, node ast.Node) {
		add := func(e ast.Expr) {
			if s, ok := str(e); ok && s != "" {
				found[attachmentReasonBranch{path, symbol, s}]++
			}
		}
		ast.Inspect(node, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.AssignStmt:
				if len(n.Lhs) == len(n.Rhs) {
					for i, l := range n.Lhs {
						if c := attachmentReasonCode(t, l); c == "reason" || c == "result.Reason" {
							add(n.Rhs[i])
						}
					}
				}
			case *ast.CompositeLit:
				if n.Type != nil && attachmentReasonCode(t, n.Type) == "control.InputFile" {
					for _, el := range n.Elts {
						if kv, ok := el.(*ast.KeyValueExpr); ok && attachmentReasonCode(t, kv.Key) == "Reason" {
							add(kv.Value)
						}
					}
				}
			case *ast.CallExpr:
				switch attachmentReasonCode(t, n.Fun) {
				case "skipped":
					if len(n.Args) >= 2 {
						add(n.Args[1])
					}
				case "fmt.Errorf", "errors.New":
					if len(n.Args) > 0 {
						add(n.Args[0])
					}
				}
			case *ast.ReturnStmt:
				if symbol == "read" && len(n.Results) >= 2 {
					add(n.Results[1])
				}
			case *ast.BasicLit:
				if s, ok := str(n); ok {
					for _, m := range attachmentReasonSQL.FindAllStringSubmatch(s, -1) {
						found[attachmentReasonBranch{path, symbol, m[1]}]++
					}
				}
			}
			return true
		})
	}
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			scan(d.Name.Name, d)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				if v, ok := spec.(*ast.ValueSpec); ok {
					for _, name := range v.Names {
						scan(name.Name, v)
					}
				}
			}
		}
	}
	return found
}

// attachmentReasonLiterals returns every string literal inside symbol.
func attachmentReasonLiterals(t *testing.T, path, symbol string) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), attachmentReasonRoot+path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	collect := func(node ast.Node) {
		ast.Inspect(node, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				out = append(out, s)
			}
			return true
		})
	}
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Name.Name == symbol {
				collect(d)
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				if v, ok := spec.(*ast.ValueSpec); ok && slices.ContainsFunc(v.Names, func(n *ast.Ident) bool { return n.Name == symbol }) {
					collect(v)
				}
			}
		}
	}
	return out
}

func attachmentReasonCode(t *testing.T, node ast.Node) string {
	t.Helper()
	var b bytes.Buffer
	if err := format.Node(&b, token.NewFileSet(), node); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// The scoped producers and the inventory list the same branches, so a new,
// changed or removed reason fails until the catalog is reviewed.
func TestAttachmentReasonDataSourceInventory(t *testing.T) {
	_, _, inv := attachmentReasonLoad(t)
	sha := regexp.MustCompile(`^[0-9a-f]{40}$`)
	if !sha.MatchString(inv.SHA) {
		t.Fatalf("inventory needs the inspected commit, got %q", inv.SHA)
	}
	want := map[attachmentReasonBranch]int{}
	for _, r := range append(slices.Clone(inv.Entries), inv.Exclusions...) {
		if r.SHA != inv.SHA || r.Path == "" || r.Symbol == "" || r.Format == "" || r.Literal == "" || r.Occurrences < 1 {
			t.Fatalf("incomplete inventory record %+v", r)
		}
		if filepath.IsAbs(r.Path) || strings.Contains(r.Path, "..") {
			t.Fatalf("inventory path must be repository-relative: %q", r.Path)
		}
		if slices.Contains(attachmentReasonProducers, r.Path) {
			want[attachmentReasonBranch{r.Path, r.Symbol, r.Literal}] += r.Occurrences
			continue
		}
		// A consumer-side wrapper: its literal must still be in that symbol.
		if !slices.ContainsFunc(attachmentReasonLiterals(t, r.Path, r.Symbol), func(s string) bool { return strings.Contains(s, r.Literal) }) {
			t.Errorf("%s/%s no longer contains %q; review the inventory", r.Path, r.Symbol, r.Literal)
		}
	}
	// The consumer of a fallback still names its entry.
	for _, fb := range inv.Fallbacks {
		if filepath.IsAbs(fb.Path) || strings.Contains(fb.Path, "..") || slices.Contains(attachmentReasonProducers, fb.Path) {
			t.Fatalf("fallback path must be a repository-relative consumer: %q", fb.Path)
		}
		if !slices.Contains(attachmentReasonLiterals(t, fb.Path, fb.Symbol), fb.ID) {
			t.Errorf("%s/%s no longer names fallback %q; review the inventory", fb.Path, fb.Symbol, fb.ID)
		}
	}
	got := map[attachmentReasonBranch]int{}
	for _, path := range attachmentReasonProducers {
		for b, n := range attachmentReasonBranches(t, path) {
			got[b] += n
		}
	}
	for b, n := range got {
		if want[b] != n {
			t.Errorf("%s/%s gives %q %d time(s); the inventory lists %d", b.path, b.symbol, b.literal, n, want[b])
		}
	}
	for b, n := range want {
		if _, ok := got[b]; !ok {
			t.Errorf("%s/%s no longer gives %q (inventory lists %d)", b.path, b.symbol, b.literal, n)
		}
	}
}

// attachmentReasonCodes maps each control.Skip* constant to its value, read
// from the control package's source.
func attachmentReasonCodes(t *testing.T) map[string]string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), attachmentReasonRoot+"internal/control/attachments.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]string{}
	for _, decl := range f.Decls {
		d, ok := decl.(*ast.GenDecl)
		if !ok || d.Tok != token.CONST {
			continue
		}
		for _, spec := range d.Specs {
			v := spec.(*ast.ValueSpec)
			for i, name := range v.Names {
				if !strings.HasPrefix(name.Name, "Skip") || i >= len(v.Values) {
					continue
				}
				lit, ok := v.Values[i].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					t.Fatalf("control.%s is not a string literal", name.Name)
				}
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				codes["control."+name.Name] = s
			}
		}
	}
	return codes
}

// Every skipped-file reason a producer gives is paired, in the same
// assignment, composite literal, call or return, with the control.Skip* code
// of its own catalog entry. The code is chosen at the branch, so dropping or
// swapping one fails here. The control package names exactly the catalog's
// skip entries.
func TestAttachmentReasonDataSourceCodes(t *testing.T) {
	entries, _, inv := attachmentReasonLoad(t)
	codes := attachmentReasonCodes(t)
	values := map[string]bool{}
	for _, v := range codes {
		if values[v] {
			t.Errorf("code %q is declared twice", v)
		}
		values[v] = true
	}
	for _, e := range entries {
		if attachmentReasonOutcome(e.ID) == "skipped" && !values[e.ID] {
			t.Errorf("catalog entry %s has no control code", e.ID)
		}
		delete(values, e.ID)
	}
	for v := range values {
		t.Errorf("control code %q names no catalog entry", v)
	}
	byLiteral := map[string]string{}
	want := map[attachmentReasonBranch]int{}
	for _, r := range inv.Entries {
		if r.Outcome != "skipped" {
			continue
		}
		byLiteral[r.Literal] = r.ID
		want[attachmentReasonBranch{r.Path, r.Symbol, r.Literal}] += r.Occurrences
	}
	got := map[attachmentReasonBranch]int{}
	for _, path := range attachmentReasonProducers {
		f, err := parser.ParseFile(token.NewFileSet(), attachmentReasonRoot+path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				var parts []ast.Expr
				switch n := n.(type) {
				case *ast.AssignStmt:
					parts = n.Rhs
				case *ast.CallExpr:
					parts = n.Args
				case *ast.ReturnStmt:
					parts = n.Results
				case *ast.CompositeLit:
					for _, el := range n.Elts {
						if kv, ok := el.(*ast.KeyValueExpr); ok {
							parts = append(parts, kv.Value)
						}
					}
				}
				var reasons, paired []string
				for _, e := range parts {
					if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						s, err := strconv.Unquote(lit.Value)
						if err != nil {
							t.Fatal(err)
						}
						if _, ok := byLiteral[s]; ok {
							reasons = append(reasons, s)
						}
						for _, m := range attachmentReasonSQL.FindAllStringSubmatch(s, -1) {
							if _, ok := byLiteral[m[1]]; ok {
								reasons = append(reasons, m[1])
							}
						}
					}
					if code, ok := codes[attachmentReasonCode(t, e)]; ok {
						paired = append(paired, code)
					}
				}
				for _, r := range reasons {
					if len(reasons) != 1 || len(paired) != 1 || paired[0] != byLiteral[r] {
						t.Errorf("%s/%s gives %q with codes %q, want only %s", path, fn.Name.Name, r, paired, byLiteral[r])
						continue
					}
					got[attachmentReasonBranch{path, fn.Name.Name, r}]++
				}
				return true
			})
		}
	}
	for b, n := range want {
		if got[b] != n {
			t.Errorf("%s/%s pairs %q with its code %d time(s); the inventory lists %d", b.path, b.symbol, b.literal, got[b], n)
		}
	}
}
