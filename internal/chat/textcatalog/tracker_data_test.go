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
	"unicode/utf8"
)

// This family needs only the standard library and its own files:
// go test tracker_data_test.go
// No loader, sibling asset, driver or runtime wiring is used. The English
// oracle reads the frozen pre-localization producer's Go source; it never runs chat code.
const trackerDataSHA = "f5dc798704a92553ac1ce0a26e3f8a3aa938f4c8"

// trackerDataPostFreeze enumerates the status states trackerMessage gained
// after the producer was frozen, each with the issue that added it. Their
// wording is declared in testdata/tracker/post-freeze.json, never attributed
// to the frozen producer or its inspected SHA.
var trackerDataPostFreeze = map[string]int{"owner_changed": 1993}

type trackerDataEntry struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

type trackerDataSource struct {
	ID       string            `json:"id"`
	SHA      string            `json:"inspected_sha"`
	File     string            `json:"file"`
	Function string            `json:"function"`
	Original []string          `json:"original"`
	Consumer string            `json:"consumer"`
	Bindings map[string]string `json:"bindings"`
	State    *string           `json:"state,omitempty"`
	Outcome  string            `json:"outcome,omitempty"`
}

type trackerDataInventory struct {
	Provenance string              `json:"provenance"`
	Sources    []trackerDataSource `json:"sources"`
	Excluded   []struct {
		Literal string `json:"literal"`
		Reason  string `json:"reason"`
	} `json:"excluded_literals"`
	Exclusions []struct {
		File     string `json:"file"`
		Function string `json:"function"`
		Content  string `json:"content"`
		Reason   string `json:"reason"`
	} `json:"exclusions"`
	Composition []string `json:"composition"`
	Limits      []struct {
		File     string `json:"file"`
		Function string `json:"function"`
		Max      int    `json:"max_code_points"`
	} `json:"button_limits"`
	RuntimeBoundary string `json:"runtime_boundary"`
}

// A part is either a catalog entry or a language-independent literal from the
// producer (a newline joiner or an opaque configured value).
type trackerDataPart struct {
	ID       string            `json:"id,omitempty"`
	Values   map[string]string `json:"values,omitempty"`
	ValueIDs map[string]string `json:"value_ids,omitempty"`
	Literal  *string           `json:"literal,omitempty"`
}

type trackerDataExample struct {
	Name  string            `json:"name"`
	Parts []trackerDataPart `json:"parts"`
	EN    string            `json:"en"`
	JA    string            `json:"ja"`
}

// A post-freeze state carries its own English and Japanese oracle and one
// example; the validator compares the catalog with it, not the reverse.
type trackerDataPostFreezeState struct {
	ID       string `json:"id"`
	Issue    int    `json:"issue"`
	File     string `json:"file"`
	Function string `json:"function"`
	Consumer string `json:"consumer"`
	State    string `json:"state"`
	Outcome  string `json:"outcome"`
	EN       string `json:"en"`
	JA       string `json:"ja"`
	Example  struct {
		Host string `json:"host"`
		EN   string `json:"en"`
		JA   string `json:"ja"`
	} `json:"example"`
}

type trackerDataPostFreezeSet struct {
	Provenance string                       `json:"provenance"`
	States     []trackerDataPostFreezeState `json:"states"`
}

type trackerDataSet struct {
	entries    []trackerDataEntry
	inventory  trackerDataInventory
	examples   []trackerDataExample
	postFreeze trackerDataPostFreezeSet
}

var trackerDataField = regexp.MustCompile(`\{\{\.([A-Za-z_][A-Za-z0-9_]*)\}\}`)
var trackerDataName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
var trackerDataSuffix = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`)

func trackerDataDecode(raw []byte, out any) error {
	if !utf8.Valid(raw) {
		return fmt.Errorf("not UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("expected one JSON value")
	}
	return nil
}

func trackerDataRead(t *testing.T, path string, out any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := trackerDataDecode(raw, out); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func trackerDataLoad(t *testing.T) trackerDataSet {
	t.Helper()
	var s trackerDataSet
	trackerDataRead(t, "data/tracker.json", &s.entries)
	trackerDataRead(t, "testdata/tracker/source-inventory.json", &s.inventory)
	trackerDataRead(t, "testdata/tracker/examples.json", &s.examples)
	trackerDataRead(t, "testdata/tracker/post-freeze.json", &s.postFreeze)
	return s
}

// trackerDataClone deep-copies a set so a mutation cannot leak between cases.
func trackerDataClone(t *testing.T, s trackerDataSet) trackerDataSet {
	t.Helper()
	var c trackerDataSet
	for _, pair := range []struct{ from, to any }{{s.entries, &c.entries}, {s.inventory, &c.inventory}, {s.examples, &c.examples}, {s.postFreeze, &c.postFreeze}} {
		raw, err := json.Marshal(pair.from)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, pair.to); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func trackerDataFields(text string) ([]string, error) {
	if !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("missing or invalid text")
	}
	rest := trackerDataField.ReplaceAllString(text, "")
	if strings.Contains(rest, "{{") || strings.Contains(rest, "}}") {
		return nil, fmt.Errorf("only single-field placeholders are allowed")
	}
	fields := []string{}
	for _, m := range trackerDataField.FindAllStringSubmatch(text, -1) {
		fields = append(fields, m[1])
	}
	slices.Sort(fields)
	return slices.Compact(fields), nil
}

func trackerDataValidate(entries []trackerDataEntry, maxButton int) error {
	if len(entries) == 0 {
		return fmt.Errorf("empty tracker family")
	}
	seen := map[string]bool{}
	for _, e := range entries {
		if !strings.HasPrefix(e.ID, "tracker.") || !trackerDataSuffix.MatchString(strings.TrimPrefix(e.ID, "tracker.")) || seen[e.ID] {
			return fmt.Errorf("invalid or duplicate ID %q", e.ID)
		}
		seen[e.ID] = true
		if e.Kind != "text" && e.Kind != "button" && e.Kind != "description" {
			return fmt.Errorf("%s: invalid kind", e.ID)
		}
		if e.Params == nil {
			return fmt.Errorf("%s: params must be an array", e.ID)
		}
		declared := slices.Clone(e.Params)
		slices.Sort(declared)
		for i, p := range declared {
			if !trackerDataName.MatchString(p) || i > 0 && declared[i-1] == p {
				return fmt.Errorf("%s: invalid or duplicate parameter", e.ID)
			}
		}
		for _, text := range []string{e.EN, e.JA} {
			fields, err := trackerDataFields(text)
			if err != nil {
				return fmt.Errorf("%s: %v", e.ID, err)
			}
			if !reflect.DeepEqual(fields, declared) {
				return fmt.Errorf("%s: template fields differ from declared parameters", e.ID)
			}
			if e.Kind == "button" && utf8.RuneCountInString(text) > maxButton {
				return fmt.Errorf("%s: button exceeds %d code points", e.ID, maxButton)
			}
		}
	}
	return nil
}

// trackerDataRender substitutes each field once in a single pass; inserted
// values are never scanned again.
func trackerDataRender(e trackerDataEntry, lang string, values map[string]string) (string, error) {
	if len(values) != len(e.Params) {
		return "", fmt.Errorf("%s: parameters must match", e.ID)
	}
	for _, p := range e.Params {
		if _, ok := values[p]; !ok {
			return "", fmt.Errorf("%s: parameters must match", e.ID)
		}
	}
	text := e.EN
	switch lang {
	case "en":
	case "ja":
		text = e.JA
	default:
		return "", fmt.Errorf("unsupported language")
	}
	return trackerDataField.ReplaceAllStringFunc(text, func(field string) string {
		return values[field[3:len(field)-2]]
	}), nil
}

func trackerDataCode(n ast.Node) string {
	var b bytes.Buffer
	if err := format.Node(&b, token.NewFileSet(), n); err != nil {
		return "<unformattable>"
	}
	return b.String()
}

func trackerDataCanonical(expr string) (ast.Expr, string, error) {
	e, err := parser.ParseExpr(expr)
	if err != nil {
		return nil, "", err
	}
	return e, trackerDataCode(e), nil
}

// trackerDataEval reconstructs English from the producer's own literals,
// concatenations and fmt.Sprintf calls, given already formatted values for
// the bound operands. It is independent of the catalog text.
func trackerDataEval(expr ast.Expr, bindings, values map[string]string) (string, error) {
	if name, ok := bindings[trackerDataCode(expr)]; ok {
		v, exists := values[name]
		if !exists {
			return "", fmt.Errorf("missing value %s", name)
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
			x, err := trackerDataEval(e.X, bindings, values)
			if err != nil {
				return "", err
			}
			y, err := trackerDataEval(e.Y, bindings, values)
			return x + y, err
		}
	case *ast.CallExpr:
		if trackerDataCode(e.Fun) == "fmt.Sprintf" && len(e.Args) > 0 {
			layout, err := trackerDataEval(e.Args[0], bindings, values)
			if err != nil {
				return "", err
			}
			verbs := regexp.MustCompile(`%[a-z]`).FindAllString(layout, -1)
			if len(verbs) != len(e.Args)-1 {
				return "", fmt.Errorf("unsupported format %q", layout)
			}
			var args []any
			for i, arg := range e.Args[1:] {
				v, err := trackerDataEval(arg, bindings, values)
				if err != nil {
					return "", err
				}
				if verbs[i] == "%d" {
					n, err := strconv.Atoi(v)
					if err != nil {
						return "", err
					}
					args = append(args, n)
				} else {
					args = append(args, v)
				}
			}
			return fmt.Sprintf(layout, args...), nil
		}
	}
	return "", fmt.Errorf("unsupported producer expression %s", trackerDataCode(expr))
}

func trackerDataProducer(t *testing.T) *ast.FuncDecl {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "testdata/tracker/english-producer.go.txt", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range f.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "trackerMessage" {
			return fn
		}
	}
	t.Fatal("trackerMessage disappeared; reinspect the inventory")
	return nil
}

func trackerDataLiterals(node ast.Node) ([]string, error) {
	var out []string
	var failed error
	ast.Inspect(node, func(n ast.Node) bool {
		if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			s, err := strconv.Unquote(lit.Value)
			if err != nil {
				failed = err
			}
			out = append(out, s)
		}
		return true
	})
	return out, failed
}

// trackerDataCheck validates the catalog, inventory and examples against each
// other and against the producer. Tests mutate copies to prove each check.
func trackerDataCheck(s trackerDataSet, producer *ast.FuncDecl) error {
	inv := s.inventory
	limit := 0
	for _, l := range inv.Limits {
		if l.File == "" || l.Function == "" || l.Max <= 0 {
			return fmt.Errorf("button limit without its source")
		}
		if limit == 0 || l.Max < limit {
			limit = l.Max
		}
	}
	if len(inv.Limits) != 2 || limit != 75 {
		return fmt.Errorf("the committed Discord (80) and Slack (75) button limits must stay explicit")
	}
	if err := trackerDataValidate(s.entries, limit); err != nil {
		return err
	}
	if inv.Provenance == "" || inv.RuntimeBoundary == "" || len(inv.Composition) == 0 {
		return fmt.Errorf("inventory must state provenance, composition and runtime boundary")
	}
	byID := map[string]trackerDataEntry{}
	for _, e := range s.entries {
		byID[e.ID] = e
	}

	// Every expression this function contains, in canonical form.
	present := map[string]bool{}
	ast.Inspect(producer.Body, func(n ast.Node) bool {
		if e, ok := n.(ast.Expr); ok {
			present[trackerDataCode(e)] = true
		}
		return true
	})

	sources := map[string]trackerDataSource{}
	covered := map[string]bool{}
	states := map[string]string{}
	for _, src := range inv.Sources {
		e, ok := byID[src.ID]
		if !ok || sources[src.ID].ID != "" {
			return fmt.Errorf("inventory row %q has no entry or repeats", src.ID)
		}
		if src.SHA != trackerDataSHA || src.File != "internal/chat/report_tracker.go" || src.Function != "trackerMessage" || src.Consumer == "" || len(src.Original) == 0 {
			return fmt.Errorf("%s: inventory row must name the SHA, file, function, original and consumer", src.ID)
		}
		bound := []string{}
		for expr, param := range src.Bindings {
			if _, canonical, err := trackerDataCanonical(expr); err != nil || canonical != expr {
				return fmt.Errorf("%s: binding %q is not a canonical Go expression", src.ID, expr)
			}
			bound = append(bound, param)
		}
		slices.Sort(bound)
		params := slices.Clone(e.Params)
		slices.Sort(params)
		if !reflect.DeepEqual(bound, params) {
			return fmt.Errorf("%s: bound producer values differ from declared parameters", src.ID)
		}
		for _, original := range src.Original {
			expr, canonical, err := trackerDataCanonical(original)
			if err != nil {
				return fmt.Errorf("%s: %v", src.ID, err)
			}
			if !present[canonical] {
				return fmt.Errorf("%s: producer no longer contains %s; reinspect wording and inventory", src.ID, canonical)
			}
			literals, err := trackerDataLiterals(expr)
			if err != nil {
				return err
			}
			for _, l := range literals {
				covered[l] = true
			}
		}
		if src.State != nil {
			if _, dup := states[*src.State]; dup {
				return fmt.Errorf("state %q is mapped twice", *src.State)
			}
			states[*src.State] = src.Original[0]
		}
		if err := trackerDataOutcome(e, src.Outcome); err != nil {
			return err
		}
		sources[src.ID] = src
	}

	// Every stored state in the producer's status table maps to one entry.
	var table *ast.CompositeLit
	ast.Inspect(producer.Body, func(n ast.Node) bool {
		if c, ok := n.(*ast.CompositeLit); ok && trackerDataCode(c.Type) == "map[string]string" {
			table = c
		}
		return true
	})
	if table == nil {
		return fmt.Errorf("status table disappeared; reinspect the inventory")
	}
	sourceStates := map[string]string{}
	for _, elt := range table.Elts {
		kv := elt.(*ast.KeyValueExpr)
		key, err := trackerDataEval(kv.Key, nil, nil)
		if err != nil {
			return err
		}
		sourceStates[key] = trackerDataCode(kv.Value)
	}
	if !reflect.DeepEqual(states, sourceStates) {
		return fmt.Errorf("status inventory differs from the producer's states: %v vs %v", states, sourceStates)
	}

	// Every literal in the function is a scoped message or an explicit exclusion.
	excluded := map[string]bool{}
	for _, x := range inv.Excluded {
		if x.Reason == "" || excluded[x.Literal] || covered[x.Literal] {
			return fmt.Errorf("excluded literal %q needs one reason and must not be a message", x.Literal)
		}
		excluded[x.Literal] = true
	}
	all, err := trackerDataLiterals(producer.Body)
	if err != nil {
		return err
	}
	inSource := map[string]bool{}
	for _, l := range all {
		inSource[l] = true
		if !covered[l] && !excluded[l] {
			return fmt.Errorf("producer literal %q is neither inventoried nor excluded", l)
		}
	}
	for l := range excluded {
		if !inSource[l] {
			return fmt.Errorf("stale excluded literal %q", l)
		}
	}
	for _, x := range inv.Exclusions {
		if x.File == "" || x.Function == "" || x.Content == "" || x.Reason == "" {
			return fmt.Errorf("every exclusion needs a source and a reason")
		}
	}

	// Examples: English equals both the catalog and the producer's own bytes;
	// Japanese is locked; every entry is exercised.
	exercised := map[string]bool{}
	names := map[string]bool{}
	for _, ex := range s.examples {
		if ex.Name == "" || names[ex.Name] || len(ex.Parts) == 0 {
			return fmt.Errorf("examples need unique names and parts")
		}
		names[ex.Name] = true
		var en, ja, original strings.Builder
		for _, p := range ex.Parts {
			if p.Literal != nil {
				if p.ID != "" || p.Values != nil || p.ValueIDs != nil {
					return fmt.Errorf("%s: a literal part has no entry", ex.Name)
				}
				en.WriteString(*p.Literal)
				ja.WriteString(*p.Literal)
				original.WriteString(*p.Literal)
				continue
			}
			e, ok := byID[p.ID]
			if !ok {
				return fmt.Errorf("%s: unknown entry %q", ex.Name, p.ID)
			}
			exercised[p.ID] = true
			for _, lang := range []struct {
				name string
				out  *strings.Builder
			}{{"en", &en}, {"ja", &ja}} {
				values := map[string]string{}
				for k, v := range p.Values {
					values[k] = v
				}
				for k, ref := range p.ValueIDs {
					exercised[ref] = true
					r, ok := byID[ref]
					if !ok || len(r.Params) != 0 {
						return fmt.Errorf("%s: value entry %q must exist and take no parameters", ex.Name, ref)
					}
					values[k], _ = trackerDataRender(r, lang.name, nil)
				}
				text, err := trackerDataRender(e, lang.name, values)
				if err != nil {
					return fmt.Errorf("%s: %v", ex.Name, err)
				}
				lang.out.WriteString(text)
				if lang.name == "en" {
					src := sources[p.ID]
					for _, o := range src.Original {
						expr, _, _ := trackerDataCanonical(o)
						text, err := trackerDataEval(expr, src.Bindings, values)
						if err != nil {
							return fmt.Errorf("%s/%s: %v", ex.Name, p.ID, err)
						}
						original.WriteString(text)
					}
				}
			}
		}
		if en.String() != original.String() {
			return fmt.Errorf("%s: catalog English %q differs from producer %q", ex.Name, en.String(), original.String())
		}
		if ex.EN != en.String() || ex.JA != ja.String() {
			return fmt.Errorf("%s: rendered text differs from the exact-byte example", ex.Name)
		}
	}
	post, err := trackerDataCheckPostFreeze(s, byID, sources, states, present)
	if err != nil {
		return err
	}
	if len(sources)+len(post) != len(byID) {
		return fmt.Errorf("inventory and post-freeze oracle must cover every entry exactly once")
	}
	for id := range post {
		exercised[id] = true
	}
	if len(exercised) != len(byID) {
		return fmt.Errorf("examples must exercise every entry")
	}
	return nil
}

// trackerDataOutcome checks that a status entry keeps its outcome in both
// languages.
func trackerDataOutcome(e trackerDataEntry, outcome string) error {
	switch outcome {
	case "":
	case "sent":
		if !strings.HasPrefix(e.EN, "Sent") || !strings.Contains(e.JA, "送信しました") {
			return fmt.Errorf("%s: a sent status must say it was sent", e.ID)
		}
	case "unconfirmed", "not_sent", "pending":
		if strings.Contains(e.EN, "Sent") || strings.Contains(e.JA, "送信しました") || strings.Contains(e.JA, "送信済み") {
			return fmt.Errorf("%s: an uncertain or unsent status must not claim success", e.ID)
		}
		marker := map[string]string{"unconfirmed": "未確認", "not_sent": "何も送信されていません", "pending": "送信"}[outcome]
		if !strings.Contains(e.JA, marker) {
			return fmt.Errorf("%s: Japanese must keep the %s outcome", e.ID, outcome)
		}
	default:
		return fmt.Errorf("%s: unknown outcome", e.ID)
	}
	return nil
}

// trackerDataCheckPostFreeze validates the explicitly enumerated states added
// after the freeze against their own declared oracle. It returns their IDs.
// The frozen producer's checks above stay as they were for every other entry.
func trackerDataCheckPostFreeze(s trackerDataSet, byID map[string]trackerDataEntry, sources map[string]trackerDataSource, frozenStates map[string]string, present map[string]bool) (map[string]bool, error) {
	if s.postFreeze.Provenance == "" {
		return nil, fmt.Errorf("post-freeze oracle must state its provenance")
	}
	suffix, ok := sources["tracker.attempt_destination"]
	if !ok || len(suffix.Original) != 1 {
		return nil, fmt.Errorf("post-freeze examples need the frozen attempt-destination suffix")
	}
	suffixExpr, _, err := trackerDataCanonical(suffix.Original[0])
	if err != nil {
		return nil, err
	}
	post := map[string]bool{}
	states := map[string]bool{}
	for _, x := range s.postFreeze.States {
		e, ok := byID[x.ID]
		if !ok || sources[x.ID].ID != "" || post[x.ID] {
			return nil, fmt.Errorf("post-freeze row %q has no entry or repeats a frozen or post-freeze row", x.ID)
		}
		if _, frozen := frozenStates[x.State]; frozen || present[strconv.Quote(x.EN)] {
			return nil, fmt.Errorf("%s: belongs to the frozen producer, not after it", x.ID)
		}
		if issue, ok := trackerDataPostFreeze[x.State]; !ok || issue != x.Issue {
			return nil, fmt.Errorf("post-freeze state %q is not enumerated for issue %d", x.State, x.Issue)
		}
		if x.ID != "tracker.status."+x.State || x.File != "internal/chat/report_tracker.go" || x.Function != "trackerMessage" || x.Consumer == "" {
			return nil, fmt.Errorf("%s: post-freeze row must name its status key, file, function and consumer", x.ID)
		}
		if len(e.Params) != 0 || e.Kind != "text" {
			return nil, fmt.Errorf("%s: a post-freeze status is parameterless text", x.ID)
		}
		if e.EN != x.EN || e.JA != x.JA {
			return nil, fmt.Errorf("%s: catalog differs from the post-freeze oracle", x.ID)
		}
		if err := trackerDataOutcome(e, x.Outcome); err != nil {
			return nil, err
		}
		if x.Outcome == "" || x.Outcome == "sent" {
			return nil, fmt.Errorf("%s: a post-freeze status is followed by the attempt destination", x.ID)
		}
		// English: the declared wording plus the frozen producer's own suffix.
		values := map[string]string{"host": x.Example.Host}
		tail, err := trackerDataEval(suffixExpr, suffix.Bindings, values)
		if err != nil {
			return nil, err
		}
		if x.Example.Host == "" || x.Example.EN != x.EN+tail {
			return nil, fmt.Errorf("%s: English example differs from the declared wording and frozen suffix", x.ID)
		}
		for _, lang := range []struct{ name, want string }{{"en", x.Example.EN}, {"ja", x.Example.JA}} {
			status, _ := trackerDataRender(e, lang.name, map[string]string{})
			tail, err := trackerDataRender(byID["tracker.attempt_destination"], lang.name, values)
			if err != nil {
				return nil, err
			}
			if status+tail != lang.want {
				return nil, fmt.Errorf("%s: rendered %s example differs from the post-freeze oracle", x.ID, lang.name)
			}
		}
		post[x.ID] = true
		states[x.State] = true
	}
	if len(states) != len(trackerDataPostFreeze) {
		return nil, fmt.Errorf("every enumerated post-freeze state needs one oracle row")
	}
	return post, nil
}

func TestTrackerDataInventoryAndExamples(t *testing.T) {
	if err := trackerDataCheck(trackerDataLoad(t), trackerDataProducer(t)); err != nil {
		t.Fatal(err)
	}
}

func TestTrackerDataLiteralParameters(t *testing.T) {
	values := []string{"", "日本語の値", `{{.host}} {{if .x}}never{{end}} {{printf "%s" .event}}`, "\"quoted\"\n\t$1 & <tag>"}
	for _, e := range trackerDataLoad(t).entries {
		for _, lang := range []string{"en", "ja"} {
			template := e.EN
			if lang == "ja" {
				template = e.JA
			}
			for _, value := range values {
				params := map[string]string{}
				for _, p := range e.Params {
					params[p] = value
				}
				got, err := trackerDataRender(e, lang, params)
				if err != nil {
					t.Fatal(err)
				}
				if want := trackerDataField.ReplaceAllLiteralString(template, value); got != want {
					t.Fatalf("%s/%s: value was not inserted literally once per field", e.ID, lang)
				}
			}
			if len(e.Params) > 0 {
				if _, err := trackerDataRender(e, lang, map[string]string{}); err == nil {
					t.Fatalf("%s: missing parameter accepted", e.ID)
				}
			}
			extra := map[string]string{"unexpected": "private"}
			for _, p := range e.Params {
				extra[p] = "x"
			}
			if _, err := trackerDataRender(e, lang, extra); err == nil {
				t.Fatalf("%s: extra parameter accepted", e.ID)
			}
		}
	}
}

func TestTrackerDataRejectsMutations(t *testing.T) {
	base := trackerDataLoad(t)
	producer := trackerDataProducer(t)
	index := func(s trackerDataSet, id string) int {
		for i, e := range s.entries {
			if e.ID == id {
				return i
			}
		}
		t.Fatalf("missing %s", id)
		return -1
	}
	check := func(name string, mutate func(*trackerDataSet)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			s := trackerDataClone(t, base)
			mutate(&s)
			if err := trackerDataCheck(s, producer); err == nil {
				t.Fatal("mutation accepted")
			}
		})
	}
	for _, e := range base.entries {
		id := e.ID
		check(id+"/missing-ja", func(s *trackerDataSet) { s.entries[index(*s, id)].JA = "" })
		check(id+"/english-punctuation", func(s *trackerDataSet) {
			i := index(*s, id)
			s.entries[i].EN = strings.Replace(s.entries[i].EN, ".", "!", 1) + "!"
		})
		check(id+"/removed", func(s *trackerDataSet) { s.entries = slices.Delete(s.entries, index(*s, id), index(*s, id)+1) })
	}
	check("ja-placeholder", func(s *trackerDataSet) {
		i := index(*s, "tracker.destination")
		s.entries[i].JA = strings.ReplaceAll(s.entries[i].JA, "{{.host}}", "{{.other}}")
	})
	check("en-placeholder", func(s *trackerDataSet) {
		i := index(*s, "tracker.available")
		s.entries[i].EN = strings.ReplaceAll(s.entries[i].EN, "{{.thread}}", "{{.count}}")
	})
	check("declared-parameter", func(s *trackerDataSet) { s.entries[index(*s, "tracker.available")].Params = []string{"count"} })
	check("renamed-parameter", func(s *trackerDataSet) {
		i := index(*s, "tracker.exact_event")
		s.entries[i].Params = []string{"payload"}
		s.entries[i].EN = strings.ReplaceAll(s.entries[i].EN, ".event", ".payload")
		s.entries[i].JA = strings.ReplaceAll(s.entries[i].JA, ".event", ".payload")
	})
	check("duplicate-id", func(s *trackerDataSet) { s.entries = append(s.entries, s.entries[0]) })
	check("foreign-id", func(s *trackerDataSet) { s.entries[0].ID = "report.disabled" })
	check("null-params", func(s *trackerDataSet) { s.entries[0].Params = nil })
	check("function", func(s *trackerDataSet) { s.entries[index(*s, "tracker.destination")].JA += `{{printf "%s" .host}}` })
	check("control-flow", func(s *trackerDataSet) { s.entries[index(*s, "tracker.destination")].JA += "{{if .host}}x{{end}}" })
	check("long-button", func(s *trackerDataSet) { s.entries[index(*s, "tracker.send_once")].JA = strings.Repeat("界", 76) })
	check("unconfirmed-claims-success", func(s *trackerDataSet) {
		s.entries[index(*s, "tracker.status.unconfirmed")].JA = "送信しました。"
	})
	check("not-sent-claims-success", func(s *trackerDataSet) { s.entries[index(*s, "tracker.status.no")].JA = "送信済みです。" })
	check("pending-claims-success", func(s *trackerDataSet) {
		s.entries[index(*s, "tracker.automatic_pending")].JA = "自動レポートを送信しました。"
	})
	check("english-example", func(s *trackerDataSet) { s.examples[0].EN += " " })
	check("japanese-example", func(s *trackerDataSet) { s.examples[0].JA = strings.TrimSuffix(s.examples[0].JA, "\n") })
	check("missing-inventory-row", func(s *trackerDataSet) { s.inventory.Sources = s.inventory.Sources[1:] })
	check("missing-state", func(s *trackerDataSet) {
		for i := range s.inventory.Sources {
			if s.inventory.Sources[i].State != nil && *s.inventory.Sources[i].State == "stopped" {
				s.inventory.Sources[i].State = nil
			}
		}
	})
	check("stale-original", func(s *trackerDataSet) { s.inventory.Sources[0].Original = []string{`"Tracker sending is off."`} })
	check("other-sha", func(s *trackerDataSet) { s.inventory.Sources[0].SHA = strings.Repeat("0", 40) })
	check("missing-consumer", func(s *trackerDataSet) { s.inventory.Sources[0].Consumer = "" })
	check("unexcluded-literal", func(s *trackerDataSet) { s.inventory.Excluded = s.inventory.Excluded[1:] })
	check("stale-exclusion", func(s *trackerDataSet) {
		s.inventory.Excluded = append(s.inventory.Excluded, s.inventory.Excluded[0])
		s.inventory.Excluded[len(s.inventory.Excluded)-1].Literal = "absent"
	})
	check("button-limit", func(s *trackerDataSet) { s.inventory.Limits = s.inventory.Limits[:1] })
	check("unused-entry", func(s *trackerDataSet) { s.examples = s.examples[:len(s.examples)-1] })
	// Post-freeze wording keeps its own attribution and oracle.
	owner := "owner_changed"
	check("post-freeze/misattributed-to-frozen-producer", func(s *trackerDataSet) {
		x := s.postFreeze.States[0]
		s.postFreeze.States = nil
		s.inventory.Sources = append(s.inventory.Sources, trackerDataSource{ID: x.ID, SHA: trackerDataSHA, File: x.File, Function: x.Function,
			Original: []string{strconv.Quote(x.EN)}, Consumer: x.Consumer, Bindings: map[string]string{}, State: &owner, Outcome: x.Outcome})
	})
	check("post-freeze/also-frozen-row", func(s *trackerDataSet) {
		x := s.postFreeze.States[0]
		s.inventory.Sources = append(s.inventory.Sources, trackerDataSource{ID: x.ID, SHA: trackerDataSHA, File: x.File, Function: x.Function,
			Original: []string{strconv.Quote(x.EN)}, Consumer: x.Consumer, Bindings: map[string]string{}})
	})
	check("post-freeze/missing-row", func(s *trackerDataSet) { s.postFreeze.States = nil })
	check("post-freeze/duplicate-row", func(s *trackerDataSet) {
		s.postFreeze.States = append(s.postFreeze.States, s.postFreeze.States[0])
	})
	check("post-freeze/unknown-new-entry", func(s *trackerDataSet) {
		s.entries = append(s.entries, trackerDataEntry{ID: "tracker.status.mystery", EN: "Nothing was sent.", JA: "何も送信されていません。", Params: []string{}, Kind: "text"})
	})
	check("post-freeze/unenumerated-state", func(s *trackerDataSet) {
		e := trackerDataEntry{ID: "tracker.status.mystery", EN: "Mystery. Nothing was sent.", JA: "謎。何も送信されていません。", Params: []string{}, Kind: "text"}
		s.entries = append(s.entries, e)
		x := s.postFreeze.States[0]
		x.ID, x.State, x.EN, x.JA = e.ID, "mystery", e.EN, e.JA
		x.Example.EN = e.EN + " Attempt destination: " + x.Example.Host + "."
		x.Example.JA = e.JA + "試行した送信先: " + x.Example.Host + "。"
		s.postFreeze.States = append(s.postFreeze.States, x)
	})
	check("post-freeze/frozen-state", func(s *trackerDataSet) { s.postFreeze.States[0].State = "stopped" })
	check("post-freeze/other-issue", func(s *trackerDataSet) { s.postFreeze.States[0].Issue = 1 })
	check("post-freeze/other-key", func(s *trackerDataSet) { s.postFreeze.States[0].ID = "tracker.status.stopped" })
	check("post-freeze/missing-consumer", func(s *trackerDataSet) { s.postFreeze.States[0].Consumer = "" })
	check("post-freeze/missing-provenance", func(s *trackerDataSet) { s.postFreeze.Provenance = "" })
	check("post-freeze/oracle-english", func(s *trackerDataSet) { s.postFreeze.States[0].EN += " " })
	check("post-freeze/oracle-japanese", func(s *trackerDataSet) { s.postFreeze.States[0].JA += "。" })
	check("post-freeze/claims-success", func(s *trackerDataSet) {
		ja := "送信しました。"
		s.entries[index(*s, "tracker.status.owner_changed")].JA = ja
		s.postFreeze.States[0].JA = ja
		s.postFreeze.States[0].Example.JA = ja + "試行した送信先: " + s.postFreeze.States[0].Example.Host + "。"
	})
	check("post-freeze/unknown-outcome", func(s *trackerDataSet) { s.postFreeze.States[0].Outcome = "maybe" })
	check("post-freeze/english-example", func(s *trackerDataSet) { s.postFreeze.States[0].Example.EN += " " })
	check("post-freeze/japanese-example", func(s *trackerDataSet) { s.postFreeze.States[0].Example.JA += " " })
	check("post-freeze/example-host", func(s *trackerDataSet) { s.postFreeze.States[0].Example.Host = "other.invalid" })
	for _, raw := range [][]byte{nil, []byte("null x"), []byte(`[{"id":"tracker.x","unknown":1}]`), {0xff}} {
		var entries []trackerDataEntry
		if trackerDataDecode(raw, &entries) == nil && trackerDataValidate(entries, 75) == nil {
			t.Errorf("malformed family accepted: %q", raw)
		}
	}
}
