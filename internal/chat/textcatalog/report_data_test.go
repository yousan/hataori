package textcatalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"
)

// This family's tests deliberately use no loader, sibling data or adapter API.
// The helper below is test-only single-pass substitution, not runtime wiring.
type reportDataEntry struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

var reportDataField = regexp.MustCompile(`\{\{\.([a-z][a-z0-9_]*)\}\}`)
var reportDataName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

func reportDataRead(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func reportDataDecode(raw []byte) ([]reportDataEntry, error) {
	if !utf8.Valid(raw) {
		return nil, fmt.Errorf("report catalog is not UTF-8")
	}
	var entries []reportDataEntry
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&entries); err != nil {
		return nil, err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("expected one JSON array")
	}
	if err := reportDataValidate(entries); err != nil {
		return nil, err
	}
	return entries, nil
}

func reportDataFields(text string) ([]string, error) {
	if !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("missing or invalid text")
	}
	rest := reportDataField.ReplaceAllString(text, "")
	if strings.Contains(rest, "{{") || strings.Contains(rest, "}}") {
		return nil, fmt.Errorf("only single-field placeholders are allowed")
	}
	seen := map[string]bool{}
	for _, m := range reportDataField.FindAllStringSubmatch(text, -1) {
		seen[m[1]] = true
	}
	fields := make([]string, 0, len(seen))
	for name := range seen {
		fields = append(fields, name)
	}
	sort.Strings(fields)
	return fields, nil
}

func reportDataValidate(entries []reportDataEntry) error {
	if len(entries) == 0 {
		return fmt.Errorf("empty report catalog")
	}
	ids := map[string]bool{}
	for _, e := range entries {
		if !strings.HasPrefix(e.ID, "report.") || !reportDataName.MatchString(strings.TrimPrefix(e.ID, "report.")) || ids[e.ID] {
			return fmt.Errorf("invalid or duplicate report ID")
		}
		ids[e.ID] = true
		if e.Kind != "text" && e.Kind != "button" && e.Kind != "description" {
			return fmt.Errorf("%s: invalid kind", e.ID)
		}
		if e.Params == nil {
			return fmt.Errorf("%s: params must be an array", e.ID)
		}
		declared := append([]string{}, e.Params...)
		sort.Strings(declared)
		for i, p := range declared {
			if !reportDataName.MatchString(p) || i > 0 && declared[i-1] == p {
				return fmt.Errorf("%s: invalid or duplicate parameter", e.ID)
			}
		}
		for _, text := range []string{e.EN, e.JA} {
			fields, err := reportDataFields(text)
			if err != nil || !reflect.DeepEqual(fields, declared) {
				return fmt.Errorf("%s: missing text or mismatched parameters", e.ID)
			}
			// The strictest committed driver limit is 75 Unicode code points;
			// source-inventory.json records both bounds and their source paths.
			if e.Kind == "button" && utf8.RuneCountInString(text) > 75 {
				return fmt.Errorf("%s: button label exceeds the committed bound", e.ID)
			}
		}
	}
	return nil
}

func reportDataLoad(t *testing.T) []reportDataEntry {
	t.Helper()
	entries, err := reportDataDecode(reportDataRead(t, "data/report.json"))
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func reportDataFind(t *testing.T, entries []reportDataEntry, id string) reportDataEntry {
	t.Helper()
	for _, e := range entries {
		if e.ID == id {
			return e
		}
	}
	t.Fatalf("missing %s", id)
	return reportDataEntry{}
}

func reportDataRender(e reportDataEntry, lang string, params map[string]string) (string, error) {
	if len(params) != len(e.Params) {
		return "", fmt.Errorf("incorrect parameters")
	}
	for _, name := range e.Params {
		if _, ok := params[name]; !ok {
			return "", fmt.Errorf("missing parameter")
		}
	}
	text := e.EN
	if lang == "ja" {
		text = e.JA
	} else if lang != "en" {
		return "", fmt.Errorf("unsupported language")
	}
	return reportDataField.ReplaceAllStringFunc(text, func(field string) string {
		return params[field[3:len(field)-2]]
	}), nil
}

func TestReportDataInventory(t *testing.T) {
	entries := reportDataLoad(t)
	var inventory struct {
		Sources []struct {
			ID, File, Function, English, Original string
			// JSON names match the deliberately small source manifest.
			SHA string `json:"inspected_sha"`
		} `json:"sources"`
		Exclusions []struct{ Content, Reason string } `json:"exclusions"`
		Limits     []struct {
			File, Function string
			Max            int `json:"max_code_points"`
		} `json:"button_limits"`
	}
	if err := json.Unmarshal(reportDataRead(t, "testdata/report/source-inventory.json"), &inventory); err != nil {
		t.Fatal(err)
	}
	wantIDs := []string{"report.offer", "report.review_draft", "report.summary_offer", "report.request_summary", "report.summary_success", "report.summary_failure"}
	if len(entries) != len(wantIDs) || len(inventory.Sources) != len(wantIDs) {
		t.Fatal("the complete six-message source inventory is required")
	}
	seen := map[string]bool{}
	for _, source := range inventory.Sources {
		e := reportDataFind(t, entries, source.ID)
		if seen[source.ID] || source.SHA != "d27bc14e912b6235038aea1919c30ddace669d7d" || source.File == "" || source.Function == "" || source.Original == "" || e.EN != source.English {
			t.Fatalf("%s: missing or mismatched original English/source mapping", source.ID)
		}
		seen[source.ID] = true
	}
	for _, id := range wantIDs {
		reportDataFind(t, entries, id)
	}
	if len(inventory.Exclusions) < 5 {
		t.Fatal("opaque content, private errors and dependent tracker strings must be excluded explicitly")
	}
	for _, excluded := range inventory.Exclusions {
		if excluded.Content == "" || excluded.Reason == "" {
			t.Fatal("every exclusion needs a reason")
		}
	}
	if len(inventory.Limits) != 2 || inventory.Limits[0].Max != 80 || inventory.Limits[1].Max != 75 {
		t.Fatal("committed button bounds must remain explicit")
	}
	for _, limit := range inventory.Limits {
		if limit.File == "" || limit.Function == "" {
			t.Fatal("button bound needs its repository source")
		}
		for _, e := range entries {
			if e.Kind == "button" && (utf8.RuneCountInString(e.EN) > limit.Max || utf8.RuneCountInString(e.JA) > limit.Max) {
				t.Fatalf("%s: label exceeds committed bound %d", e.ID, limit.Max)
			}
		}
	}
}

func TestReportDataExamples(t *testing.T) {
	entries := reportDataLoad(t)
	var opaque struct {
		Title, Body, URL string
		Prompt           string `json:"summary_prompt"`
		PrivateError     string `json:"private_error"`
	}
	if err := json.Unmarshal(reportDataRead(t, "testdata/report/opaque.json"), &opaque); err != nil {
		t.Fatal(err)
	}
	if opaque.Title == "" || opaque.Body == "" || opaque.Prompt == "" || opaque.URL == "" || opaque.PrivateError == "" {
		t.Fatal("opaque example must include all excluded content")
	}
	for _, lang := range []string{"en", "ja"} {
		t.Run(lang, func(t *testing.T) {
			render := func(id string, values map[string]string) string {
				t.Helper()
				text, err := reportDataRender(reportDataFind(t, entries, id), lang, values)
				if err != nil {
					t.Fatal(err)
				}
				return text
			}
			offer := render("report.offer", map[string]string{"count": "3", "thread": "#42 https://example.invalid/thread/42", "draft": opaque.Body}) + render("report.summary_offer", nil)
			success := render("report.summary_success", map[string]string{"thread": "#42", "draft": opaque.Body})
			failure := render("report.summary_failure", nil)
			for name, got := range map[string]string{"offer": offer, "summary-success": success, "summary-failure": failure} {
				want := reportDataRead(t, filepath.Join("testdata/report", name+"."+lang+".txt"))
				if !bytes.Equal([]byte(got), want) {
					t.Errorf("%s differs from its exact-byte example", name)
				}
			}
			for _, got := range []string{offer, success} {
				if strings.Count(got, opaque.Body) != 1 {
					t.Error("opaque English draft was translated, escaped or evaluated")
				}
			}
			if strings.Contains(failure, opaque.PrivateError) || strings.Contains(failure, opaque.Body) || strings.Contains(failure, opaque.Prompt) {
				t.Error("generic failure exposed excluded content")
			}
			if _, err := reportDataRender(reportDataFind(t, entries, "report.summary_failure"), lang, map[string]string{"error": opaque.PrivateError}); err == nil {
				t.Error("generic failure must accept no private error parameter")
			}
		})
	}
	// Reconstruct the original English expressions independently of the catalog.
	for id, want := range map[string]string{
		"report.offer":           fmt.Sprintf("Failure report available (%d failures). Latest thread: %s\n\n%s\nReview the draft before filing. Nothing is submitted automatically.", 3, "#42 https://example.invalid/thread/42", opaque.Body),
		"report.summary_success": "Requested agent summary for " + fmt.Sprintf("#%d", 42) + ". Review before filing; nothing is submitted automatically.\n\n" + opaque.Body,
	} {
		values := map[string]string{"thread": "#42", "draft": opaque.Body}
		if id == "report.offer" {
			values["count"], values["thread"] = "3", "#42 https://example.invalid/thread/42"
		}
		got, err := reportDataRender(reportDataFind(t, entries, id), "en", values)
		if err != nil || got != want {
			t.Errorf("%s changed the existing English bytes", id)
		}
	}
}

func TestReportDataLiteralParameters(t *testing.T) {
	for _, e := range reportDataLoad(t) {
		for _, lang := range []string{"en", "ja"} {
			params := map[string]string{}
			for _, name := range e.Params {
				params[name] = "[" + name + ": 日本語🙂 & <tag> \"quoted\"\n{{.thread}} {{if .secret}}never evaluate{{end}} $literal]"
			}
			got, err := reportDataRender(e, lang, params)
			if err != nil {
				t.Fatal(err)
			}
			for name, value := range params {
				if strings.Count(got, value) != 1 {
					t.Errorf("%s/%s: %s was not inserted literally once", e.ID, lang, name)
				}
				missing := make(map[string]string)
				for k, v := range params {
					if k != name {
						missing[k] = v
					}
				}
				if _, err := reportDataRender(e, lang, missing); err == nil {
					t.Errorf("%s: missing %s accepted", e.ID, name)
				}
			}
			params["unexpected"] = "private-extra-value"
			if _, err := reportDataRender(e, lang, params); err == nil {
				t.Errorf("%s: extra parameter accepted", e.ID)
			}
		}
	}
}

func TestReportDataRejectsMutations(t *testing.T) {
	entries := reportDataLoad(t)
	check := func(name string, mutate func([]reportDataEntry)) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			raw, err := json.Marshal(entries)
			if err != nil {
				t.Fatal(err)
			}
			var changed []reportDataEntry
			if err := json.Unmarshal(raw, &changed); err != nil {
				t.Fatal(err)
			}
			mutate(changed)
			raw, err = json.Marshal(changed)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := reportDataDecode(raw); err == nil {
				t.Fatal("invalid catalog mutation was accepted")
			}
		})
	}
	for i, e := range entries {
		check(e.ID+"/missing-ja", func(es []reportDataEntry) { es[i].JA = "" })
		check(e.ID+"/missing-en", func(es []reportDataEntry) { es[i].EN = "" })
	}
	check("ja-placeholder", func(es []reportDataEntry) { es[0].JA = strings.ReplaceAll(es[0].JA, "{{.count}}", "{{.other}}") })
	check("en-placeholder", func(es []reportDataEntry) { es[0].EN = strings.ReplaceAll(es[0].EN, "{{.thread}}", "{{.other}}") })
	check("declared-placeholder", func(es []reportDataEntry) { es[0].Params = []string{"count", "thread"} })
	check("duplicate-parameter", func(es []reportDataEntry) { es[0].Params = append(es[0].Params, "count") })
	check("duplicate-id", func(es []reportDataEntry) { es[1].ID = es[0].ID })
	check("foreign-id", func(es []reportDataEntry) { es[0].ID = "other.offer" })
	check("unknown-kind", func(es []reportDataEntry) { es[0].Kind = "unknown" })
	check("missing-array", func(es []reportDataEntry) { es[1].Params = nil })
	check("button-76-code-points", func(es []reportDataEntry) { es[1].JA = strings.Repeat("界", 76) })
	check("private-error-placeholder", func(es []reportDataEntry) { es[5].JA += "{{.error}}" })
	for _, action := range []string{"{{if .thread}}x{{end}}", "{{printf .thread}}", "{{.thread | printf}}", "{{template \"file\"}}", "{{.thread.name}}"} {
		check("forbidden-action/"+action, func(es []reportDataEntry) { es[0].JA += action })
	}
	for _, raw := range [][]byte{nil, []byte(`null`), []byte(`[]`), []byte(`{} `), []byte{0xff}, append(reportDataRead(t, "data/report.json"), []byte(` []`)...)} {
		if _, err := reportDataDecode(raw); err == nil {
			t.Error("malformed or empty JSON accepted")
		}
	}
}
