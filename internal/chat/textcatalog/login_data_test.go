package textcatalog

// Tests for the login message family (data/login.json). They use only the
// standard library and this family's files, so they pass without the
// catalog loader or any other family. Every name here starts with "login"
// so that it cannot collide with the loader's or a sibling family's.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"text/template"
	"unicode/utf8"
)

const (
	loginFamilyFile = "data/login.json"
	loginTestdata   = "testdata/login"
	// The smallest button label limit among the committed drivers, in
	// characters: Slack's 75 (internal/surface/slack/choice_blocks.go);
	// Discord's is 80 (internal/surface/discord/direct.go).
	loginMaxButtonLabel = 75
)

type loginRow struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

// loginReadJSON decodes path into v, refusing unknown fields and trailing data.
func loginReadJSON(t *testing.T, path string, v any) {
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
	if err := d.Decode(v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if d.More() {
		t.Fatalf("%s: data after the JSON value", path)
	}
}

func loginRows(t *testing.T) []loginRow {
	t.Helper()
	var rows []loginRow
	loginReadJSON(t, loginFamilyFile, &rows)
	return rows
}

// loginFieldRE is one template action. Only a single field, such as
// {{.thread}}, is allowed inside it, with ASCII blanks around it.
var loginFieldRE = regexp.MustCompile(`^[ \t\r\n]*\.([A-Za-z_][A-Za-z0-9_]*)[ \t\r\n]*$`)

// loginFields returns the fields a template uses, in order of first use, or
// an error when it holds anything other than literal text and single-field
// actions.
func loginFields(body string) ([]string, error) {
	var fields []string
	for {
		_, action, found := strings.Cut(body, "{{")
		if !found {
			return fields, nil
		}
		inner, rest, closed := strings.Cut(action, "}}")
		m := loginFieldRE.FindStringSubmatch(inner)
		if !closed || m == nil {
			return nil, errors.New("only single-field substitutions are allowed")
		}
		if !slices.Contains(fields, m[1]) {
			fields = append(fields, m[1])
		}
		body = rest
	}
}

// loginValidate checks the family as the shared catalog contract states it.
func loginValidate(rows []loginRow) error {
	if len(rows) == 0 {
		return errors.New("no rows")
	}
	seen := map[string]bool{}
	for _, r := range rows {
		if !strings.HasPrefix(r.ID, "login.") || r.ID == "login." {
			return fmt.Errorf("%q: the ID does not start with login.", r.ID)
		}
		if seen[r.ID] {
			return fmt.Errorf("%q: duplicate ID", r.ID)
		}
		seen[r.ID] = true
		if r.Kind != "text" && r.Kind != "button" && r.Kind != "description" {
			return fmt.Errorf("%q: kind %q", r.ID, r.Kind)
		}
		if r.Params == nil {
			return fmt.Errorf("%q: params is not an array", r.ID)
		}
		declared := slices.Clone(r.Params)
		slices.Sort(declared)
		if len(slices.Compact(declared)) != len(r.Params) {
			return fmt.Errorf("%q: a parameter is declared twice", r.ID)
		}
		for lang, body := range map[string]string{"en": r.EN, "ja": r.JA} {
			if strings.TrimSpace(body) == "" {
				return fmt.Errorf("%q: no %s text", r.ID, lang)
			}
			used, err := loginFields(body)
			if err != nil {
				return fmt.Errorf("%q %s: %v", r.ID, lang, err)
			}
			slices.Sort(used)
			if !slices.Equal(used, declared) {
				return fmt.Errorf("%q %s: uses %v, declares %v", r.ID, lang, used, declared)
			}
		}
		if r.Kind == "button" {
			for _, label := range []string{r.EN, r.JA} {
				if n := utf8.RuneCountInString(label); n > loginMaxButtonLabel || strings.ContainsAny(label, "\r\n") {
					return fmt.Errorf("%q: button label of %d characters or with a line break", r.ID, n)
				}
			}
			if len(r.Params) != 0 {
				return fmt.Errorf("%q: a button label takes no parameters", r.ID)
			}
		}
	}
	return nil
}

// loginRender substitutes each field once with its value, as is: a value is
// never read as a template, and nothing in it is translated.
func loginRender(body string, params map[string]string) (string, error) {
	var b strings.Builder
	for {
		literal, action, found := strings.Cut(body, "{{")
		b.WriteString(literal)
		if !found {
			return b.String(), nil
		}
		inner, rest, _ := strings.Cut(action, "}}")
		m := loginFieldRE.FindStringSubmatch(inner)
		if m == nil {
			return "", errors.New("not a single field")
		}
		v, ok := params[m[1]]
		if !ok {
			return "", fmt.Errorf("no value for %q", m[1])
		}
		b.WriteString(v)
		body = rest
	}
}

func loginByID(rows []loginRow) map[string]loginRow {
	byID := map[string]loginRow{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	return byID
}

func TestLoginFamilyIsValid(t *testing.T) {
	if err := loginValidate(loginRows(t)); err != nil {
		t.Fatal(err)
	}
}

// The checks fail when a translation is missing, a placeholder changes, or
// the declared parameters drift from the templates.
func TestLoginFamilyValidationCatchesBreakage(t *testing.T) {
	rows := loginRows(t)
	breakages := map[string]func(r *loginRow) bool{
		"no Japanese":     func(r *loginRow) bool { r.JA = ""; return true },
		"blank Japanese":  func(r *loginRow) bool { r.JA = " \n"; return true },
		"no English":      func(r *loginRow) bool { r.EN = ""; return true },
		"extra parameter": func(r *loginRow) bool { r.Params = append(slices.Clone(r.Params), "extra"); return true },
		"null params":     func(r *loginRow) bool { r.Params = nil; return true },
		"bad kind":        func(r *loginRow) bool { r.Kind = "title"; return true },
		"bad prefix":      func(r *loginRow) bool { r.ID = "logins." + r.ID; return true },
		"Japanese placeholder renamed": func(r *loginRow) bool {
			if len(r.Params) == 0 {
				return false
			}
			r.JA = strings.Replace(r.JA, "{{."+r.Params[0]+"}}", "{{.renamed}}", 1)
			return true
		},
		"English placeholder renamed": func(r *loginRow) bool {
			if len(r.Params) == 0 {
				return false
			}
			r.EN = strings.Replace(r.EN, "{{."+r.Params[0]+"}}", "{{.renamed}}", 1)
			return true
		},
		"Japanese placeholder dropped": func(r *loginRow) bool {
			if len(r.Params) == 0 {
				return false
			}
			r.JA = strings.ReplaceAll(r.JA, "{{."+r.Params[0]+"}}", "")
			return true
		},
		"template function": func(r *loginRow) bool { r.JA += "{{printf \"%s\" .x}}"; return true },
		"control flow":      func(r *loginRow) bool { r.EN += "{{if .x}}{{end}}"; return true },
	}
	for name, brk := range breakages {
		for i := range rows {
			broken := slices.Clone(rows)
			if !brk(&broken[i]) {
				continue
			}
			if loginValidate(broken) == nil {
				t.Errorf("%s in %q: still valid", name, rows[i].ID)
			}
		}
	}
	dup := append(slices.Clone(rows), rows[0])
	if loginValidate(dup) == nil {
		t.Error("a duplicate ID: still valid")
	}
}

// Values go in literally: a value that looks like a template, or like
// another message of this family, comes out unchanged in both languages.
func TestLoginParametersAreLiteral(t *testing.T) {
	values := []string{"{{.agent}}", `{{template "x"}}`, "{{", "Logged in again.", "a\nb <c> & \"d\""}
	for _, r := range loginRows(t) {
		for _, v := range values {
			params := map[string]string{}
			var pairs []string
			for _, p := range r.Params {
				params[p] = v + "#" + p
				pairs = append(pairs, "{{."+p+"}}", v+"#"+p)
			}
			for lang, body := range map[string]string{"en": r.EN, "ja": r.JA} {
				got, err := loginRender(body, params)
				if err != nil {
					t.Fatalf("%s %s: %v", r.ID, lang, err)
				}
				// The templates use no blanks inside actions, so one pass of
				// plain replacement is the literal substitution expected.
				if want := strings.NewReplacer(pairs...).Replace(body); got != want {
					t.Errorf("%s %s with %q:\n got %q\nwant %q", r.ID, lang, v, got, want)
				}
			}
		}
	}
}

type loginExample struct {
	Name  string `json:"name"`
	Parts []struct {
		ID      string            `json:"id"`
		Params  map[string]string `json:"params"`
		Literal string            `json:"literal"`
	} `json:"parts"`
	Buttons []string `json:"buttons"`
}

// The examples render the owner's message about an outage from its lines,
// as the current code joins them. English matches the current bytes,
// captured from internal/chat at the inventory's inspected commit.
func TestLoginExamples(t *testing.T) {
	byID := loginByID(loginRows(t))
	var examples []loginExample
	loginReadJSON(t, filepath.Join(loginTestdata, "examples.json"), &examples)
	var names []string
	for _, ex := range examples {
		names = append(names, ex.Name)
		for _, lang := range []string{"en", "ja"} {
			var lines []string
			for _, p := range ex.Parts {
				if p.ID == "" {
					lines = append(lines, p.Literal)
					continue
				}
				r, ok := byID[p.ID]
				if !ok {
					t.Fatalf("%s: unknown ID %q", ex.Name, p.ID)
				}
				body := map[string]string{"en": r.EN, "ja": r.JA}[lang]
				if len(p.Params) != len(r.Params) {
					t.Fatalf("%s %s: values %v for parameters %v", ex.Name, p.ID, p.Params, r.Params)
				}
				line, err := loginRender(body, p.Params)
				if err != nil {
					t.Fatalf("%s %s: %v", ex.Name, p.ID, err)
				}
				// Go's text/template gives the same text for these values.
				var viaTemplate bytes.Buffer
				tmpl := template.Must(template.New(p.ID).Option("missingkey=error").Parse(body))
				if err := tmpl.Execute(&viaTemplate, p.Params); err != nil || viaTemplate.String() != line {
					t.Errorf("%s %s %s: text/template gives %q, %v", ex.Name, p.ID, lang, viaTemplate.String(), err)
				}
				lines = append(lines, line)
			}
			got := strings.Join(lines, "\n")
			want, err := os.ReadFile(filepath.Join(loginTestdata, "examples", ex.Name+"."+lang+".txt"))
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("%s %s:\n got %q\nwant %q", ex.Name, lang, got, want)
			}
			for _, id := range ex.Buttons {
				if r, ok := byID[id]; !ok || r.Kind != "button" {
					t.Errorf("%s: %q is not a button", ex.Name, id)
				}
			}
		}
	}
	for _, need := range []string{"code-entry", "device-code", "expired", "restored"} {
		if !slices.Contains(names, need) {
			t.Errorf("no %s example", need)
		}
	}
	if b := byID["login.button.new_link"]; b.EN != "New link" {
		t.Errorf("button %q, want the current label", b.EN)
	}
}

// Every message has a recorded source, and the inventory names nothing
// the family lacks.
func TestLoginSourceInventory(t *testing.T) {
	var inv struct {
		InspectedSHA string `json:"inspected_sha"`
		File         string `json:"file"`
		Entries      []struct {
			ID      string `json:"id"`
			Sources []struct {
				Function string `json:"function"`
				Source   string `json:"source"`
			} `json:"sources"`
		} `json:"entries"`
		Exclusions []struct {
			Function string `json:"function"`
			Source   string `json:"source"`
			Reason   string `json:"reason"`
		} `json:"exclusions"`
	}
	loginReadJSON(t, filepath.Join(loginTestdata, "inventory.json"), &inv)
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(inv.InspectedSHA) || inv.File != "internal/chat/login.go" {
		t.Fatalf("inspected %q at %q", inv.File, inv.InspectedSHA)
	}
	byID := loginByID(loginRows(t))
	listed := map[string]bool{}
	for _, e := range inv.Entries {
		if _, ok := byID[e.ID]; !ok || listed[e.ID] {
			t.Errorf("inventory entry %q: not in the family, or listed twice", e.ID)
		}
		listed[e.ID] = true
		if len(e.Sources) == 0 {
			t.Errorf("%q: no source", e.ID)
		}
		for _, s := range e.Sources {
			if s.Function == "" || s.Source == "" {
				t.Errorf("%q: a source without its function or text", e.ID)
			}
		}
	}
	for id := range byID {
		if !listed[id] {
			t.Errorf("%q: not in the inventory", id)
		}
	}
	if len(inv.Exclusions) == 0 {
		t.Error("no exclusions listed")
	}
	for _, x := range inv.Exclusions {
		if x.Function == "" || x.Source == "" || x.Reason == "" {
			t.Errorf("exclusion %+v: incomplete", x)
		}
	}
}
