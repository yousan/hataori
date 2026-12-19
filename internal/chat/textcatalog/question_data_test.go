package textcatalog

// This family is independently testable with only this file, its assets, the
// inspected producer source, and the standard library. It never calls the loader
// or imports the chat runtime, and can run without any sibling catalog family.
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
	"strings"
	"testing"
	"text/template"
	"unicode/utf8"
)

type questionRow struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

func questionReadJSON(t *testing.T, path string, out any) {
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
		t.Fatalf("%s: trailing JSON: %v", path, err)
	}
}

func questionRows(t *testing.T) []questionRow {
	t.Helper()
	var rows []questionRow
	questionReadJSON(t, "data/question.json", &rows)
	return rows
}

var questionField = regexp.MustCompile(`^[ \t\r\n]*\.([A-Za-z_][A-Za-z0-9_]*)[ \t\r\n]*$`)
var questionName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func questionFields(body string) ([]string, error) {
	var names []string
	for {
		_, action, found := strings.Cut(body, "{{")
		if !found {
			slices.Sort(names)
			return slices.Compact(names), nil
		}
		inner, rest, closed := strings.Cut(action, "}}")
		m := questionField.FindStringSubmatch(inner)
		if !closed || m == nil {
			return nil, fmt.Errorf("only literal field substitutions are allowed")
		}
		names = append(names, m[1])
		body = rest
	}
}

func questionValidate(rows []questionRow) error {
	if len(rows) == 0 {
		return fmt.Errorf("empty family")
	}
	seen := map[string]bool{}
	for _, r := range rows {
		if !strings.HasPrefix(r.ID, "question.") || r.ID == "question." || seen[r.ID] {
			return fmt.Errorf("invalid or duplicate ID %q", r.ID)
		}
		seen[r.ID] = true
		if r.Kind != "text" && r.Kind != "button" && r.Kind != "description" {
			return fmt.Errorf("%s: invalid kind", r.ID)
		}
		if r.Params == nil {
			return fmt.Errorf("%s: params must be an array", r.ID)
		}
		params := slices.Clone(r.Params)
		slices.Sort(params)
		for i, p := range params {
			if !questionName.MatchString(p) || i > 0 && params[i-1] == p {
				return fmt.Errorf("%s: invalid or duplicate parameter", r.ID)
			}
		}
		for _, body := range []string{r.EN, r.JA} {
			if strings.TrimSpace(body) == "" || !utf8.ValidString(body) {
				return fmt.Errorf("%s: both languages must have UTF-8 text", r.ID)
			}
			fields, err := questionFields(body)
			if err != nil || !slices.Equal(fields, params) {
				return fmt.Errorf("%s: fields differ from parameters: %v", r.ID, err)
			}
			// Slack's 75-rune limit is stricter than Discord's 80.
			if r.Kind == "button" && (len(params) != 0 || utf8.RuneCountInString(body) > 75 || strings.ContainsAny(body, "\r\n")) {
				return fmt.Errorf("%s: invalid button label", r.ID)
			}
		}
	}
	return nil
}

func questionRender(t *testing.T, r questionRow, lang string, values map[string]string) string {
	t.Helper()
	if len(values) != len(r.Params) {
		t.Fatalf("%s: wrong parameter count", r.ID)
	}
	for _, p := range r.Params {
		if _, ok := values[p]; !ok {
			t.Fatalf("%s: missing %s", r.ID, p)
		}
	}
	body := r.EN
	if lang == "ja" {
		body = r.JA
	}
	tmpl, err := template.New(r.ID).Option("missingkey=error").Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := tmpl.Execute(&out, values); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestQuestionFamily(t *testing.T) {
	if err := questionValidate(questionRows(t)); err != nil {
		t.Fatal(err)
	}
}

func TestQuestionFamilyRejectsBreakage(t *testing.T) {
	changes := map[string]func(*questionRow){
		"missing Japanese": func(r *questionRow) { r.JA = "" },
		"blank Japanese":   func(r *questionRow) { r.JA = " \n" },
		"missing English":  func(r *questionRow) { r.EN = "" },
		"null params":      func(r *questionRow) { r.Params = nil },
		"wrong family":     func(r *questionRow) { r.ID = "other.notice" },
		"empty suffix":     func(r *questionRow) { r.ID = "question." },
		"invalid kind":     func(r *questionRow) { r.Kind = "heading" },
		"invalid name":     func(r *questionRow) { r.Params = []string{"1invalid"} },
		"duplicate param":  func(r *questionRow) { r.Params = []string{"x", "x"} },
		"extra field":      func(r *questionRow) { r.JA += "{{.extra}}" },
		"nested field":     func(r *questionRow) { r.JA += "{{.a.b}}" },
		"function":         func(r *questionRow) { r.EN += `{{printf "%s" .x}}` },
		"control flow":     func(r *questionRow) { r.EN += "{{if .x}}{{end}}" },
		"definition":       func(r *questionRow) { r.EN += `{{define "x"}}x{{end}}` },
		"trim marker":      func(r *questionRow) { r.JA += "{{- .x}}" },
		"unclosed action":  func(r *questionRow) { r.JA += "{{.x" },
		"changed placeholder": func(r *questionRow) {
			if len(r.Params) > 0 {
				r.JA = strings.ReplaceAll(r.JA, "{{."+r.Params[0]+"}}", "{{.renamed}}")
			} else {
				r.JA += "{{.renamed}}"
			}
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			for _, row := range questionRows(t) {
				change(&row)
				if questionValidate([]questionRow{row}) == nil {
					t.Errorf("%s accepted invalid row %s", name, row.ID)
				}
			}
		})
	}
	rows := questionRows(t)
	if questionValidate(append(rows, rows[0])) == nil {
		t.Fatal("duplicate ID accepted")
	}
}

func TestQuestionParametersStayLiteral(t *testing.T) {
	for _, r := range questionRows(t) {
		for _, value := range []string{"{{.principal}}", `{{template "x"}}`, "{{", "Approve", "ask:request#1", "日本語\n<tag> & \"quote\""} {
			values := map[string]string{}
			var pairs []string
			for _, p := range r.Params {
				values[p] = value + "#" + p
				pairs = append(pairs, "{{."+p+"}}", values[p])
			}
			for lang, body := range map[string]string{"en": r.EN, "ja": r.JA} {
				want := strings.NewReplacer(pairs...).Replace(body)
				if got := questionRender(t, r, lang, values); got != want {
					t.Fatalf("%s %s: parameter changed: got %q, want %q", r.ID, lang, got, want)
				}
			}
		}
	}
}

// Recipes are fixture composition only, not a runtime parameter adapter. String
// leaves are already formatted opaque values; only explicit recipe nodes render.
func questionRecipe(t *testing.T, raw json.RawMessage, lang string, rows map[string]questionRow, used map[string]bool) string {
	t.Helper()
	var literal string
	if json.Unmarshal(raw, &literal) == nil {
		return literal
	}
	var recipe struct {
		ID        string                     `json:"id"`
		Params    map[string]json.RawMessage `json:"params"`
		Parts     []json.RawMessage          `json:"parts"`
		Separator string                     `json:"separator"`
	}
	if err := json.Unmarshal(raw, &recipe); err != nil {
		t.Fatal(err)
	}
	if recipe.Parts != nil {
		var parts []string
		for _, p := range recipe.Parts {
			parts = append(parts, questionRecipe(t, p, lang, rows, used))
		}
		return strings.Join(parts, recipe.Separator)
	}
	r, ok := rows[recipe.ID]
	if !ok {
		t.Fatalf("unknown recipe ID %q", recipe.ID)
	}
	used[r.ID] = true
	values := map[string]string{}
	for p, v := range recipe.Params {
		values[p] = questionRecipe(t, v, lang, rows, used)
	}
	return questionRender(t, r, lang, values)
}

type questionEvent struct {
	Action, Outcome, Principal, Reason, ReasonCode, Repo, Agent, Model, Effort, Machine, Question string
	Number, Target, Deferred                                                                      int64
	Research                                                                                      bool
	Outside                                                                                       []questionOutsideText
}

func TestQuestionExamples(t *testing.T) {
	rows := questionRows(t)
	if err := questionValidate(rows); err != nil {
		t.Fatal(err)
	}
	byID := map[string]questionRow{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	var examples []struct {
		Name     string          `json:"name"`
		Recipe   json.RawMessage `json:"recipe"`
		Producer string          `json:"producer"`
		Event    questionEvent   `json:"event"`
		EN       string          `json:"en"`
		JA       string          `json:"ja"`
	}
	questionReadJSON(t, "testdata/question/examples.json", &examples)
	if len(examples) != 107 {
		t.Fatalf("expected 107 scoped examples, got %d", len(examples))
	}
	used, names := map[string]bool{}, map[string]bool{}
	for _, ex := range examples {
		if names[ex.Name] {
			t.Fatalf("duplicate example %s", ex.Name)
		}
		names[ex.Name] = true
		t.Run(ex.Name, func(t *testing.T) {
			for lang, want := range map[string]string{"en": ex.EN, "ja": ex.JA} {
				got := questionRecipe(t, ex.Recipe, lang, byID, used)
				if got != want {
					t.Errorf("%s bytes differ:\n got %q\nwant %q", lang, got, want)
				}
				if lang == "en" {
					switch ex.Producer {
					case "OutsideLine":
						want = questionEnglishOutsideLine(ex.Event.Outside)
					case "proposalText":
						want = questionEnglishProposalText(ex.Event)
					case "proposalDone":
						want = questionEnglishProposalDone("", ex.Event)
					case "":
					default:
						t.Fatalf("unknown producer %s", ex.Producer)
					}
					if got != want {
						t.Errorf("English differs from producer:\n got %q\nwant %q", got, want)
					}
				}
			}
		})
	}
	for _, r := range rows {
		if !used[r.ID] {
			t.Errorf("no example for %s", r.ID)
		}
	}
}

func questionFunction(t *testing.T, path, name string) (string, string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, b, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != name {
			continue
		}
		var body bytes.Buffer
		if err := format.Node(&body, fset, fn.Body); err != nil {
			t.Fatal(err)
		}
		return string(b[fset.Position(fn.Pos()).Offset:fset.Position(fn.End()).Offset]), body.String()
	}
	t.Fatalf("no %s in %s", name, path)
	return "", ""
}

func TestQuestionSourceInventory(t *testing.T) {
	var inv struct {
		InspectedSHA string `json:"inspected_sha"`
		Entries      []struct {
			ID, Path, Function, Source string
			InspectedSHA               string `json:"inspected_sha"`
		} `json:"entries"`
		Exclusions []struct {
			Path, Function, Reason string
			InspectedSHA           string `json:"inspected_sha"`
		} `json:"exclusions"`
	}
	questionReadJSON(t, "testdata/question/inventory.json", &inv)
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(inv.InspectedSHA) || len(inv.Exclusions) == 0 {
		t.Fatal("inventory needs an inspected commit and explicit exclusions")
	}
	seen := map[string]bool{}
	for _, e := range inv.Entries {
		if e.InspectedSHA != inv.InspectedSHA || e.Source == "" || seen[e.ID] {
			t.Fatalf("invalid inventory entry %s", e.ID)
		}
		seen[e.ID] = true
		fn, _ := questionFunction(t, filepath.Join("../../..", e.Path), e.Function)
		if !strings.Contains(fn, e.Source) {
			t.Errorf("%s: refresh inspected source: %s no longer contains %q", e.ID, e.Function, e.Source)
		}
	}
	rows := questionRows(t)
	if len(rows) != len(seen) {
		t.Fatal("inventory and family have different ID counts")
	}
	for _, r := range rows {
		if !seen[r.ID] {
			t.Errorf("%s has no source inventory", r.ID)
		}
	}
	for _, e := range inv.Exclusions {
		if e.Path == "" || e.Function == "" || e.Reason == "" || e.InspectedSHA != inv.InspectedSHA {
			t.Error("incomplete exclusion")
		}
	}
	// The English reference functions below are verbatim producer copies. Check
	// their AST bodies, so an unnoticed source change cannot leave a stale oracle.
	for _, pair := range [][2]string{{"proposalText", "questionEnglishProposalText"}, {"proposalDone", "questionEnglishProposalDone"}} {
		_, source := questionFunction(t, "../show.go", pair[0])
		_, oracle := questionFunction(t, "question_data_test.go", pair[1])
		if source != oracle {
			t.Errorf("%s oracle differs from producer; inspect and refresh fixtures", pair[0])
		}
	}
	_, source := questionFunction(t, "../../store/outside.go", "OutsideLine")
	_, oracle := questionFunction(t, "question_data_test.go", "questionEnglishOutsideLine")
	if source != oracle {
		t.Error("OutsideLine oracle differs from producer; inspect and refresh fixtures")
	}
}

// Copied from internal/chat/show.go at 2cdb8975e0fdfaeb5796356b6d59e3a24c611b01,
// with the agent shown first since #2140.
func questionEnglishProposalText(d questionEvent) string {
	var with []string
	if d.Agent != "" {
		with = append(with, "agent "+d.Agent)
	}
	if d.Model != "" {
		with = append(with, "model "+d.Model)
	}
	if d.Effort != "" {
		with = append(with, "effort "+d.Effort)
	}
	if d.Machine != "" {
		with = append(with, "machine "+d.Machine)
	}
	what := fmt.Sprintf("start a thread in %s", d.Repo)
	if d.Research {
		what = fmt.Sprintf("start a read-only research thread, without the repository's settings, in %s", d.Repo)
	}
	if d.Action == "send" {
		what = fmt.Sprintf("send to thread %d", d.Target)
		if d.Deferred != 0 {
			what = fmt.Sprintf("queue deferred instruction %d for the same worker of thread %d", d.Deferred, d.Target)
		}
		if d.Question != "" {
			what += ", as the answer to its open question"
		}
	}
	if len(with) > 0 {
		what += " (" + strings.Join(with, ", ") + ")"
	}
	text := what + "?"
	if line := store.OutsideLine(d.Outside); line != "" {
		text = line + "\n" + text
	}
	return text
}

// Copied from internal/chat/show.go at f128917d6d2bc4b339cd834ce1747aa60bde8c77,
// with the failed reason rendered from its code since #1919, in the thread's
// scope language since #2131, and the failed deferred reason from its code
// since #2905.
func questionEnglishProposalDone(scope string, d questionEvent) string {
	if d.Deferred != 0 {
		if d.Outcome == "run" {
			return fmt.Sprintf("Approved by %s: deferred instruction %d is queued for the same worker of thread %d; delivery is not yet confirmed.", d.Principal, d.Deferred, d.Target)
		}
		reason := d.Reason
		if d.ReasonCode != "" {
			// Since 4.24 a failed deferred proposal names its reason by
			// code; one written before keeps its words.
			reason = f.proposalReason(scope, d)
		}
		return fmt.Sprintf("Deferred instruction %d was not queued: proposal %d outcome %s. %s", d.Deferred, d.Number, d.Outcome, reason)
	}
	not := "was not started"
	if d.Action == "send" {
		not = "was not sent"
	}
	switch d.Outcome {
	case "run":
		if d.Action == "send" {
			return fmt.Sprintf("Approved by %s: proposal %d was sent to thread %d.", d.Principal, d.Number, d.Target)
		}
		return fmt.Sprintf("Approved by %s: proposal %d started thread %d.", d.Principal, d.Number, d.Target)
	case "refused":
		return fmt.Sprintf("Refused by %s: proposal %d %s.", d.Principal, d.Number, not)
	case "busy":
		return fmt.Sprintf("Approved by %s, but thread %d was running a turn or waiting on a question: proposal %d %s.", d.Principal, d.Target, d.Number, not)
	case "ended":
		return fmt.Sprintf("Approved by %s, but the question of thread %d it answered was no longer open: proposal %d %s.", d.Principal, d.Target, d.Number, not)
	case "closed":
		return fmt.Sprintf("Approved by %s, but thread %d is closed: proposal %d %s.", d.Principal, d.Target, d.Number, not)
	}
	return fmt.Sprintf("Approved by %s, but proposal %d %s: %s.", d.Principal, d.Number, not, f.proposalReason(scope, d))
}

// A test-only namespace keeps the copied producer body verbatim while this
// family stays standalone and standard-library-only. The helper is AST-checked
// against store.OutsideLine above; it does not call the runtime or loader.
type questionOutsideText struct{ Kind, ID string }

// The copied proposalDone body asks the front end for a failed proposal's
// reason, which the actionreason family renders from its code. Here an
// example's reason is that already rendered English reason.
var f = struct {
	proposalReason func(string, questionEvent) string
}{func(_ string, d questionEvent) string { return d.Reason }}

var store = struct {
	OutsideLine func([]questionOutsideText) string
}{questionEnglishOutsideLine}

// Copied from internal/store/outside.go at 2cdb8975e0fdfaeb5796356b6d59e3a24c611b01.
func questionEnglishOutsideLine(sources []questionOutsideText) string {
	if len(sources) == 0 {
		return ""
	}
	var names []string
	for _, source := range sources {
		names = append(names, fmt.Sprintf("%q %q", source.Kind, source.ID))
	}
	return "hataori: this conversation is marked by outside text: " + strings.Join(names, ", ") + ". Starts, sends and answers require a person's approval, including under act."
}
