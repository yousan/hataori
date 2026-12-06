package textcatalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"text/template"
	"text/template/parse"
	"unicode/utf8"
)

// Everything here is family-local test code. No loader, sibling asset, runtime
// registration, service, or non-standard-library dependency is required.
type dashboardRow struct {
	ID     string   `json:"id"`
	En     string   `json:"en"`
	Ja     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

func dashboardJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !utf8.Valid(b) {
		return fmt.Errorf("invalid UTF-8: %s", path)
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("trailing JSON in %s", path)
	}
	return nil
}

var dashboardName = regexp.MustCompile(`^[a-z][A-Za-z0-9_]*$`)
var dashboardFieldSyntax = regexp.MustCompile(`{{\.[a-z][A-Za-z0-9_]*}}`)
var dashboardID = regexp.MustCompile(`^dashboard\.[a-z][a-z0-9_.]*$`)

func dashboardTemplate(text string) (*template.Template, []string, error) {
	residual := dashboardFieldSyntax.ReplaceAllString(text, "")
	if strings.Contains(residual, "{{") || strings.Contains(residual, "}}") {
		return nil, nil, fmt.Errorf("only exact {{.field}} substitutions are allowed")
	}
	tmpl, err := template.New("dashboard").Option("missingkey=error").Parse(text)
	if err != nil {
		return nil, nil, err
	}
	if len(tmpl.Templates()) != 1 {
		return nil, nil, fmt.Errorf("named templates are forbidden")
	}
	var fields []string
	for _, node := range tmpl.Tree.Root.Nodes {
		switch n := node.(type) {
		case *parse.TextNode:
		case *parse.ActionNode:
			if len(n.Pipe.Decl) != 0 || len(n.Pipe.Cmds) != 1 || len(n.Pipe.Cmds[0].Args) != 1 {
				return nil, nil, fmt.Errorf("only a field is allowed")
			}
			f, ok := n.Pipe.Cmds[0].Args[0].(*parse.FieldNode)
			if !ok || len(f.Ident) != 1 || !dashboardName.MatchString(f.Ident[0]) {
				return nil, nil, fmt.Errorf("only a named string field is allowed")
			}
			// Require the shared contract's exact spelling; no trim markers/whitespace.
			if n.String() != "{{."+f.Ident[0]+"}}" {
				return nil, nil, fmt.Errorf("noncanonical field")
			}
			fields = append(fields, f.Ident[0])
		default:
			return nil, nil, fmt.Errorf("template control flow is forbidden")
		}
	}
	return tmpl, fields, nil
}

func dashboardSet(v []string) []string {
	m := map[string]bool{}
	for _, s := range v {
		m[s] = true
	}
	out := make([]string, 0, len(m))
	for s := range m {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}

func dashboardValidate(rows []dashboardRow) error {
	if len(rows) == 0 {
		return fmt.Errorf("empty family")
	}
	seen := map[string]bool{}
	for _, r := range rows {
		if !dashboardID.MatchString(r.ID) || seen[r.ID] {
			return fmt.Errorf("invalid/duplicate ID %s", r.ID)
		}
		seen[r.ID] = true
		if r.Params == nil || len(dashboardSet(r.Params)) != len(r.Params) {
			return fmt.Errorf("missing/duplicate params: %s", r.ID)
		}
		for _, p := range r.Params {
			if !dashboardName.MatchString(p) {
				return fmt.Errorf("bad param %s", p)
			}
		}
		if r.Kind != "text" && r.Kind != "button" && r.Kind != "description" {
			return fmt.Errorf("bad kind %s", r.Kind)
		}
		for _, text := range []string{r.En, r.Ja} {
			if !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
				return fmt.Errorf("missing language: %s", r.ID)
			}
			_, fields, err := dashboardTemplate(text)
			if err != nil {
				return fmt.Errorf("%s: %w", r.ID, err)
			}
			if !reflect.DeepEqual(dashboardSet(fields), dashboardSet(r.Params)) {
				return fmt.Errorf("parameter mismatch: %s", r.ID)
			}
			// Committed driver limits, not online assumptions: Discord direct.go has
			// maxButtonLabel=80, Slack choice_blocks.go permits 75 Unicode code points.
			// Use their intersection, and reject dynamic labels without a value bound.
			if r.Kind == "button" && (len(fields) != 0 || utf8.RuneCountInString(text) > 75) {
				return fmt.Errorf("button limit: %s", r.ID)
			}
			// Discord commands.go has maxCommandDescription=100.
			if r.Kind == "description" && (len(fields) != 0 || utf8.RuneCountInString(text) > 100) {
				return fmt.Errorf("description limit: %s", r.ID)
			}
		}
	}
	return nil
}

func dashboardRead(t *testing.T) []dashboardRow {
	t.Helper()
	var rows []dashboardRow
	if err := dashboardJSON("data/dashboard.json", &rows); err != nil {
		t.Fatal(err)
	}
	if err := dashboardValidate(rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

func dashboardRender(t *testing.T, text string, values map[string]string) string {
	t.Helper()
	tmpl, _, err := dashboardTemplate(text)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := tmpl.Execute(&b, values); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestDashboardData(t *testing.T) { dashboardRead(t) }

func TestDashboardDataLiteralSubstitution(t *testing.T) {
	for _, r := range dashboardRead(t) {
		t.Run(r.ID, func(t *testing.T) {
			for _, text := range []string{r.En, r.Ja} {
				values := map[string]string{}
				want := text
				for _, p := range r.Params {
					// An inert, opaque string with template syntax, quoting, newlines, Unicode,
					// percent signs and link punctuation: execute once, never parse values.
					v := p + `: "<&%s> {{.notAField}} $HOME ` + "\n日本語🧵 https://example.invalid/signin#t=fixture"
					values[p] = v
					want = strings.ReplaceAll(want, "{{."+p+"}}", v)
				}
				if got := dashboardRender(t, text, values); got != want {
					t.Fatalf("literal bytes changed: %q != %q", got, want)
				}
				if len(r.Params) > 0 {
					delete(values, r.Params[0])
					tmpl, _, _ := dashboardTemplate(text)
					if err := tmpl.Execute(io.Discard, values); err == nil {
						t.Fatal("missing value accepted")
					}
				}
			}
		})
	}
}

func TestDashboardDataRejectsInvalidAssets(t *testing.T) {
	good := dashboardRow{ID: "dashboard.fixture", En: "Reference {{.reference}}", Ja: "参照 {{.reference}}", Params: []string{"reference"}, Kind: "text"}
	for _, tc := range []struct {
		name   string
		change func(*dashboardRow)
	}{
		{"missing Japanese", func(r *dashboardRow) { r.Ja = "" }},
		{"changed Japanese placeholder", func(r *dashboardRow) { r.Ja = "参照 {{.version}}" }},
		{"missing declared field", func(r *dashboardRow) { r.Params = []string{} }},
		{"duplicate parameter", func(r *dashboardRow) { r.Params = []string{"reference", "reference"} }},
		{"pipeline", func(r *dashboardRow) { r.Ja = "{{.reference | printf}}" }},
		{"function", func(r *dashboardRow) { r.Ja = "{{printf .reference}}" }},
		{"control flow", func(r *dashboardRow) { r.Ja = "{{if .reference}}はい{{end}}" }},
		{"nested field", func(r *dashboardRow) { r.Ja = "{{.reference.value}}" }},
		{"evaluation", func(r *dashboardRow) { r.Ja = "{{call .reference}}" }},
		{"comment", func(r *dashboardRow) { r.Ja = "{{/* hidden */}}{{.reference}}" }},
		{"trim marker", func(r *dashboardRow) { r.Ja = "\n{{- .reference}}" }},
		{"bad kind", func(r *dashboardRow) { r.Kind = "unknown" }},
		{"bad UTF8", func(r *dashboardRow) { r.Ja = string([]byte{0xff}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := good
			tc.change(&r)
			if dashboardValidate([]dashboardRow{r}) == nil {
				t.Fatal("invalid asset accepted")
			}
		})
	}
	if dashboardValidate([]dashboardRow{good, good}) == nil {
		t.Fatal("duplicate ID accepted")
	}
	for _, kind := range []string{"button", "description"} {
		max := 75
		if kind == "description" {
			max = 100
		}
		r := dashboardRow{ID: "dashboard.limit", En: strings.Repeat("x", max), Ja: strings.Repeat("界", max), Params: []string{}, Kind: kind}
		if err := dashboardValidate([]dashboardRow{r}); err != nil {
			t.Fatal(err)
		}
		r.Ja += "界"
		if dashboardValidate([]dashboardRow{r}) == nil {
			t.Fatal("overlong label accepted")
		}
		r.Ja = "{{.reference}}"
		r.Params = []string{"reference"}
		r.En = "{{.reference}}"
		if dashboardValidate([]dashboardRow{r}) == nil {
			t.Fatal("unbounded dynamic label accepted")
		}
	}
}

type dashboardSource struct {
	ID         string   `json:"id"`
	File       string   `json:"file"`
	Function   string   `json:"function"`
	SHA        string   `json:"sha"`
	Lines      []int    `json:"lines"`
	Literals   []string `json:"source_literals"`
	English    string   `json:"english"`
	Expression string   `json:"source_expression"`
}
type dashboardExclusion struct {
	File     string `json:"file"`
	Function string `json:"function"`
	SHA      string `json:"sha"`
	Reason   string `json:"reason"`
}
type dashboardInventory struct {
	SHA        string               `json:"inspected_sha"`
	Files      map[string]string    `json:"files"`
	Entries    []dashboardSource    `json:"entries"`
	Exclusions []dashboardExclusion `json:"exclusions"`
}

func TestDashboardDataEnglishAndInventory(t *testing.T) {
	rows := dashboardRead(t)
	var inv dashboardInventory
	if err := dashboardJSON("testdata/dashboard/sources.json", &inv); err != nil {
		t.Fatal(err)
	}
	sha := regexp.MustCompile(`^[0-9a-f]{40}$`)
	digest := regexp.MustCompile(`^[0-9a-f]{64}$`)
	if !sha.MatchString(inv.SHA) || len(inv.Entries) != len(rows) || len(inv.Exclusions) == 0 {
		t.Fatal("incomplete inventory")
	}
	byID := map[string]dashboardSource{}
	for _, s := range inv.Entries {
		if s.SHA != inv.SHA || s.Function == "" || len(s.Lines) == 0 || !digest.MatchString(inv.Files[s.File]) || s.Expression == "" {
			t.Fatalf("incomplete source: %+v", s)
		}
		if _, ok := byID[s.ID]; ok {
			t.Fatal("duplicate source mapping")
		}
		byID[s.ID] = s
	}
	for _, r := range rows {
		s, ok := byID[r.ID]
		if !ok || r.En != s.English {
			t.Fatalf("English baseline/source changed: %s", r.ID)
		}
	}
	for _, x := range inv.Exclusions {
		if x.File == "" || x.Function == "" || x.SHA != inv.SHA || x.Reason == "" {
			t.Fatal("incomplete exclusion")
		}
	}
}

type dashboardPart struct {
	ID     string            `json:"id"`
	Values map[string]string `json:"values"`
}
type dashboardExample struct {
	Name  string          `json:"name"`
	Parts []dashboardPart `json:"parts"`
	En    string          `json:"en"`
	Ja    string          `json:"ja"`
}

func TestDashboardDataExamples(t *testing.T) {
	rows := dashboardRead(t)
	byID := map[string]dashboardRow{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	var examples []dashboardExample
	if err := dashboardJSON("testdata/dashboard/examples.json", &examples); err != nil {
		t.Fatal(err)
	}
	required := map[string]bool{"local-instance-link": false, "client-localhost-help": false, "setup-requested": false, "setup-restart-required": false, "setup-ready": false, "member-pending": false, "approved-listener-unready": false, "approved-listener-ready": false, "denied": false, "revoked": false, "failed-DM": false, "failed-owner-DM": false, "owner-notice": false}
	for _, ex := range examples {
		t.Run(ex.Name, func(t *testing.T) {
			var en, ja strings.Builder
			for _, part := range ex.Parts {
				r, ok := byID[part.ID]
				if !ok {
					t.Fatalf("unknown example ID %s", part.ID)
				}
				if len(part.Values) != len(r.Params) {
					t.Fatal("example parameter count")
				}
				for _, p := range r.Params {
					if _, ok := part.Values[p]; !ok {
						t.Fatal("example missing parameter")
					}
				}
				en.WriteString(dashboardRender(t, r.En, part.Values))
				ja.WriteString(dashboardRender(t, r.Ja, part.Values))
			}
			if en.String() != ex.En || ja.String() != ex.Ja {
				t.Fatalf("example wording/bytes changed: %s", ex.Name)
			}
		})
		if _, ok := required[ex.Name]; ok {
			required[ex.Name] = true
		}
	}
	for name, ok := range required {
		if !ok {
			t.Errorf("missing semantic example %s", name)
		}
	}
}

// Reconstruct the original fmt.Sprintf call from frozen source literals, using
// typed arguments before formatting. This checks %q/%t/%d and newline fidelity
// independently of the template's already-formatted-string parameter contract.
func TestDashboardDataOriginalFormats(t *testing.T) {
	rows := dashboardRead(t)
	var inv dashboardInventory
	if err := dashboardJSON("testdata/dashboard/sources.json", &inv); err != nil {
		t.Fatal(err)
	}
	sources := map[string]dashboardSource{}
	for _, s := range inv.Entries {
		sources[s.ID] = s
	}
	checked := 0
	for _, r := range rows {
		switch r.ID {
		case "dashboard.access.status", "dashboard.access.retry_at", "dashboard.decision.status", "dashboard.setup.status", "dashboard.owner.notice":
		default:
			continue
		}
		var format string
		for _, literal := range sources[r.ID].Literals {
			if strings.Contains(literal, "%") {
				format = literal
				break
			}
		}
		if format == "" {
			t.Fatalf("missing original format: %s", r.ID)
		}
		values := map[string]string{}
		var args []any
		for _, p := range r.Params {
			raw := p + " \"fixture\"\n日本語 {{.literal}}"
			switch {
			case strings.HasSuffix(p, "Quoted"):
				values[p] = strconv.Quote(raw)
				args = append(args, raw)
			case p == "approved" || p == "listenerReady":
				values[p] = "false"
				args = append(args, false)
			case p == "attempts" || p == "retryAt":
				values[p] = "123"
				args = append(args, 123)
			default:
				values[p] = raw
				args = append(args, raw)
			}
		}
		if got, want := dashboardRender(t, r.En, values), fmt.Sprintf(format, args...); got != want {
			t.Fatalf("original format bytes changed: %s\n%q\n%q", r.ID, got, want)
		}
		checked++
	}
	if checked != 5 {
		t.Fatal("original formatter coverage missing")
	}
}
