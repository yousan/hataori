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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"text/template"
	"unicode/utf8"
)

// This family can be checked alone, without the loader or sibling assets.
type activityCatalogEntry struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

type activityCatalogExample struct {
	Name   string            `json:"name"`
	ID     string            `json:"id"`
	Params map[string]string `json:"params"`
	EN     string            `json:"en"`
	JA     string            `json:"ja"`
}

func activityReadJSON(t *testing.T, path string, out any) {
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

var activityField = regexp.MustCompile(`\{\{[ \t\n]*\.([A-Za-z_][A-Za-z0-9_]*)[ \t\n]*\}\}`)
var activityParam = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func activityValidate(entries []activityCatalogEntry) error {
	seen := map[string]bool{}
	if len(entries) != 10 {
		return fmt.Errorf("want all ten scoped entries")
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.ID, "activity.") || e.ID == "activity." || seen[e.ID] {
			return fmt.Errorf("invalid or duplicate ID %q", e.ID)
		}
		seen[e.ID] = true
		if e.Kind != "text" || strings.TrimSpace(e.EN) == "" || strings.TrimSpace(e.JA) == "" || e.Params == nil {
			return fmt.Errorf("%s is incomplete", e.ID)
		}
		declared := map[string]bool{}
		for _, p := range e.Params {
			if !activityParam.MatchString(p) || declared[p] {
				return fmt.Errorf("%s has invalid parameters", e.ID)
			}
			declared[p] = true
		}
		for _, body := range []string{e.EN, e.JA} {
			remainder := activityField.ReplaceAllString(body, "")
			if strings.Contains(remainder, "{{") || strings.Contains(remainder, "}}") {
				return fmt.Errorf("%s has nonliteral actions", e.ID)
			}
			fields := map[string]bool{}
			for _, m := range activityField.FindAllStringSubmatch(body, -1) {
				fields[m[1]] = true
			}
			if len(fields) != len(declared) {
				return fmt.Errorf("%s parameter parity", e.ID)
			}
			for p := range fields {
				if !declared[p] {
					return fmt.Errorf("%s undeclared parameter", e.ID)
				}
			}
		}
	}
	return nil
}

func activityRender(t *testing.T, body string, values map[string]string) string {
	t.Helper()
	tmpl, err := template.New("activity").Option("missingkey=error").Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := tmpl.Execute(&b, values); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// Pin each scoped literal to its actual producer function. This reads Go source,
// never imports chat/runtime code and never interprets external agent output.
func activitySourceLiteral(t *testing.T, path, function, want string) string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != function {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if ok && lit.Kind == token.STRING {
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					t.Fatal(err)
				}
				if s == want {
					found = append(found, s)
				}
			}
			return true
		})
	}
	if len(found) == 0 {
		t.Fatalf("%s: %s no longer contains scoped literal %q; re-inventory source", path, function, want)
	}
	return found[0]
}

func activityEnglishSource(t *testing.T) map[string]string {
	t.Helper()
	progress := func(s string) string { return activitySourceLiteral(t, "../progress.go", "progressText", s) }
	sub := func(fn, s string) string { return activitySourceLiteral(t, "../subagent.go", fn, s) }
	label := func(s string) string { return activitySourceLiteral(t, "../activity.go", "activityRows", s) }
	base := progress("Still working: ") + "{{.elapsed}}" + progress(" without output.")
	return map[string]string{
		"activity.progress":          base,
		"activity.progress_running":  base + progress(" Running ") + "{{.tool}}" + progress("."),
		"activity.subagent_started":  sub("subagents", "Subagent ") + "{{.name}}" + sub("subagents", " started."),
		"activity.subagent_ended":    fmt.Sprintf(sub("endLine", "Subagent %s ended%s after %s, %s."), "{{.name}}", "{{.how}}", "{{.elapsed}}", "{{.calls}}"),
		"activity.ended_with_turn":   sub("subagents", " with its turn"),
		"activity.ended_with_agent":  sub("subagents", " with its agent"),
		"activity.tool_call":         sub("endLine", "1 tool call"),
		"activity.tool_calls":        "{{.count}}" + sub("endLine", " tool calls"),
		"activity.attachment_failed": label("Detailed activity could not be attached."),
		"activity.consolidated":      label("Final consolidated activity (bounded full turn)."),
	}
}

func TestActivityCatalogExamples(t *testing.T) {
	var entries []activityCatalogEntry
	activityReadJSON(t, "data/activity.json", &entries)
	if err := activityValidate(entries); err != nil {
		t.Fatal(err)
	}
	source := activityEnglishSource(t)
	byID := map[string]activityCatalogEntry{}
	for _, e := range entries {
		if want, ok := source[e.ID]; !ok || e.EN != want {
			t.Fatalf("%s English differs from source: %q, want %q", e.ID, e.EN, want)
		}
		byID[e.ID] = e
	}
	var examples []activityCatalogExample
	activityReadJSON(t, "testdata/activity/examples.json", &examples)
	covered := map[string]int{}
	names := map[string]bool{}
	for _, ex := range examples {
		t.Run(ex.Name, func(t *testing.T) {
			e, ok := byID[ex.ID]
			if !ok || names[ex.Name] {
				t.Fatal("unknown ID or duplicate example")
			}
			names[ex.Name] = true
			covered[ex.ID]++
			if len(ex.Params) != len(e.Params) {
				t.Fatal("example parameter count")
			}
			for _, p := range e.Params {
				if _, ok := ex.Params[p]; !ok {
					t.Fatalf("missing %s", p)
				}
			}
			for _, lang := range []struct{ body, want string }{{e.EN, ex.EN}, {e.JA, ex.JA}} {
				got := activityRender(t, lang.body, ex.Params)
				if got != lang.want {
					t.Fatalf("bytes differ: got %q, want %q", got, lang.want)
				}
				for _, value := range ex.Params {
					if !strings.Contains(got, value) {
						t.Fatalf("lost literal parameter %q", value)
					}
				}
			}
		})
	}
	for id := range byID {
		if covered[id] != 3 {
			t.Fatalf("%s needs ordinary, empty and opaque examples", id)
		}
	}
}

// Exercise the source's composition branches without changing the already
// formatted durations or translating raw names, counts, or action tokens.
func TestActivityCatalogCompositions(t *testing.T) {
	var entries []activityCatalogEntry
	activityReadJSON(t, "data/activity.json", &entries)
	byID := map[string]activityCatalogEntry{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	var examples []activityCatalogExample
	activityReadJSON(t, "testdata/activity/compositions.json", &examples)
	expectedNames := []string{}
	for _, how := range []string{"direct", "turn", "agent"} {
		for _, count := range []string{"0", "1", "2"} {
			expectedNames = append(expectedNames, how+"/"+count)
		}
	}
	gotNames := []string{}
	for _, ex := range examples {
		gotNames = append(gotNames, ex.Name)
		for _, lang := range []string{"en", "ja"} {
			body := func(id string) string {
				e := byID["activity."+id]
				if lang == "ja" {
					return e.JA
				}
				return e.EN
			}
			how := ""
			switch ex.Params["how"] {
			case "direct":
			case "turn":
				how = body("ended_with_turn")
			case "agent":
				how = body("ended_with_agent")
			default:
				t.Fatal("unknown ending")
			}
			calls := body("tool_call")
			if ex.Params["count"] != "1" {
				calls = activityRender(t, body("tool_calls"), map[string]string{"count": ex.Params["count"]})
			}
			got := activityRender(t, body("subagent_ended"), map[string]string{"name": ex.Params["name"], "elapsed": ex.Params["elapsed"], "how": how, "calls": calls})
			want := ex.EN
			if lang == "ja" {
				want = ex.JA
			}
			if got != want {
				t.Fatalf("%s/%s: got %q, want %q", ex.Name, lang, got, want)
			}
		}
	}
	slices.Sort(gotNames)
	slices.Sort(expectedNames)
	if !slices.Equal(gotNames, expectedNames) {
		t.Fatal("missing end-kind/tool-count branch")
	}
}

func TestActivityCatalogNegativeControls(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func([]activityCatalogEntry) []activityCatalogEntry
	}{
		{"missing Japanese", func(e []activityCatalogEntry) []activityCatalogEntry { e[0].JA = ""; return e }},
		{"renamed placeholder", func(e []activityCatalogEntry) []activityCatalogEntry {
			e[0].JA = strings.ReplaceAll(e[0].JA, ".elapsed", ".other")
			return e
		}},
		{"duplicate ID", func(e []activityCatalogEntry) []activityCatalogEntry { e[1].ID = e[0].ID; return e }},
		{"missing row", func(e []activityCatalogEntry) []activityCatalogEntry { return e[1:] }},
		{"duplicate parameter", func(e []activityCatalogEntry) []activityCatalogEntry {
			e[0].Params = append(e[0].Params, "elapsed")
			return e
		}},
		{"missing params array", func(e []activityCatalogEntry) []activityCatalogEntry { e[4].Params = nil; return e }},
		{"template evaluation", func(e []activityCatalogEntry) []activityCatalogEntry {
			e[0].JA += "{{if .elapsed}}yes{{end}}"
			return e
		}},
		{"trim action", func(e []activityCatalogEntry) []activityCatalogEntry { e[0].JA = "{{- .elapsed -}}"; return e }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var entries []activityCatalogEntry
			activityReadJSON(t, "data/activity.json", &entries)
			if err := activityValidate(tc.change(entries)); err == nil {
				t.Fatal("invalid data accepted")
			}
		})
	}
}
