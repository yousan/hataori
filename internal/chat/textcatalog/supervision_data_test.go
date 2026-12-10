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

// This family deliberately uses only its own assets and the standard library.
// No loader, runtime package, registration or sibling test is required.
type supervisionEntry struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}
type supervisionSource struct {
	ID       string   `json:"id"`
	Path     string   `json:"path"`
	Function string   `json:"function"`
	Literals []string `json:"source_literals"`
}
type supervisionInventory struct {
	SHA        string              `json:"inspected_sha"`
	Entries    []supervisionSource `json:"entries"`
	Exclusions []string            `json:"exclusions"`
}
type supervisionExample struct {
	Name   string            `json:"name"`
	ID     string            `json:"id"`
	Values map[string]string `json:"values"`
	EN     string            `json:"en"`
	JA     string            `json:"ja"`
}

var supervisionParams = map[string][]string{
	"unavailable": {}, "unavailable_detail": {"detail"}, "available_again": {},
	"wait_thread": {"thread"}, "wait_thread_link": {"thread", "link"},
	"capacity_wait": {"threads"}, "digest_one": {}, "digest_many": {"count"},
	"quiet_ended": {"names"}, "once": {}, "times": {"count"}, "named": {"name", "times"},
}
var supervisionField = regexp.MustCompile(`\{\{\.([A-Za-z_][A-Za-z0-9_]*)\}\}`)

func supervisionRead(t *testing.T, path string, out any) {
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
func supervisionValidate(entries []supervisionEntry) error {
	seen := map[string]bool{}
	for _, e := range entries {
		expected, ok := supervisionParams[strings.TrimPrefix(e.ID, "supervision.")]
		if !strings.HasPrefix(e.ID, "supervision.") || !ok || seen[e.ID] {
			return fmt.Errorf("unknown or duplicate ID %q", e.ID)
		}
		seen[e.ID] = true
		if e.Kind != "text" || e.Params == nil || !reflect.DeepEqual(e.Params, expected) {
			return fmt.Errorf("%s: unexpected schema/parameters", e.ID)
		}
		for _, body := range []string{e.EN, e.JA} {
			if strings.TrimSpace(body) == "" {
				return fmt.Errorf("%s: missing translation", e.ID)
			}
			remainder := supervisionField.ReplaceAllString(body, "")
			if strings.Contains(remainder, "{{") || strings.Contains(remainder, "}}") {
				return fmt.Errorf("%s: nonliteral template", e.ID)
			}
			fields := []string{}
			for _, match := range supervisionField.FindAllStringSubmatch(body, -1) {
				fields = append(fields, match[1])
			}
			slices.Sort(fields)
			fields = slices.Compact(fields)
			want := slices.Clone(expected)
			slices.Sort(want)
			if !slices.Equal(fields, want) {
				return fmt.Errorf("%s: placeholder mismatch", e.ID)
			}
		}
	}
	if len(seen) != len(supervisionParams) {
		return fmt.Errorf("incomplete supervision family")
	}
	return nil
}
func supervisionRender(body string, values map[string]string) string {
	// One pass, never interpreting or escaping replacement values.
	return supervisionField.ReplaceAllStringFunc(body, func(field string) string { return values[supervisionField.FindStringSubmatch(field)[1]] })
}

// catalogRendered lists the producers that render their entries from the
// catalog (#1966). Their inventory literals are the recorded pre-catalog
// English, kept as an independent oracle; their source names the IDs.
var catalogRendered = map[string]bool{"internal/chat/availability.go:supervisorAvailability": true}

// Source expressions pin the composition and branch boundaries as well as the
// individual literals. Changes require re-inspection, rather than silent drift.
func supervisionSources(t *testing.T) map[string][]string {
	t.Helper()
	var inv supervisionInventory
	supervisionRead(t, "testdata/supervision/inventory.json", &inv)
	if !regexp.MustCompile(`^[a-f0-9]{40}$`).MatchString(inv.SHA) || len(inv.Exclusions) < 7 {
		t.Fatal("missing inspected SHA or exclusions")
	}
	bodies := map[string]string{}
	literals := map[string][]string{}
	for _, path := range []string{"availability.go", "waits.go", "supervisor.go"} {
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, filepath.Join("..", path), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			key := "internal/chat/" + path + ":" + fn.Name.Name
			var b bytes.Buffer
			if err := printer.Fprint(&b, fs, fn.Body); err != nil {
				t.Fatal(err)
			}
			bodies[key] = b.String()
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					value, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatal(err)
					}
					literals[key] = append(literals[key], value)
				}
				return true
			})
		}
	}
	expressions := map[string][]string{
		"availability.go:supervisorAvailability": {`if d.Detail == ""`, `f.supervisionText(e.Scope, "supervision.unavailable", nil)`, `f.supervisionText(e.Scope, "supervision.unavailable_detail", map[string]string{"detail": d.Detail})`, `f.supervisionText(e.Scope, "supervision.available_again", nil)`},
		"availability.go:failureDetail":          {`if detail != ""`, `return line + "\n" + detail`, `return line`},
		"waits.go:waitsLine":                     {`fmt.Sprintf("thread %d", id)`, `if link != ""`, `name += " (" + link + ")"`},
		"waits.go:waitsText":                     {`return "This waits until another conversation with the supervisor ends its turn. Running: " + strings.Join(running, ", ") + "."`},
		"supervisor.go:dueDigests":               {`if n == 1`, `fmt.Sprintf("%d reports held since the last digest:", n)`, `head + "\n\n" + strings.Join(answers[i], "\n\n")`, `Format("15:04")+"\n"+text`},
		"supervisor.go:dueQuietEnds":             {`if times > 1`, `fmt.Sprintf("%d times", times)`, `fmt.Sprintf("@%s %s", name, n)`, `"Quiet hours are over. Named during them: " + strings.Join(parts[i], ", ") + "."`},
	}
	for key, snippets := range expressions {
		for _, snippet := range snippets {
			if !strings.Contains(bodies["internal/chat/"+key], snippet) {
				t.Errorf("source composition changed: %s: %s", key, snippet)
			}
		}
	}
	out := map[string][]string{}
	for _, e := range inv.Entries {
		if _, ok := supervisionParams[strings.TrimPrefix(e.ID, "supervision.")]; !ok || out[e.ID] != nil || len(e.Literals) == 0 {
			t.Fatalf("invalid inventory entry %s", e.ID)
		}
		key := e.Path + ":" + e.Function
		out[e.ID] = e.Literals
		if catalogRendered[key] {
			// The producer renders this entry from the catalog now. The
			// inventory's recorded literals stay the English oracle.
			if !strings.Contains(bodies[key], strconv.Quote(e.ID)) {
				t.Errorf("%s: not rendered from the catalog in %s", e.ID, key)
			}
			continue
		}
		for _, lit := range e.Literals {
			if !slices.Contains(literals[key], lit) {
				t.Errorf("%s: source literal absent in %s: %q", e.ID, key, lit)
			}
		}
	}
	if len(out) != len(supervisionParams) {
		t.Fatal("inventory does not cover family")
	}
	return out
}
func supervisionEnglish(id string, v map[string]string, src map[string][]string) string {
	lit := src[id]
	switch strings.TrimPrefix(id, "supervision.") {
	case "unavailable_detail":
		return src["supervision.unavailable"][0] + lit[0] + v["detail"]
	case "wait_thread":
		return fmt.Sprintf(strings.ReplaceAll(lit[0], "%d", "%s"), v["thread"])
	case "wait_thread_link":
		return fmt.Sprintf(strings.ReplaceAll(lit[0], "%d", "%s"), v["thread"]) + lit[1] + v["link"] + lit[2]
	case "capacity_wait":
		return lit[0] + v["threads"] + lit[2]
	case "digest_many", "times":
		return fmt.Sprintf(strings.ReplaceAll(lit[0], "%d", "%s"), v["count"])
	case "quiet_ended":
		return lit[0] + v["names"] + lit[2]
	case "named":
		return fmt.Sprintf(lit[0], v["name"], v["times"])
	default:
		return lit[0]
	}
}
func TestSupervisionCatalogExamples(t *testing.T) {
	var entries []supervisionEntry
	supervisionRead(t, "data/supervision.json", &entries)
	if err := supervisionValidate(entries); err != nil {
		t.Fatal(err)
	}
	src := supervisionSources(t)
	byID := map[string]supervisionEntry{}
	for _, e := range entries {
		byID[e.ID] = e
	}
	var examples []supervisionExample
	supervisionRead(t, "testdata/supervision/examples.json", &examples)
	coverage := map[string]int{}
	names := map[string]bool{}
	for _, ex := range examples {
		t.Run(ex.Name, func(t *testing.T) {
			e, ok := byID[ex.ID]
			if !ok || names[ex.Name] {
				t.Fatal("unknown ID or duplicate example")
			}
			names[ex.Name] = true
			if len(ex.Values) != len(e.Params) {
				t.Fatal("example parameter count")
			}
			for _, p := range e.Params {
				if _, ok := ex.Values[p]; !ok {
					t.Fatal("missing example parameter")
				}
			}
			for _, lang := range []struct{ body, want string }{{e.EN, ex.EN}, {e.JA, ex.JA}} {
				got := supervisionRender(lang.body, ex.Values)
				if got != lang.want {
					t.Errorf("rendered bytes differ: got %q, want %q", got, lang.want)
				}
				for _, v := range ex.Values {
					if !strings.Contains(got, v) {
						t.Error("opaque parameter changed")
					}
				}
			}
			if got := supervisionRender(e.EN, ex.Values); got != supervisionEnglish(e.ID, ex.Values, src) {
				t.Errorf("English differs from source: %q", got)
			}
			coverage[ex.ID]++
		})
	}
	for id := range byID {
		if coverage[id] < 2 {
			t.Errorf("%s lacks ordinary/opaque examples", id)
		}
	}
	// Test every parameter independently with action/template-like bytes. Distinct
	// sentinels ensure replacing one field with another cannot pass unnoticed.
	for _, e := range entries {
		values := map[string]string{}
		for _, p := range e.Params {
			values[p] = "<" + p + "> {{.other}} {{if .x}} {{end}} `approve`\n日本語"
		}
		for _, body := range []string{e.EN, e.JA} {
			got := supervisionRender(body, values)
			for _, v := range values {
				if !strings.Contains(got, v) {
					t.Errorf("%s altered literal value", e.ID)
				}
			}
		}
	}
}

func TestSupervisionCompositions(t *testing.T) {
	var entries []supervisionEntry
	supervisionRead(t, "data/supervision.json", &entries)
	src := supervisionSources(t)
	en := map[string]string{}
	ja := map[string]string{}
	for _, e := range entries {
		en[e.ID] = e.EN
		ja[e.ID] = e.JA
	}
	render := func(lang map[string]string, id string, v map[string]string) string {
		return supervisionRender(lang["supervision."+id], v)
	}
	for _, running := range [][]string{{}, {"42"}, {"42", "43"}} {
		var english, japanese []string
		for i, id := range running {
			key := "wait_thread"
			v := map[string]string{"thread": id}
			if i > 0 {
				key = "wait_thread_link"
				v["link"] = "https://example.invalid/{{.opaque}}"
			}
			english = append(english, render(en, key, v))
			japanese = append(japanese, render(ja, key, v))
		}
		got := render(en, "capacity_wait", map[string]string{"threads": strings.Join(english, ", ")})
		if want := src["supervision.capacity_wait"][0] + strings.Join(english, ", ") + "."; got != want {
			t.Errorf("wait bytes: %q", got)
		}
		if got := render(ja, "capacity_wait", map[string]string{"threads": strings.Join(japanese, ", ")}); !strings.Contains(got, strings.Join(japanese, ", ")) {
			t.Error("thread list changed")
		}
	}
	for _, reports := range [][]string{{"09:00\n{{.held}}\napprove"}, {"09:00\nfirst", "09:01\nsecond\n"}} {
		id := "digest_many"
		values := map[string]string{"count": strconv.Itoa(len(reports))}
		if len(reports) == 1 {
			id = "digest_one"
			values = map[string]string{}
		}
		got := render(en, id, values) + "\n\n" + strings.Join(reports, "\n\n")
		head := fmt.Sprintf(src["supervision.digest_many"][0], len(reports))
		if len(reports) == 1 {
			head = src["supervision.digest_one"][0]
		}
		if got != head+"\n\n"+strings.Join(reports, "\n\n") {
			t.Error("digest bytes changed")
		}
		if !strings.HasSuffix(render(ja, id, values)+"\n\n"+strings.Join(reports, "\n\n"), "\n\n"+strings.Join(reports, "\n\n")) {
			t.Error("report changed")
		}
	}
	for _, lang := range []map[string]string{en, ja} {
		var parts []string
		for _, n := range []int{0, 1, 2} {
			count := render(lang, "once", nil)
			if n > 1 {
				count = render(lang, "times", map[string]string{"count": strconv.Itoa(n)})
			}
			parts = append(parts, render(lang, "named", map[string]string{"name": "Alice{{.name}}", "times": count}))
		}
		names := strings.Join(parts, ", ")
		got := render(lang, "quiet_ended", map[string]string{"names": names})
		if !strings.Contains(got, names) {
			t.Error("name list changed")
		}
		if reflect.DeepEqual(lang, en) && got != "Quiet hours are over. Named during them: @Alice{{.name}} once, @Alice{{.name}} once, @Alice{{.name}} 2 times." {
			t.Errorf("quiet-end bytes changed: %q", got)
		}
	}
}

func TestSupervisionRejectsIncompleteData(t *testing.T) {
	cases := []struct {
		name   string
		change func([]supervisionEntry) []supervisionEntry
	}{
		{"missing_ja", func(e []supervisionEntry) []supervisionEntry { e[0].JA = ""; return e }},
		{"changed_placeholder", func(e []supervisionEntry) []supervisionEntry {
			e[1].JA = strings.ReplaceAll(e[1].JA, "{{.detail}}", "{{.other}}")
			return e
		}},
		{"duplicate_id", func(e []supervisionEntry) []supervisionEntry { return append(e, e[0]) }},
		{"missing_row", func(e []supervisionEntry) []supervisionEntry { return e[1:] }},
		{"null_params", func(e []supervisionEntry) []supervisionEntry { e[0].Params = nil; return e }},
		{"extra_parameter", func(e []supervisionEntry) []supervisionEntry { e[0].Params = []string{"other"}; return e }},
		{"template_function", func(e []supervisionEntry) []supervisionEntry { e[1].JA = "{{printf .detail}}"; return e }},
		{"template_control", func(e []supervisionEntry) []supervisionEntry { e[1].JA = "{{if .detail}}{{.detail}}{{end}}"; return e }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var e []supervisionEntry
			supervisionRead(t, "data/supervision.json", &e)
			if err := supervisionValidate(tc.change(e)); err == nil {
				t.Fatal("invalid family accepted")
			}
		})
	}
}
