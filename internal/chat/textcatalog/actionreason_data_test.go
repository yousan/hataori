package textcatalog

import (
	"bytes"
	"encoding/json"
	"errors"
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
// go test actionreason_data_test.go
// No catalog loader, sibling asset, driver, or runtime registration is needed.

const actionreasonSHA = "f5dc798704a92553ac1ce0a26e3f8a3aa938f4c8"

type actionreasonEntry struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

type actionreasonSite struct {
	Path       string `json:"path"`
	Symbol     string `json:"symbol"`
	Expression string `json:"expression"`
}

type actionreasonSource struct {
	ID string `json:"id"`
	// Code is the stable reason code the producer gives with the reason,
	// for a producer that gives one: the first element of its
	// proposalReason literal, and the key of the chat's mapping to ID.
	Code       string `json:"code,omitempty"`
	Path       string `json:"path"`
	Symbol     string `json:"symbol"`
	Statement  string `json:"statement"`
	Expression string `json:"expression"`
	When       string `json:"when"`
	// Bindings maps a source expression to the parameter carrying its
	// already formatted value; Resolve maps an error variable to the file
	// declaring it as errors.New("...").
	Bindings  map[string]string  `json:"bindings"`
	Resolve   map[string]string  `json:"resolve"`
	Consumers []actionreasonSite `json:"consumers"`
}

type actionreasonExclusion struct {
	Path      string `json:"path"`
	Symbol    string `json:"symbol"`
	Statement string `json:"statement"`
	Why       string `json:"why"`
}

// actionreasonFallback is an entry no producer's words came from: the chat
// shows it for a reason it cannot map, so it has no English-byte oracle.
type actionreasonFallback struct {
	ID        string             `json:"id"`
	Consumers []actionreasonSite `json:"consumers"`
	Why       string             `json:"why"`
}

type actionreasonInventory struct {
	SHA        string                  `json:"sha"`
	Sources    []actionreasonSource    `json:"sources"`
	Exclusions []actionreasonExclusion `json:"exclusions"`
	Fallbacks  []actionreasonFallback  `json:"fallbacks"`
}

type actionreasonNested struct {
	Param  string            `json:"param"`
	ID     string            `json:"id"`
	Values map[string]string `json:"values"`
}

type actionreasonExample struct {
	Name   string              `json:"name"`
	ID     string              `json:"id"`
	Values map[string]string   `json:"values"`
	Nested *actionreasonNested `json:"nested,omitempty"`
	EN     string              `json:"en"`
	JA     string              `json:"ja"`
}

// The scoped producers and the chat consumer. Every reason-producing
// statement in them must map to one catalog entry or one exclusion.
var actionreasonScopes = []struct{ path, symbol, sites string }{
	{"internal/core/proposal.go", "proposalOutcome", "return"},
	{"internal/core/deferred_proposal.go", "answerProposal", "assign-reason"},
	{"internal/core/away.go", "heldRefusalReason", "return"},
	{"internal/core/away.go", "queuedRefusalReason", "return"},
	{"internal/chat/show.go", "rowsFor", "machine_action-text"},
	{"internal/chat/held_reason.go", "heldRefusedNotice", "return"},
}

// actionreasonCodeFamily is how one coded producer gives its codes: the
// literal type its returns build, with the code first and the English words
// last, whether parameters sit between them, the prefix that turns a code
// into its entry, and the chat's map literal from codes to entries.
type actionreasonCodeFamily struct {
	literal string
	params  bool
	prefix  string
	file    string
	mapping string
}

// The coded producers, by their symbol in the inventory. Producers that
// share a chat map share its codes: the map holds the codes of them all. An
// immediate and a deferred proposal both write proposal_answered.
var actionreasonCodeFamilies = map[string]actionreasonCodeFamily{
	"proposalOutcome":     {"proposalReason", true, "actionreason.proposal.", "internal/chat/proposal_reason.go", "proposalReasonIDs"},
	"answerProposal":      {"proposalReason", true, "actionreason.proposal.", "internal/chat/proposal_reason.go", "proposalReasonIDs"},
	"heldRefusalReason":   {"heldRefusal", false, "actionreason.held.", "internal/chat/held_reason.go", "heldReasonIDs"},
	"queuedRefusalReason": {"heldRefusal", false, "actionreason.held.", "internal/chat/held_reason.go", "heldReasonIDs"},
}

var actionreasonField = regexp.MustCompile(`\{\{\.([A-Za-z_][A-Za-z0-9_]*)\}\}`)
var actionreasonName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func actionreasonReadJSON(t *testing.T, path string, out any) {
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

type actionreasonData struct {
	entries  []actionreasonEntry
	inv      actionreasonInventory
	examples []actionreasonExample
}

func actionreasonLoad(t *testing.T) actionreasonData {
	t.Helper()
	var d actionreasonData
	actionreasonReadJSON(t, "data/actionreason.json", &d.entries)
	actionreasonReadJSON(t, "testdata/actionreason/source-inventory.json", &d.inv)
	actionreasonReadJSON(t, "testdata/actionreason/examples.json", &d.examples)
	return d
}

func actionreasonValidate(entries []actionreasonEntry) error {
	if len(entries) == 0 {
		return errors.New("empty actionreason family")
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if !strings.HasPrefix(e.ID, "actionreason.") || len(e.ID) == len("actionreason.") || seen[e.ID] {
			return fmt.Errorf("invalid or duplicate ID %q", e.ID)
		}
		seen[e.ID] = true
		if e.Kind != "text" && e.Kind != "button" && e.Kind != "description" {
			return fmt.Errorf("%s: invalid kind", e.ID)
		}
		if e.Params == nil {
			return fmt.Errorf("%s: params must be an array", e.ID)
		}
		params := slices.Clone(e.Params)
		slices.Sort(params)
		for i, p := range params {
			if !actionreasonName.MatchString(p) || i > 0 && params[i-1] == p {
				return fmt.Errorf("%s: invalid or duplicate parameter", e.ID)
			}
		}
		for _, text := range []string{e.EN, e.JA} {
			if !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
				return fmt.Errorf("%s: missing language", e.ID)
			}
			rest := actionreasonField.ReplaceAllString(text, "")
			if strings.Contains(rest, "{{") || strings.Contains(rest, "}}") {
				return fmt.Errorf("%s: only plain field substitutions are allowed", e.ID)
			}
			fields := []string{}
			for _, m := range actionreasonField.FindAllStringSubmatch(text, -1) {
				fields = append(fields, m[1])
			}
			slices.Sort(fields)
			fields = slices.Compact(fields)
			if !reflect.DeepEqual(fields, params) {
				return fmt.Errorf("%s: template fields differ from declared parameters", e.ID)
			}
			// Existing driver limits: Discord's 100-rune description bound and
			// Slack's 75-rune button bound (stricter than Discord's 80).
			if e.Kind == "description" && utf8.RuneCountInString(text) > 100 {
				return fmt.Errorf("%s: description exceeds 100 characters", e.ID)
			}
			if e.Kind == "button" && utf8.RuneCountInString(text) > 75 {
				return fmt.Errorf("%s: button exceeds 75 characters", e.ID)
			}
		}
	}
	return nil
}

func actionreasonRender(text string, values map[string]string) (string, error) {
	tmpl, err := template.New("actionreason").Option("missingkey=error").Parse(text)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, values); err != nil {
		return "", err
	}
	return out.String(), nil
}

func actionreasonFormat(n ast.Node) string {
	var b bytes.Buffer
	if err := format.Node(&b, token.NewFileSet(), n); err != nil {
		return "<unformattable>"
	}
	return b.String()
}

func actionreasonCanonical(expr string) (string, error) {
	e, err := parser.ParseExpr(expr)
	if err != nil {
		return "", err
	}
	return actionreasonFormat(e), nil
}

// Reading Go source avoids importing core or chat, which would defeat this
// asset's independence.
var actionreasonRoot = "../../.."

func actionreasonFile(path string) (*ast.File, error) {
	return parser.ParseFile(token.NewFileSet(), filepath.Join(actionreasonRoot, path), nil, 0)
}

func actionreasonFunc(path, symbol string) (*ast.FuncDecl, error) {
	f, err := actionreasonFile(path)
	if err != nil {
		return nil, err
	}
	for _, decl := range f.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == symbol && fn.Body != nil {
			return fn, nil
		}
	}
	return nil, fmt.Errorf("%s %s disappeared", path, symbol)
}

// actionreasonSites returns every reason-producing statement of a scope,
// formatted, mapped to its nodes.
func actionreasonSites(path, symbol, kind string) (map[string][]ast.Node, error) {
	fn, err := actionreasonFunc(path, symbol)
	if err != nil {
		return nil, err
	}
	sites := map[string][]ast.Node{}
	add := func(n ast.Node) { sites[actionreasonFormat(n)] = append(sites[actionreasonFormat(n)], n) }
	switch kind {
	case "return":
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if r, ok := n.(*ast.ReturnStmt); ok {
				add(r)
			}
			return true
		})
	case "assign-reason":
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if a, ok := n.(*ast.AssignStmt); ok {
				for _, l := range a.Lhs {
					if id, ok := l.(*ast.Ident); ok && id.Name == "reason" {
						add(a)
						break
					}
				}
			}
			return true
		})
	case "machine_action-text":
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			c, ok := n.(*ast.CaseClause)
			if !ok || !slices.ContainsFunc(c.List, func(e ast.Expr) bool { return actionreasonFormat(e) == `"machine_action"` }) {
				return true
			}
			for _, s := range c.Body {
				ast.Inspect(s, func(n ast.Node) bool {
					if kv, ok := n.(*ast.KeyValueExpr); ok {
						if k, ok := kv.Key.(*ast.Ident); ok && k.Name == "Text" {
							add(kv)
						}
					}
					return true
				})
			}
			return false
		})
	default:
		return nil, fmt.Errorf("unknown site kind %s", kind)
	}
	if len(sites) == 0 {
		return nil, fmt.Errorf("%s %s has no %s sites", path, symbol, kind)
	}
	return sites, nil
}

func actionreasonContains(n ast.Node, expr string) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		if e, ok := n.(ast.Expr); ok && actionreasonFormat(e) == expr {
			found = true
		}
		return !found
	})
	return found
}

// actionreasonCase is the condition list of the switch case that holds r,
// "default" for the default case, or "" outside any case. Positions differ
// between parses, so r is matched by its source position in a fresh parse.
func actionreasonCase(body *ast.BlockStmt, r *ast.ReturnStmt) string {
	var found string
	ast.Inspect(body, func(n ast.Node) bool {
		c, ok := n.(*ast.CaseClause)
		if !ok {
			return true
		}
		for _, stmt := range c.Body {
			if stmt.Pos() == r.Pos() {
				if c.List == nil {
					found = "default"
				} else {
					var conds []string
					for _, e := range c.List {
						conds = append(conds, actionreasonFormat(e))
					}
					found = strings.Join(conds, ", ")
				}
			}
		}
		return true
	})
	return found
}

// actionreasonErrorText resolves name.Error() to the literal of the
// package-level errors.New that declares name in path.
func actionreasonErrorText(path, name string) (string, error) {
	f, err := actionreasonFile(path)
	if err != nil {
		return "", err
	}
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			v := spec.(*ast.ValueSpec)
			for i, id := range v.Names {
				if id.Name != name || i >= len(v.Values) {
					continue
				}
				call, ok := v.Values[i].(*ast.CallExpr)
				if !ok || actionreasonFormat(call.Fun) != "errors.New" || len(call.Args) != 1 {
					return "", fmt.Errorf("%s is not errors.New(literal)", name)
				}
				if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
					return strconv.Unquote(lit.Value)
				}
				return "", fmt.Errorf("%s is not errors.New(literal)", name)
			}
		}
	}
	return "", fmt.Errorf("%s disappeared from %s", name, path)
}

// actionreasonOriginal evaluates only the producer's string literals,
// concatenations, fmt.Sprintf with a literal format, resolved errors.New
// literals and explicitly bound already formatted values. It is a separate
// English-byte oracle, independent of the catalog text.
func actionreasonOriginal(expr ast.Expr, s actionreasonSource, values map[string]string) (string, error) {
	if name, ok := s.Bindings[actionreasonFormat(expr)]; ok {
		v, exists := values[name]
		if !exists {
			return "", fmt.Errorf("missing source value %s", name)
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
			x, err := actionreasonOriginal(e.X, s, values)
			if err != nil {
				return "", err
			}
			y, err := actionreasonOriginal(e.Y, s, values)
			return x + y, err
		}
	case *ast.CallExpr:
		if actionreasonFormat(e.Fun) == "fmt.Sprintf" && len(e.Args) > 0 {
			lit, ok := e.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				break
			}
			layout, err := strconv.Unquote(lit.Value)
			if err != nil {
				return "", err
			}
			var args []any
			for _, a := range e.Args[1:] {
				v, err := actionreasonOriginal(a, s, values)
				if err != nil {
					return "", err
				}
				args = append(args, v)
			}
			return fmt.Sprintf(layout, args...), nil
		}
		if sel, ok := e.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Error" && len(e.Args) == 0 {
			if id, ok := sel.X.(*ast.Ident); ok && s.Resolve[id.Name] != "" {
				return actionreasonErrorText(s.Resolve[id.Name], id.Name)
			}
		}
	}
	return "", fmt.Errorf("unsupported source expression %s", actionreasonFormat(expr))
}

func actionreasonSameKeys(values map[string]string, params []string) bool {
	if len(values) != len(params) {
		return false
	}
	for _, p := range params {
		if _, ok := values[p]; !ok {
			return false
		}
	}
	return true
}

// actionreasonCheck validates the catalog against the inventory, the current
// source and the examples; it returns the first difference.
func actionreasonCheck(d actionreasonData) error {
	if err := actionreasonValidate(d.entries); err != nil {
		return err
	}
	if d.inv.SHA != actionreasonSHA {
		return fmt.Errorf("inventory names SHA %q", d.inv.SHA)
	}
	byID := map[string]actionreasonEntry{}
	for _, e := range d.entries {
		byID[e.ID] = e
	}
	// Every scoped reason statement maps to one entry or one exclusion.
	type key struct{ path, symbol string }
	sites := map[key]map[string][]ast.Node{}
	for _, sc := range actionreasonScopes {
		s, err := actionreasonSites(sc.path, sc.symbol, sc.sites)
		if err != nil {
			return err
		}
		sites[key{sc.path, sc.symbol}] = s
	}
	listed := map[key]map[string]int{}
	list := func(path, symbol, statement string) error {
		k := key{path, symbol}
		if sites[k] == nil {
			return fmt.Errorf("%s %s is not a scoped producer", path, symbol)
		}
		if listed[k] == nil {
			listed[k] = map[string]int{}
		}
		listed[k][statement]++
		return nil
	}
	sources := map[string]actionreasonSource{}
	// codes holds the codes the producers give, by the chat map they share.
	codes := map[string]map[string]string{}
	for _, family := range actionreasonCodeFamilies {
		codes[family.mapping] = map[string]string{}
	}
	fallback := map[string]bool{}
	for _, s := range d.inv.Sources {
		e, ok := byID[s.ID]
		if !ok || sources[s.ID].ID != "" {
			return fmt.Errorf("invalid inventory row %s", s.ID)
		}
		sources[s.ID] = s
		if err := list(s.Path, s.Symbol, s.Statement); err != nil {
			return err
		}
		nodes := sites[key{s.Path, s.Symbol}][s.Statement]
		expr, err := actionreasonCanonical(s.Expression)
		if err != nil {
			return err
		}
		if len(nodes) != 1 || !actionreasonContains(nodes[0], expr) {
			return fmt.Errorf("%s: source statement or expression disappeared: %s", s.ID, s.Statement)
		}
		if r, ok := nodes[0].(*ast.ReturnStmt); ok {
			fn, err := actionreasonFunc(s.Path, s.Symbol)
			if err != nil {
				return err
			}
			if got := actionreasonCase(fn.Body, r); got != s.When {
				return fmt.Errorf("%s: returned in case %q, inventory says %q", s.ID, got, s.When)
			}
		}
		bound := slices.Sorted(func(yield func(string) bool) {
			for _, p := range s.Bindings {
				if !yield(p) {
					return
				}
			}
		})
		params := slices.Sorted(slices.Values(e.Params))
		if !reflect.DeepEqual(bound, params) {
			return fmt.Errorf("%s: source bindings %v differ from parameters %v", s.ID, bound, params)
		}
		if strings.HasPrefix(s.Path, "internal/chat/") != (len(s.Consumers) == 0) {
			return fmt.Errorf("%s: a core producer names its chat consumers; a chat producer is its own", s.ID)
		}
		if err := actionreasonConsumers(s.ID, s.Consumers); err != nil {
			return err
		}
		if s.Code != "" {
			if err := actionreasonCode(s, nodes[0]); err != nil {
				return err
			}
			mapping := actionreasonCodeFamilies[s.Symbol].mapping
			if _, dup := codes[mapping][s.Code]; dup {
				return fmt.Errorf("%s: code %q is given twice", s.ID, s.Code)
			}
			codes[mapping][s.Code] = s.ID
		}
	}
	for _, fb := range d.inv.Fallbacks {
		e, ok := byID[fb.ID]
		if !ok || sources[fb.ID].ID != "" || len(e.Params) != 0 || strings.TrimSpace(fb.Why) == "" || len(fb.Consumers) == 0 {
			return fmt.Errorf("invalid fallback row %s", fb.ID)
		}
		sources[fb.ID] = actionreasonSource{ID: fb.ID}
		fallback[fb.ID] = true
		if err := actionreasonConsumers(fb.ID, fb.Consumers); err != nil {
			return err
		}
	}
	if len(sources) != len(byID) {
		return errors.New("inventory must cover every catalog entry exactly once")
	}
	for symbol, family := range actionreasonCodeFamilies {
		if mapped, err := actionreasonChatCodes(family); err != nil {
			return err
		} else if !reflect.DeepEqual(mapped, codes[family.mapping]) {
			return fmt.Errorf("chat maps reason codes %v in %s; %s and its producers give %v", mapped, family.mapping, symbol, codes[family.mapping])
		}
	}
	for _, x := range d.inv.Exclusions {
		if strings.TrimSpace(x.Why) == "" {
			return fmt.Errorf("exclusion without a reason: %s", x.Statement)
		}
		if err := list(x.Path, x.Symbol, x.Statement); err != nil {
			return err
		}
	}
	for k, s := range sites {
		want := map[string]int{}
		for stmt, nodes := range s {
			want[stmt] = len(nodes)
		}
		if !reflect.DeepEqual(listed[k], want) {
			return fmt.Errorf("%s %s: inventory %v differs from current source %v", k.path, k.symbol, listed[k], want)
		}
	}
	// Examples: English matches the source oracle byte for byte, both
	// languages match the recorded example, and every entry is covered.
	covered := map[string]bool{}
	for _, ex := range d.examples {
		render := func(id string, values map[string]string) (en, ja, original string, err error) {
			e, ok := byID[id]
			if !ok || !actionreasonSameKeys(values, e.Params) {
				return "", "", "", fmt.Errorf("%s: invalid example part %s", ex.Name, id)
			}
			covered[id] = true
			if fallback[id] {
				// No producer's words: the catalog is the only English.
				en, err := actionreasonRender(e.EN, values)
				if err != nil {
					return "", "", "", err
				}
				ja, err := actionreasonRender(e.JA, values)
				return en, ja, en, err
			}
			s := sources[id]
			expr, err := parser.ParseExpr(s.Expression)
			if err != nil {
				return "", "", "", err
			}
			if original, err = actionreasonOriginal(expr, s, values); err != nil {
				return "", "", "", err
			}
			if en, err = actionreasonRender(e.EN, values); err != nil {
				return "", "", "", err
			}
			ja, err = actionreasonRender(e.JA, values)
			return en, ja, original, err
		}
		enValues, jaValues, origValues := ex.Values, ex.Values, ex.Values
		if n := ex.Nested; n != nil {
			en, ja, original, err := render(n.ID, n.Values)
			if err != nil {
				return err
			}
			if _, dup := ex.Values[n.Param]; dup {
				return fmt.Errorf("%s: nested parameter also given", ex.Name)
			}
			with := func(v string) map[string]string {
				m := map[string]string{n.Param: v}
				for k, x := range ex.Values {
					m[k] = x
				}
				return m
			}
			enValues, jaValues, origValues = with(en), with(ja), with(original)
		}
		en, _, original, err := render(ex.ID, enValues)
		if err != nil {
			return err
		}
		if o, _, _, err := render(ex.ID, origValues); err != nil || o != en {
			return fmt.Errorf("%s: nested English differs from the source oracle", ex.Name)
		}
		_, ja, _, err := render(ex.ID, jaValues)
		if err != nil {
			return err
		}
		if en != original || en != ex.EN || ja != ex.JA {
			return fmt.Errorf("%s: example differs:\nen %q\noriginal %q\nwant en %q\nja %q\nwant ja %q", ex.Name, en, original, ex.EN, ja, ex.JA)
		}
	}
	if len(covered) != len(byID) {
		return errors.New("examples must cover every entry")
	}
	return nil
}

// actionreasonConsumers checks that every named chat consumer expression
// still exists.
func actionreasonConsumers(id string, consumers []actionreasonSite) error {
	for _, c := range consumers {
		fn, err := actionreasonFunc(c.Path, c.Symbol)
		if err != nil {
			return err
		}
		expr, err := actionreasonCanonical(c.Expression)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(c.Path, "internal/chat/") || !actionreasonContains(fn.Body, expr) {
			return fmt.Errorf("%s: chat consumer disappeared: %s %s", id, c.Symbol, c.Expression)
		}
	}
	return nil
}

// actionreasonCode checks that a coded producer's statement gives the
// inventory's code as the first element of its family's literal, the
// parameters by the catalog's names, and that the code names the entry.
func actionreasonCode(s actionreasonSource, n ast.Node) error {
	family, ok := actionreasonCodeFamilies[s.Symbol]
	if !ok {
		return fmt.Errorf("%s: %s gives no codes", s.ID, s.Symbol)
	}
	if s.ID != family.prefix+s.Code {
		return fmt.Errorf("%s: code %q does not name its entry", s.ID, s.Code)
	}
	var lit *ast.CompositeLit
	ast.Inspect(n, func(n ast.Node) bool {
		if c, ok := n.(*ast.CompositeLit); ok && actionreasonFormat(c.Type) == family.literal {
			lit = c
		}
		return lit == nil
	})
	elts := 2
	if family.params {
		elts = 3
	}
	if lit == nil || len(lit.Elts) != elts || actionreasonFormat(lit.Elts[0]) != strconv.Quote(s.Code) {
		return fmt.Errorf("%s: the statement does not give code %q", s.ID, s.Code)
	}
	want := map[string]string{}
	for expr, param := range s.Bindings {
		want[strconv.Quote(param)] = expr
	}
	got := map[string]string{}
	if !family.params {
		// No parameters: the code alone names the words.
	} else if params, ok := lit.Elts[1].(*ast.CompositeLit); ok {
		for _, el := range params.Elts {
			if kv, ok := el.(*ast.KeyValueExpr); ok {
				got[actionreasonFormat(kv.Key)] = actionreasonFormat(kv.Value)
			}
		}
	} else if actionreasonFormat(lit.Elts[1]) != "nil" {
		return fmt.Errorf("%s: parameters are not a literal map", s.ID)
	}
	if !reflect.DeepEqual(got, want) {
		return fmt.Errorf("%s: the statement gives parameters %v, the inventory binds %v", s.ID, got, want)
	}
	return nil
}

// actionreasonChatCodes reads the chat's mapping of a family's reason codes
// to entries, its map literal.
func actionreasonChatCodes(family actionreasonCodeFamily) (map[string]string, error) {
	f, err := actionreasonFile(family.file)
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
			if len(v.Names) != 1 || v.Names[0].Name != family.mapping || len(v.Values) != 1 {
				continue
			}
			lit, ok := v.Values[0].(*ast.CompositeLit)
			if !ok {
				return nil, fmt.Errorf("%s is not a map literal", family.mapping)
			}
			m := map[string]string{}
			for _, el := range lit.Elts {
				kv, ok := el.(*ast.KeyValueExpr)
				if !ok {
					return nil, fmt.Errorf("%s is not a map literal", family.mapping)
				}
				k, err1 := strconv.Unquote(actionreasonFormat(kv.Key))
				id, err2 := strconv.Unquote(actionreasonFormat(kv.Value))
				if err1 != nil || err2 != nil {
					return nil, fmt.Errorf("%s holds a value that is not a literal", family.mapping)
				}
				m[k] = id
			}
			return m, nil
		}
	}
	return nil, fmt.Errorf("%s disappeared", family.mapping)
}

func TestActionReasonCatalogData(t *testing.T) {
	d := actionreasonLoad(t)
	if err := actionreasonCheck(d); err != nil {
		t.Fatal(err)
	}
	// Every value, including Japanese and template-like input, is inserted
	// literally and once in both languages; it is never evaluated again.
	for _, e := range d.entries {
		for _, value := range []string{"", "日本語\n\t\"quoted\"\\", `{{.reason}} {{printf "%s" .plugin}}`} {
			values := map[string]string{}
			for _, p := range e.Params {
				values[p] = value
			}
			for _, text := range []string{e.EN, e.JA} {
				want := actionreasonField.ReplaceAllStringFunc(text, func(string) string { return value })
				if got, err := actionreasonRender(text, values); err != nil || got != want {
					t.Fatalf("%s did not preserve literal parameter bytes: %v", e.ID, err)
				}
			}
		}
	}
}

func TestActionReasonCatalogRejectsChanges(t *testing.T) {
	find := func(d actionreasonData, id string) int {
		i := slices.IndexFunc(d.entries, func(e actionreasonEntry) bool { return e.ID == id })
		if i < 0 {
			t.Fatalf("missing %s", id)
		}
		return i
	}
	for _, change := range []struct {
		name string
		edit func(*actionreasonData)
	}{
		{"missing_ja", func(d *actionreasonData) { d.entries[find(*d, "actionreason.held.not_open")].JA = "" }},
		{"english_baseline", func(d *actionreasonData) {
			i := find(*d, "actionreason.proposal.not_allowed")
			d.entries[i].EN = "Not allowed"
		}},
		{"english_punctuation", func(d *actionreasonData) {
			i := find(*d, "actionreason.held.refused_notice")
			d.entries[i].EN = "Queued machine action refused:{{.reason}}"
		}},
		{"renamed_parameter", func(d *actionreasonData) {
			i := find(*d, "actionreason.proposal.plugin_stopped")
			d.entries[i].EN = "the plugin {{.name}} stopped it at {{.point}}"
			d.entries[i].JA = "プラグイン {{.name}} が {{.point}} で操作を停止しました"
			d.entries[i].Params = []string{"name", "point"}
		}},
		{"placeholder_parity", func(d *actionreasonData) {
			d.entries[find(*d, "actionreason.proposal.plugin_stopped")].JA = "プラグイン {{.plugin}} が停止しました"
		}},
		{"swapped_outcome", func(d *actionreasonData) {
			i, j := find(*d, "actionreason.held.not_open"), find(*d, "actionreason.held.changed")
			d.entries[i].JA, d.entries[j].JA = d.entries[j].JA, d.entries[i].JA
		}},
		{"duplicate_id", func(d *actionreasonData) { d.entries = append(d.entries, d.entries[0]) }},
		{"null_params", func(d *actionreasonData) { d.entries[find(*d, "actionreason.proposal.not_allowed")].Params = nil }},
		{"function", func(d *actionreasonData) {
			d.entries[find(*d, "actionreason.held.refused_notice")].JA = `{{printf "%s" .reason}}`
		}},
		{"long_button", func(d *actionreasonData) {
			i := find(*d, "actionreason.proposal.not_allowed")
			d.entries[i].Kind = "button"
			d.entries[i].JA = strings.Repeat("界", 76)
		}},
		{"missing_inventory_row", func(d *actionreasonData) { d.inv.Sources = d.inv.Sources[1:] }},
		{"missing_exclusion", func(d *actionreasonData) { d.inv.Exclusions = d.inv.Exclusions[1:] }},
		{"missing_example", func(d *actionreasonData) { d.examples = d.examples[1:] }},
		{"wrong_sha", func(d *actionreasonData) { d.inv.SHA = strings.Repeat("0", 40) }},
		{"wrong_code", func(d *actionreasonData) {
			i := slices.IndexFunc(d.inv.Sources, func(s actionreasonSource) bool { return s.Code == "not_allowed" })
			d.inv.Sources[i].Code = "no_thread"
		}},
		{"missing_code", func(d *actionreasonData) {
			i := slices.IndexFunc(d.inv.Sources, func(s actionreasonSource) bool { return s.Code == "not_allowed" })
			d.inv.Sources[i].Code = ""
		}},
		{"missing_fallback", func(d *actionreasonData) { d.inv.Fallbacks = nil }},
		{"wrong_held_code", func(d *actionreasonData) {
			i := slices.IndexFunc(d.inv.Sources, func(s actionreasonSource) bool { return s.Code == "not_open" })
			d.inv.Sources[i].Code = "changed"
		}},
		{"missing_held_code", func(d *actionreasonData) {
			i := slices.IndexFunc(d.inv.Sources, func(s actionreasonSource) bool { return s.Code == "unsafe" })
			d.inv.Sources[i].Code = ""
		}},
		{"held_code_as_proposal_code", func(d *actionreasonData) {
			i := slices.IndexFunc(d.inv.Sources, func(s actionreasonSource) bool { return s.Code == "not_allowed" })
			d.inv.Sources[i].Code = "unauthorized"
		}},
		{"wrong_queued_code", func(d *actionreasonData) {
			i := slices.IndexFunc(d.inv.Sources, func(s actionreasonSource) bool { return s.Code == "pending_withdrawn" })
			d.inv.Sources[i].Code = "initial_withdrawn"
		}},
		{"missing_queued_code", func(d *actionreasonData) {
			i := slices.IndexFunc(d.inv.Sources, func(s actionreasonSource) bool { return s.Code == "answer_not_accepted" })
			d.inv.Sources[i].Code = ""
		}},
		{"queued_code_as_held_code", func(d *actionreasonData) {
			i := slices.IndexFunc(d.inv.Sources, func(s actionreasonSource) bool { return s.Code == "answer_withdrawn" })
			d.inv.Sources[i].Code = "unsafe"
		}},
		{"queued_english_baseline", func(d *actionreasonData) {
			d.entries[find(*d, "actionreason.held.initial_withdrawn")].EN = "authorization or scope changed; initial delivery withdrawn"
		}},
		{"missing_queued_ja", func(d *actionreasonData) { d.entries[find(*d, "actionreason.held.answer_withdrawn")].JA = "" }},
		{"missing_held_fallback", func(d *actionreasonData) {
			d.inv.Fallbacks = slices.DeleteFunc(d.inv.Fallbacks, func(fb actionreasonFallback) bool { return fb.ID == "actionreason.held.unknown" })
		}},
		{"fallback_with_params", func(d *actionreasonData) {
			d.inv.Fallbacks = append(d.inv.Fallbacks, actionreasonFallback{ID: "actionreason.proposal.plugin_stopped", Why: "x",
				Consumers: d.inv.Fallbacks[0].Consumers})
		}},
	} {
		t.Run(change.name, func(t *testing.T) {
			d := actionreasonLoad(t)
			change.edit(&d)
			err := actionreasonCheck(d)
			if err == nil {
				t.Fatal("changed catalog accepted")
			}
			t.Log(err)
		})
	}
}

// A source branch that is in no inventory row is detected: the check runs
// against a copy of the scoped files, unchanged and then with one more
// refusal reason in heldRefusalReason and one more machine_action text.
func TestActionReasonCatalogDetectsNewSourceBranch(t *testing.T) {
	d := actionreasonLoad(t)
	// Every copy starts from the real source, so each case adds only its own branch.
	pristine := actionreasonRoot
	copyTree := func(edit func(path string, b []byte) []byte) string {
		dir := t.TempDir()
		for _, path := range []string{"internal/core/proposal.go", "internal/core/deferred_proposal.go", "internal/core/away.go",
			"internal/core/attachments.go", "internal/chat/show.go", "internal/chat/proposal_reason.go", "internal/chat/held_reason.go"} {
			b, err := os.ReadFile(filepath.Join(pristine, path))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(path)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, path), edit(path, b), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	defer func() { actionreasonRoot = pristine }()
	actionreasonRoot = copyTree(func(_ string, b []byte) []byte { return b })
	if err := actionreasonCheck(d); err != nil {
		t.Fatalf("unchanged copy refused: %v", err)
	}
	for _, added := range []struct{ path, old, new string }{
		{"internal/core/away.go", "\tcase errors.Is(err, ErrNotOpen):\n", "\tcase errors.Is(err, ErrClosed):\n\t\treturn \"the thread was closed\"\n\tcase errors.Is(err, ErrNotOpen):\n"},
		{"internal/core/away.go", "\tcase InitialWithdrawn:\n", "\tcase ClosedWithdrawn:\n\t\treturn heldRefusal{\"closed_withdrawn\", \"the thread was closed\"}\n\tcase InitialWithdrawn:\n"},
		{"internal/core/proposal.go", "\tcase errors.Is(err, ErrForbidden):\n", "\tcase errors.Is(err, ErrMachineUnchecked):\n\t\treturn proposalFailed, \"the machine is unchecked\"\n\tcase errors.Is(err, ErrForbidden):\n"},
		{"internal/chat/show.go", "\t\tif d.State == \"refused\" {\n", "\t\tif d.State == \"withdrawn\" {\n\t\t\treturn row(surface.Message{Text: \"Withdrawn: \" + d.Reason}), nil\n\t\t}\n\t\tif d.State == \"refused\" {\n"},
	} {
		t.Run(added.path, func(t *testing.T) {
			actionreasonRoot = copyTree(func(path string, b []byte) []byte {
				if path != added.path {
					return b
				}
				if bytes.Count(b, []byte(added.old)) != 1 {
					t.Fatalf("anchor not found once in %s", path)
				}
				return bytes.Replace(b, []byte(added.old), []byte(added.new), 1)
			})
			if err := actionreasonCheck(d); err == nil || !strings.Contains(err.Error(), added.path+" ") || !strings.Contains(err.Error(), "differs from current source") {
				t.Fatalf("added source branch not detected: %v", err)
			}
		})
	}
}
