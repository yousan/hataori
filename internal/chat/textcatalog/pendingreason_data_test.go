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
	"slices"
	"strconv"
	"strings"
	"testing"
	"text/template"
	"unicode/utf8"
)

// Keep this family executable with only the standard library and its own data:
// go test pendingreason_data_test.go
// No catalog loader, sibling asset, driver, or runtime registration is needed.

const pendingreasonSHA = "a5f1fcd3c08934f34bc528b2b728464b3a694f26"

type pendingreasonEntry struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

// pendingreasonFact is one fact the notice states, as its fragment in each
// language: removing it from either translation fails the check.
type pendingreasonFact struct {
	Name string `json:"name"`
	EN   string `json:"en"`
	JA   string `json:"ja"`
}

type pendingreasonConsumer struct {
	Path       string `json:"path"`
	Symbol     string `json:"symbol"`
	Condition  string `json:"condition"`
	Expression string `json:"expression"`
	Why        string `json:"why"`
}

type pendingreasonSource struct {
	ID          string                `json:"id"`
	Code        string                `json:"code"`
	Path        string                `json:"path"`
	Symbol      string                `json:"symbol"`
	Literal     string                `json:"literal"`
	Occurrences int                   `json:"occurrences"`
	Facts       []pendingreasonFact   `json:"facts"`
	Consumer    pendingreasonConsumer `json:"consumer"`
}

type pendingreasonFallback struct {
	ID  string `json:"id"`
	Why string `json:"why"`
}

type pendingreasonExcluded struct {
	Family string `json:"family"`
	Why    string `json:"why"`
}

type pendingreasonInventory struct {
	SHA      string                  `json:"sha"`
	Sources  []pendingreasonSource   `json:"sources"`
	Fallback []pendingreasonFallback `json:"fallbacks"`
	Excluded []pendingreasonExcluded `json:"excluded_families"`
}

type pendingreasonExample struct {
	ID string `json:"id"`
	EN string `json:"en"`
	JA string `json:"ja"`
}

type pendingreasonData struct {
	entries  []pendingreasonEntry
	inv      pendingreasonInventory
	examples []pendingreasonExample
}

// The producers whose machine_action pending notices are scanned, and the
// chat file that maps codes to entries. Reading Go source avoids importing
// core, runner or chat, which would defeat this asset's independence.
var (
	pendingreasonRoot      = "../../.."
	pendingreasonProducers = []string{"internal/core", "internal/runner"}
	pendingreasonChatFile  = "internal/chat/pending_reason.go"
)

func pendingreasonReadJSON(t *testing.T, path string, out any) {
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
		t.Fatalf("%s: %v", path, err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		t.Fatalf("%s has trailing JSON: %v", path, err)
	}
}

func pendingreasonLoad(t *testing.T) pendingreasonData {
	t.Helper()
	var d pendingreasonData
	pendingreasonReadJSON(t, "data/pendingreason.json", &d.entries)
	pendingreasonReadJSON(t, "testdata/pendingreason/inventory.json", &d.inv)
	pendingreasonReadJSON(t, "testdata/pendingreason/examples.json", &d.examples)
	return d
}

func pendingreasonValidate(entries []pendingreasonEntry) error {
	if len(entries) == 0 {
		return errors.New("empty pendingreason family")
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if !strings.HasPrefix(e.ID, "pendingreason.") || len(e.ID) == len("pendingreason.") || seen[e.ID] {
			return fmt.Errorf("invalid or duplicate ID %q", e.ID)
		}
		seen[e.ID] = true
		// A pending reason is a fixed sentence: no parameter can carry
		// machine, person or agent words into it.
		if e.Kind != "text" || e.Params == nil || len(e.Params) != 0 {
			return fmt.Errorf("%s: must be text with no parameters", e.ID)
		}
		for _, text := range []string{e.EN, e.JA} {
			if !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
				return fmt.Errorf("%s: missing language", e.ID)
			}
			if strings.Contains(text, "{{") || strings.Contains(text, "}}") {
				return fmt.Errorf("%s: a fixed sentence has no template actions", e.ID)
			}
		}
	}
	return nil
}

func pendingreasonRender(text string) (string, error) {
	tmpl, err := template.New("pendingreason").Option("missingkey=error").Parse(text)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, map[string]string{}); err != nil {
		return "", err
	}
	return out.String(), nil
}

func pendingreasonFormat(n ast.Node) string {
	var b bytes.Buffer
	if err := format.Node(&b, token.NewFileSet(), n); err != nil {
		return "<unformattable>"
	}
	return b.String()
}

func pendingreasonFile(path string) (*ast.File, error) {
	return parser.ParseFile(token.NewFileSet(), filepath.Join(pendingreasonRoot, path), nil, 0)
}

// pendingreasonSite is one machine_action pending notice a producer writes:
// a map literal with "state": "pending" and a literal "reason".
type pendingreasonSite struct{ path, symbol, literal string }

// pendingreasonSites returns every pending notice in the producers' non-test
// Go files, with how often each is written. A pending map without a literal
// reason is an error: its words could not be checked.
func pendingreasonSites() (map[pendingreasonSite]int, error) {
	sites := map[pendingreasonSite]int{}
	for _, dir := range pendingreasonProducers {
		names, err := filepath.Glob(filepath.Join(pendingreasonRoot, dir, "*.go"))
		if err != nil {
			return nil, err
		}
		if len(names) == 0 {
			return nil, fmt.Errorf("%s has no Go files", dir)
		}
		for _, name := range names {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			path := filepath.ToSlash(filepath.Join(dir, filepath.Base(name)))
			f, err := pendingreasonFile(path)
			if err != nil {
				return nil, err
			}
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				var bad error
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					lit, ok := n.(*ast.CompositeLit)
					if !ok {
						return true
					}
					fields := map[string]ast.Expr{}
					for _, el := range lit.Elts {
						if kv, ok := el.(*ast.KeyValueExpr); ok {
							if k, ok := kv.Key.(*ast.BasicLit); ok && k.Kind == token.STRING {
								key, _ := strconv.Unquote(k.Value)
								fields[key] = kv.Value
							}
						}
					}
					if state, ok := fields["state"]; !ok || pendingreasonFormat(state) != `"pending"` {
						return true
					}
					if _, ok := fields["reason"]; !ok {
						return true
					}
					reason, ok := fields["reason"].(*ast.BasicLit)
					if !ok || reason.Kind != token.STRING {
						bad = fmt.Errorf("%s %s: a pending notice whose reason is not a literal: %s", path, fn.Name.Name, pendingreasonFormat(lit))
						return false
					}
					text, err := strconv.Unquote(reason.Value)
					if err != nil {
						bad = err
						return false
					}
					sites[pendingreasonSite{path, fn.Name.Name, text}]++
					return true
				})
				if bad != nil {
					return nil, bad
				}
			}
		}
	}
	return sites, nil
}

// pendingreasonConsumerFound reports whether c.Symbol in c.Path still has an
// if statement with c.Condition whose body holds c.Expression.
func pendingreasonConsumerFound(c pendingreasonConsumer) (bool, error) {
	f, err := pendingreasonFile(c.Path)
	if err != nil {
		return false, err
	}
	cond, err := parser.ParseExpr(c.Condition)
	if err != nil {
		return false, err
	}
	expr, err := parser.ParseExpr(c.Expression)
	if err != nil {
		return false, err
	}
	wantCond, wantExpr := pendingreasonFormat(cond), pendingreasonFormat(expr)
	found := false
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != c.Symbol || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			s, ok := n.(*ast.IfStmt)
			if !ok || pendingreasonFormat(s.Cond) != wantCond {
				return !found
			}
			ast.Inspect(s.Body, func(n ast.Node) bool {
				if e, ok := n.(ast.Expr); ok && pendingreasonFormat(e) == wantExpr {
					found = true
				}
				return !found
			})
			return !found
		})
	}
	return found, nil
}

// pendingreasonChat reads the chat's map literal from codes to entries and
// its generic entry's constant.
func pendingreasonChat() (codes map[string]string, generic string, err error) {
	f, err := pendingreasonFile(pendingreasonChatFile)
	if err != nil {
		return nil, "", err
	}
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gen.Specs {
			v, ok := spec.(*ast.ValueSpec)
			if !ok || len(v.Names) != 1 || len(v.Values) != 1 {
				continue
			}
			switch v.Names[0].Name {
			case "pendingReasonIDs":
				lit, ok := v.Values[0].(*ast.CompositeLit)
				if !ok {
					return nil, "", errors.New("pendingReasonIDs is not a map literal")
				}
				codes = map[string]string{}
				for _, el := range lit.Elts {
					kv, ok := el.(*ast.KeyValueExpr)
					if !ok {
						return nil, "", errors.New("pendingReasonIDs is not a map literal")
					}
					k, err1 := strconv.Unquote(pendingreasonFormat(kv.Key))
					id, err2 := strconv.Unquote(pendingreasonFormat(kv.Value))
					if err1 != nil || err2 != nil {
						return nil, "", errors.New("pendingReasonIDs holds a value that is not a literal")
					}
					codes[k] = id
				}
			case "pendingReasonGeneric":
				if generic, err = strconv.Unquote(pendingreasonFormat(v.Values[0])); err != nil {
					return nil, "", errors.New("pendingReasonGeneric is not a literal")
				}
			}
		}
	}
	if codes == nil || generic == "" {
		return nil, "", fmt.Errorf("%s lost pendingReasonIDs or pendingReasonGeneric", pendingreasonChatFile)
	}
	return codes, generic, nil
}

// pendingreasonCheck validates the catalog against the inventory, the current
// source and the examples; it returns the first difference.
func pendingreasonCheck(d pendingreasonData) error {
	if err := pendingreasonValidate(d.entries); err != nil {
		return err
	}
	if d.inv.SHA != pendingreasonSHA {
		return fmt.Errorf("inventory names SHA %q", d.inv.SHA)
	}
	byID := map[string]pendingreasonEntry{}
	for _, e := range d.entries {
		byID[e.ID] = e
	}
	covered := map[string]bool{}
	cover := func(id string) error {
		if _, ok := byID[id]; !ok || covered[id] {
			return fmt.Errorf("invalid or repeated inventory row %s", id)
		}
		covered[id] = true
		return nil
	}

	// Every pending notice a producer writes is one inventory source, with
	// its English byte for byte, and nothing else is.
	current, err := pendingreasonSites()
	if err != nil {
		return err
	}
	listed := map[pendingreasonSite]int{}
	codes := map[string]string{}
	for _, s := range d.inv.Sources {
		if err := cover(s.ID); err != nil {
			return err
		}
		e := byID[s.ID]
		if s.Code == "" || s.ID != "pendingreason."+s.Code {
			return fmt.Errorf("%s: code %q does not name its entry", s.ID, s.Code)
		}
		codes[s.Code] = s.ID
		if s.Literal != e.EN {
			return fmt.Errorf("%s: English differs from the producer's words:\n got %q\nwant %q", s.ID, e.EN, s.Literal)
		}
		if s.Occurrences < 1 {
			return fmt.Errorf("%s: no occurrences", s.ID)
		}
		listed[pendingreasonSite{s.Path, s.Symbol, s.Literal}] += s.Occurrences
		if len(s.Facts) == 0 {
			return fmt.Errorf("%s: no facts", s.ID)
		}
		for _, fact := range s.Facts {
			if fact.EN == "" || fact.JA == "" || !strings.Contains(e.EN, fact.EN) || !strings.Contains(e.JA, fact.JA) {
				return fmt.Errorf("%s: a translation lost the fact %q", s.ID, fact.Name)
			}
		}
		c := s.Consumer
		if !strings.HasPrefix(c.Path, "internal/chat/") || strings.TrimSpace(c.Why) == "" {
			return fmt.Errorf("%s: invalid consumer", s.ID)
		}
		if ok, err := pendingreasonConsumerFound(c); err != nil {
			return err
		} else if !ok {
			return fmt.Errorf("%s: chat consumer disappeared: %s %s", s.ID, c.Symbol, c.Expression)
		}
	}
	if !reflect.DeepEqual(listed, current) {
		return fmt.Errorf("inventory %v differs from current source %v", listed, current)
	}

	// The fallback has no producer's words: the catalog is its only English.
	fallbacks := map[string]bool{}
	for _, fb := range d.inv.Fallback {
		if err := cover(fb.ID); err != nil {
			return err
		}
		if strings.TrimSpace(fb.Why) == "" {
			return fmt.Errorf("%s: fallback without a reason", fb.ID)
		}
		fallbacks[fb.ID] = true
	}
	if len(covered) != len(byID) {
		return errors.New("inventory must cover every catalog entry exactly once")
	}

	// The chat maps exactly the inventory's codes, and its generic entry is
	// the one fallback.
	chatCodes, generic, err := pendingreasonChat()
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(chatCodes, codes) {
		return fmt.Errorf("chat maps codes %v; the inventory gives %v", chatCodes, codes)
	}
	if len(fallbacks) != 1 || !fallbacks[generic] {
		return fmt.Errorf("chat's generic entry %q is not the inventory's one fallback %v", generic, fallbacks)
	}

	// The other families are reused or excluded by name: they exist, and
	// none already holds this family's words.
	if len(d.inv.Excluded) == 0 {
		return errors.New("no excluded families")
	}
	for _, x := range d.inv.Excluded {
		if strings.TrimSpace(x.Why) == "" || x.Family == "pendingreason" {
			return fmt.Errorf("invalid exclusion %q", x.Family)
		}
		b, err := os.ReadFile(filepath.Join("data", x.Family+".json"))
		if err != nil {
			return fmt.Errorf("excluded family %s: %v", x.Family, err)
		}
		var other []pendingreasonEntry
		if err := json.Unmarshal(b, &other); err != nil {
			return fmt.Errorf("excluded family %s: %v", x.Family, err)
		}
		for _, o := range other {
			for _, e := range d.entries {
				if o.EN == e.EN || o.JA == e.JA {
					return fmt.Errorf("%s duplicates %s", o.ID, e.ID)
				}
			}
		}
	}

	// Examples: both languages render as recorded, and cover every entry.
	seen := map[string]bool{}
	for _, ex := range d.examples {
		e, ok := byID[ex.ID]
		if !ok || seen[ex.ID] {
			return fmt.Errorf("invalid or repeated example %s", ex.ID)
		}
		seen[ex.ID] = true
		en, err := pendingreasonRender(e.EN)
		if err != nil {
			return err
		}
		ja, err := pendingreasonRender(e.JA)
		if err != nil {
			return err
		}
		if en != ex.EN || ja != ex.JA {
			return fmt.Errorf("%s: example differs:\nen %q\nwant %q\nja %q\nwant %q", ex.ID, en, ex.EN, ja, ex.JA)
		}
	}
	if len(seen) != len(byID) {
		return errors.New("examples must cover every entry")
	}
	return nil
}

func TestPendingReasonCatalogData(t *testing.T) {
	if err := pendingreasonCheck(pendingreasonLoad(t)); err != nil {
		t.Fatal(err)
	}
}

func TestPendingReasonCatalogRejectsChanges(t *testing.T) {
	find := func(d pendingreasonData, id string) int {
		i := slices.IndexFunc(d.entries, func(e pendingreasonEntry) bool { return e.ID == id })
		if i < 0 {
			t.Fatalf("missing %s", id)
		}
		return i
	}
	const unavailable, unknown = "pendingreason.machine_unavailable", "pendingreason.unknown"
	for _, change := range []struct {
		name string
		edit func(*pendingreasonData)
	}{
		{"english_without_stop_qualification", func(d *pendingreasonData) {
			i := find(*d, unavailable)
			d.entries[i].EN = strings.TrimSuffix(d.entries[i].EN, " No pending stop has stopped anything.")
		}},
		{"japanese_without_stop_qualification", func(d *pendingreasonData) {
			i := find(*d, unavailable)
			d.entries[i].JA = strings.Replace(d.entries[i].JA, "保留中の停止は、まだ何も停止していません。", "", 1)
		}},
		{"japanese_without_reconciliation", func(d *pendingreasonData) {
			i := find(*d, unavailable)
			d.entries[i].JA = strings.Replace(d.entries[i].JA, "受け付けた操作は、状態の照合が済むまで待機します。", "", 1)
		}},
		{"english_punctuation", func(d *pendingreasonData) {
			i := find(*d, unavailable)
			d.entries[i].EN = strings.Replace(d.entries[i].EN, "; ", ". ", 1)
		}},
		{"missing_ja", func(d *pendingreasonData) { d.entries[find(*d, unknown)].JA = "" }},
		{"parameter", func(d *pendingreasonData) {
			i := find(*d, unknown)
			d.entries[i].EN, d.entries[i].JA, d.entries[i].Params = "Waiting: {{.reason}}", "待機中: {{.reason}}", []string{"reason"}
		}},
		{"null_params", func(d *pendingreasonData) { d.entries[find(*d, unknown)].Params = nil }},
		{"button", func(d *pendingreasonData) { d.entries[find(*d, unknown)].Kind = "button" }},
		{"duplicate_id", func(d *pendingreasonData) { d.entries = append(d.entries, d.entries[0]) }},
		{"swapped_ja", func(d *pendingreasonData) {
			i, j := find(*d, unavailable), find(*d, unknown)
			d.entries[i].JA, d.entries[j].JA = d.entries[j].JA, d.entries[i].JA
		}},
		{"wrong_sha", func(d *pendingreasonData) { d.inv.SHA = strings.Repeat("0", 40) }},
		{"wrong_code", func(d *pendingreasonData) { d.inv.Sources[0].Code = "unavailable" }},
		{"wrong_symbol", func(d *pendingreasonData) { d.inv.Sources[0].Symbol = "DispatchHeld" }},
		{"wrong_occurrences", func(d *pendingreasonData) { d.inv.Sources[0].Occurrences = 2 }},
		{"missing_source", func(d *pendingreasonData) { d.inv.Sources = nil }},
		{"missing_fallback", func(d *pendingreasonData) { d.inv.Fallback = nil }},
		{"missing_fact", func(d *pendingreasonData) { d.inv.Sources[0].Facts = nil }},
		{"wrong_consumer", func(d *pendingreasonData) { d.inv.Sources[0].Consumer.Condition = `d.State == "refused"` }},
		{"missing_exclusions", func(d *pendingreasonData) { d.inv.Excluded = nil }},
		{"unknown_excluded_family", func(d *pendingreasonData) { d.inv.Excluded[0].Family = "nosuchfamily" }},
		{"missing_example", func(d *pendingreasonData) { d.examples = d.examples[1:] }},
		{"wrong_example", func(d *pendingreasonData) { d.examples[0].JA = "待機しています。" }},
	} {
		t.Run(change.name, func(t *testing.T) {
			d := pendingreasonLoad(t)
			change.edit(&d)
			err := pendingreasonCheck(d)
			if err == nil {
				t.Fatal("changed catalog accepted")
			}
			t.Log(err)
		})
	}
}

// A producer's new or changed pending notice, a lost consumer, and a changed
// chat mapping are detected: the check runs against a copy of the scanned
// files, unchanged and then with one edit.
func TestPendingReasonCatalogDetectsSourceChanges(t *testing.T) {
	d := pendingreasonLoad(t)
	pristine := pendingreasonRoot
	defer func() { pendingreasonRoot = pristine }()
	var files []string
	for _, dir := range pendingreasonProducers {
		names, err := filepath.Glob(filepath.Join(pristine, dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range names {
			if !strings.HasSuffix(name, "_test.go") {
				files = append(files, filepath.ToSlash(filepath.Join(dir, filepath.Base(name))))
			}
		}
	}
	files = append(files, "internal/chat/show.go", pendingreasonChatFile)
	copyTree := func(edit func(path string, b []byte) []byte) string {
		dir := t.TempDir()
		for _, path := range files {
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
	pendingreasonRoot = copyTree(func(_ string, b []byte) []byte { return b })
	if err := pendingreasonCheck(d); err != nil {
		t.Fatalf("unchanged copy refused: %v", err)
	}
	const notice = `"reason": "The machine is unavailable; accepted actions wait for reconciliation. No pending stop has stopped anything."`
	for _, change := range []struct{ name, path, old, new string }{
		{"changed_words", "internal/core/away.go", notice, `"reason": "The machine is unavailable; accepted actions wait for reconciliation."`},
		{"computed_words", "internal/core/away.go", notice, `"reason": "The machine is unavailable" + "."`},
		{"new_pending_producer", "internal/runner/away.go",
			`data, _ := json.Marshal(map[string]any{"action": "answer", "state": "refused", "reason": reason, "reason_code": code})`,
			`data, _ := json.Marshal(map[string]any{"action": "answer", "state": "pending", "reason": "waiting for the worker"})`},
		{"lost_consumer", "internal/chat/show.go", "return row(surface.Message{Text: f.pendingNotice(e.Scope, d)}), nil\n\t\t}\n\t\tif d.State == \"refused\"",
			"return nil, nil\n\t\t}\n\t\tif d.State == \"refused\""},
		{"chat_code", pendingreasonChatFile, `"machine_unavailable": "pendingreason.machine_unavailable"`,
			`"unavailable": "pendingreason.machine_unavailable"`},
	} {
		t.Run(change.name, func(t *testing.T) {
			pendingreasonRoot = copyTree(func(path string, b []byte) []byte {
				if path != change.path {
					return b
				}
				if bytes.Count(b, []byte(change.old)) != 1 {
					t.Fatalf("anchor not found once in %s", path)
				}
				return bytes.Replace(b, []byte(change.old), []byte(change.new), 1)
			})
			err := pendingreasonCheck(d)
			if err == nil {
				t.Fatal("source change not detected")
			}
			t.Log(err)
		})
	}
}
