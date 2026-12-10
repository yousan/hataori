package textcatalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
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
	"unicode/utf8"
)

// This asset family is verified independently of the loader and sibling assets.
type deliveryEntry struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

type deliverySource struct {
	ID          string   `json:"id"`
	Path        string   `json:"path"`
	Symbol      string   `json:"symbol"`
	Literals    []string `json:"source_literals"`
	Expressions []string `json:"expressions"`
	Consumer    string   `json:"consumer"`
}

type deliveryInventory struct {
	SHA        string           `json:"inspected_sha"`
	Entries    []deliverySource `json:"entries"`
	Reuse      []string         `json:"reuse"`
	Exclusions []string         `json:"exclusions"`
}

type deliveryExample struct {
	Name   string            `json:"name"`
	ID     string            `json:"id"`
	Values map[string]string `json:"values"`
	EN     string            `json:"en"`
	JA     string            `json:"ja"`
}

var deliveryParams = map[string][]string{
	"delivery.input_waiting": {"reason"}, "delivery.input_failed": {"reason"},
	"delivery.input_failed_text": {"reason", "text"}, "delivery.placed": {"machine"},
	"delivery.supervisor_now": {"thread"}, "delivery.supervisor_now_link": {"thread", "link"},
	"delivery.private_conversation": {}, "delivery.login_restored": {},
}
var deliveryField = regexp.MustCompile(`\{\{\.([A-Za-z_][A-Za-z0-9_]*)\}\}`)

func deliveryRead(t *testing.T, path string, out any) {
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
		t.Fatalf("trailing JSON: %v", err)
	}
}

func deliveryValidate(entries []deliveryEntry) error {
	seen := map[string]bool{}
	for _, e := range entries {
		params, ok := deliveryParams[e.ID]
		if !strings.HasPrefix(e.ID, "delivery.") || !ok || seen[e.ID] {
			return fmt.Errorf("unknown or duplicate ID %q", e.ID)
		}
		seen[e.ID] = true
		if e.Kind != "text" || e.Params == nil || !reflect.DeepEqual(e.Params, params) {
			return fmt.Errorf("%s: unexpected schema/parameters", e.ID)
		}
		for _, body := range []string{e.EN, e.JA} {
			if strings.TrimSpace(body) == "" {
				return fmt.Errorf("%s: missing translation", e.ID)
			}
			rest := deliveryField.ReplaceAllString(body, "")
			if strings.Contains(rest, "{{") || strings.Contains(rest, "}}") {
				return fmt.Errorf("%s: nonliteral template", e.ID)
			}
			fields := []string{}
			for _, field := range deliveryField.FindAllStringSubmatch(body, -1) {
				fields = append(fields, field[1])
			}
			slices.Sort(fields)
			want := slices.Clone(params)
			slices.Sort(want)
			if !slices.Equal(fields, want) {
				return fmt.Errorf("%s: placeholder mismatch or repeated field", e.ID)
			}
		}
	}
	if len(seen) != len(deliveryParams) {
		return fmt.Errorf("incomplete delivery family")
	}
	return nil
}

func deliveryRender(body string, values map[string]string) string {
	return deliveryField.ReplaceAllStringFunc(body, func(field string) string {
		return values[deliveryField.FindStringSubmatch(field)[1]]
	})
}

func deliverySources(t *testing.T) map[string][]string {
	t.Helper()
	var inv deliveryInventory
	deliveryRead(t, "testdata/delivery/inventory.json", &inv)
	if !regexp.MustCompile(`^[a-f0-9]{40}$`).MatchString(inv.SHA) || inv.Reuse == nil || len(inv.Exclusions) < 7 {
		t.Fatal("missing inspected SHA, reuse or exclusions")
	}
	out := map[string][]string{}
	for _, e := range inv.Entries {
		if _, ok := deliveryParams[e.ID]; !ok || out[e.ID] != nil || len(e.Literals) == 0 || len(e.Expressions) == 0 || e.Consumer == "" {
			t.Fatalf("incomplete or duplicate inventory entry %s", e.ID)
		}
		if !slices.Contains([]string{"internal/chat/show.go", "internal/chat/reopen.go", "internal/chat/conversations.go", "internal/chat/login.go"}, e.Path) {
			t.Fatalf("unexpected source path %s", e.Path)
		}
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, filepath.Join("..", filepath.Base(e.Path)), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		var source ast.Node
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Name.Name == e.Symbol {
					source = d.Body
				}
			case *ast.GenDecl:
				if d.Tok != token.CONST {
					continue
				}
				for _, spec := range d.Specs {
					for _, name := range spec.(*ast.ValueSpec).Names {
						if name.Name == e.Symbol {
							source = d
						}
					}
				}
			}
		}
		if source == nil {
			t.Fatalf("%s: symbol %s absent", e.Path, e.Symbol)
		}
		var printed bytes.Buffer
		if err := printer.Fprint(&printed, fs, source); err != nil {
			t.Fatal(err)
		}
		for _, expr := range e.Expressions {
			if !strings.Contains(printed.String(), expr) {
				t.Errorf("%s: source expression changed: %s", e.ID, expr)
			}
		}
		var literals []string
		ast.Inspect(source, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				literals = append(literals, s)
			}
			return true
		})
		for _, lit := range e.Literals {
			if !slices.Contains(literals, lit) {
				t.Errorf("%s: literal absent from %s: %q", e.ID, e.Symbol, lit)
			}
		}
		out[e.ID] = e.Literals
	}
	if len(out) != len(deliveryParams) {
		t.Fatal("inventory does not cover family")
	}
	return out
}

// The baseline uses producer literals and composition, never catalog English.
// Thread numbers arrive already formatted, so replace only the source's %d.
func deliveryEnglish(id string, v map[string]string, source map[string][]string) string {
	lit := source[id]
	switch id {
	case "delivery.input_waiting", "delivery.input_failed":
		return lit[0] + v["reason"] + lit[1]
	case "delivery.input_failed_text":
		return lit[0] + v["reason"] + lit[1] + lit[2] + v["text"]
	case "delivery.placed":
		return lit[0] + v["machine"] + lit[1]
	case "delivery.supervisor_now":
		return strings.Replace(lit[0], "%d", v["thread"], 1) + lit[1]
	case "delivery.supervisor_now_link":
		return strings.Replace(lit[0], "%d", v["thread"], 1) + lit[1] + v["link"] + lit[2]
	default:
		return lit[0]
	}
}

func TestDeliveryCatalogExamples(t *testing.T) {
	var entries []deliveryEntry
	deliveryRead(t, "data/delivery.json", &entries)
	if err := deliveryValidate(entries); err != nil {
		t.Fatal(err)
	}
	source := deliverySources(t)
	byID := map[string]deliveryEntry{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	var examples []deliveryExample
	deliveryRead(t, "testdata/delivery/examples.json", &examples)
	seen := map[string]bool{}
	for _, ex := range examples {
		t.Run(ex.Name, func(t *testing.T) {
			e, ok := byID[ex.ID]
			if !ok || seen[ex.Name] {
				t.Fatal("unknown ID or duplicate example")
			}
			seen[ex.Name] = true
			if len(ex.Values) != len(e.Params) {
				t.Fatal("example parameter count")
			}
			for _, p := range e.Params {
				if _, ok := ex.Values[p]; !ok {
					t.Fatal("missing example parameter")
				}
			}
			for _, pair := range []struct{ body, want string }{{e.EN, ex.EN}, {e.JA, ex.JA}} {
				if got := deliveryRender(pair.body, ex.Values); got != pair.want {
					t.Errorf("rendered bytes differ: got %q, want %q", got, pair.want)
				}
			}
			if want := deliveryEnglish(ex.ID, ex.Values, source); ex.EN != want {
				t.Errorf("example differs from current source: got %q, want %q", ex.EN, want)
			}
		})
	}
	for id := range byID {
		for _, kind := range []string{"ordinary", "empty", "japanese", "template_like"} {
			if !seen[strings.TrimPrefix(id, "delivery.")+"/"+kind] {
				t.Errorf("%s lacks %s example", id, kind)
			}
		}
	}
}

func TestDeliveryOptionalBranches(t *testing.T) {
	var entries []deliveryEntry
	deliveryRead(t, "data/delivery.json", &entries)
	byID := map[string]deliveryEntry{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	source := deliverySources(t)
	for _, value := range []string{"", "日本語\n{{.reason}} {{.link}}\n"} {
		for _, branch := range []struct{ base, field string }{{"input_failed", "text"}, {"supervisor_now", "link"}} {
			id := "delivery." + branch.base
			v := map[string]string{"reason": "busy"}
			if branch.field == "link" {
				v = map[string]string{"thread": "42"}
			}
			if value != "" {
				v[branch.field] = value
				id += "_" + branch.field
			}
			if got, want := deliveryRender(byID[id].EN, v), deliveryEnglish(id, v, source); got != want {
				t.Errorf("%s: optional branch bytes: got %q, want %q", id, got, want)
			}
			for _, body := range []string{byID[id].EN, byID[id].JA} {
				got := deliveryRender(body, v)
				suffix := value
				if branch.field == "link" {
					if body == byID[id].EN {
						suffix += "."
					} else {
						suffix += "。"
					}
				}
				if value != "" && !strings.HasSuffix(got, suffix) {
					t.Errorf("%s: optional parameter bytes changed", id)
				}
			}
		}
	}
}

func TestDeliveryRejectsIncompleteData(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func([]deliveryEntry) []deliveryEntry
	}{
		{"missing_ja", func(e []deliveryEntry) []deliveryEntry { e[0].JA = ""; return e }},
		{"changed_parameter", func(e []deliveryEntry) []deliveryEntry { e[0].Params = []string{"other"}; return e }},
		{"changed_placeholder", func(e []deliveryEntry) []deliveryEntry { e[0].JA = "{{.other}}"; return e }},
		{"duplicate_id", func(e []deliveryEntry) []deliveryEntry { return append(e, e[0]) }},
		{"missing_row", func(e []deliveryEntry) []deliveryEntry { return e[1:] }},
		{"null_params", func(e []deliveryEntry) []deliveryEntry { e[0].Params = nil; return e }},
		{"template_control", func(e []deliveryEntry) []deliveryEntry { e[0].JA = "{{if .reason}}{{.reason}}{{end}}"; return e }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var entries []deliveryEntry
			deliveryRead(t, "data/delivery.json", &entries)
			if err := deliveryValidate(tc.change(entries)); err == nil {
				t.Fatal("invalid family accepted")
			}
		})
	}
}
