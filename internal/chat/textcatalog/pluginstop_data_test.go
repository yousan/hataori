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
	"strings"
	"testing"
	"text/template"
	"unicode/utf8"
)

// Independent of the loader and sibling test helpers: this file runs alone.
type pluginStopRow struct {
	ID, EN, JA, Kind string
	Params           []string
}

type pluginStopExample struct {
	ID, Case, EN, JA string
	Values           map[string]string
}

type pluginStopSite struct {
	ID, Path, Function, Expression, Format, Consumer string
	Params                                           []string
}

type pluginStopInventory struct {
	SHA        string
	Sites      []pluginStopSite
	Exclusions []string
}

func pluginStopRead(t *testing.T, path string, dst any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(b) {
		t.Fatalf("%s: invalid UTF-8", path)
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		t.Fatal(err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		t.Fatalf("%s: trailing JSON: %v", path, err)
	}
}

func pluginStopLoad(t *testing.T) ([]pluginStopRow, []pluginStopExample, pluginStopInventory) {
	t.Helper()
	var rows []pluginStopRow
	var examples []pluginStopExample
	var inv pluginStopInventory
	pluginStopRead(t, "data/pluginstop.json", &rows)
	pluginStopRead(t, "testdata/pluginstop/examples.json", &examples)
	pluginStopRead(t, "testdata/pluginstop/inventory.json", &inv)
	return rows, examples, inv
}

var pluginStopField = regexp.MustCompile(`\{\{\.([A-Za-z_][A-Za-z0-9_]*)\}\}`)

func pluginStopValidate(rows []pluginStopRow) error {
	seen := map[string]bool{}
	for _, r := range rows {
		if !strings.HasPrefix(r.ID, "pluginstop.") || r.ID == "pluginstop." || seen[r.ID] || r.Kind != "text" || r.Params == nil {
			return fmt.Errorf("invalid row %s", r.ID)
		}
		seen[r.ID] = true
		declared := map[string]bool{}
		for _, p := range r.Params {
			if !regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`).MatchString(p) || declared[p] {
				return fmt.Errorf("invalid parameter in %s", r.ID)
			}
			declared[p] = true
		}
		for _, text := range []string{r.EN, r.JA} {
			fields := map[string]bool{}
			for _, m := range pluginStopField.FindAllStringSubmatch(text, -1) {
				fields[m[1]] = true
			}
			rest := pluginStopField.ReplaceAllString(text, "")
			if strings.TrimSpace(text) == "" || strings.Contains(rest, "{{") || strings.Contains(rest, "}}") || !reflect.DeepEqual(fields, declared) {
				return fmt.Errorf("invalid text or fields in %s", r.ID)
			}
		}
	}
	if len(rows) != 4 {
		return fmt.Errorf("want exactly four plugin-stop forms")
	}
	return nil
}

// These formats come from the inspected producer, not from catalog templates
// or the examples. Parameter order is the source's fmt.Sprintf argument order.
func pluginStopBaseline(id string, v map[string]string) (string, []string, bool) {
	switch id {
	case "pluginstop.unknown":
		return "a plugin stopped it.", []string{}, true
	case "pluginstop.failed":
		return fmt.Sprintf("the plugin %s failed (%s), and its policy blocks the input.", v["plugin"], v["reason"]), []string{"plugin", "reason"}, true
	case "pluginstop.stopped":
		return fmt.Sprintf("the plugin %s stopped it: %s", v["plugin"], v["reason"]), []string{"plugin", "reason"}, true
	case "pluginstop.not_sent":
		return "Not sent to the agent: " + v["reason"], []string{"reason"}, true
	}
	return "", nil, false
}

func pluginStopCompare(rows []pluginStopRow, examples []pluginStopExample) error {
	if err := pluginStopValidate(rows); err != nil {
		return err
	}
	byID := map[string]pluginStopRow{}
	for _, r := range rows {
		_, params, ok := pluginStopBaseline(r.ID, nil)
		if !ok || !slices.Equal(params, r.Params) {
			return fmt.Errorf("unknown form or changed parameters: %s", r.ID)
		}
		byID[r.ID] = r
	}
	covered := map[string]bool{}
	for _, ex := range examples {
		r, ok := byID[ex.ID]
		if !ok || len(ex.Values) != len(r.Params) || covered[ex.ID+"/"+ex.Case] {
			return fmt.Errorf("invalid example: %s/%s", ex.ID, ex.Case)
		}
		for _, p := range r.Params {
			v, ok := ex.Values[p]
			if !ok || (ex.Case == "empty" && v != "") || (ex.Case == "Japanese" && !strings.ContainsAny(v, "検査入力拒否")) || (ex.Case == "template-like" && !strings.Contains(v, "{{")) {
				return fmt.Errorf("missing adversarial value for %s/%s", ex.ID, ex.Case)
			}
		}
		baseline, _, _ := pluginStopBaseline(ex.ID, ex.Values)
		if ex.EN != baseline {
			return fmt.Errorf("%s: English example differs from source baseline", ex.ID)
		}
		for _, pair := range [][2]string{{r.EN, ex.EN}, {r.JA, ex.JA}} {
			// A standard-library template inserts strings once, without evaluating
			// template-like parameter values. Compare with literal substitution too.
			tpl, err := template.New(r.ID).Option("missingkey=error").Parse(pair[0])
			if err != nil {
				return err
			}
			var out bytes.Buffer
			if err := tpl.Execute(&out, ex.Values); err != nil {
				return err
			}
			literal := pluginStopField.ReplaceAllStringFunc(pair[0], func(field string) string { return ex.Values[field[3:len(field)-2]] })
			if out.String() != pair[1] || literal != pair[1] {
				return fmt.Errorf("%s/%s: output %q differs from %q", ex.ID, ex.Case, out.String(), pair[1])
			}
		}
		covered[ex.ID+"/"+ex.Case] = true
	}
	for id := range byID {
		for _, name := range []string{"empty", "Japanese", "template-like"} {
			if !covered[id+"/"+name] {
				return fmt.Errorf("missing %s/%s example", id, name)
			}
		}
	}
	return nil
}

func TestPluginStopData(t *testing.T) {
	rows, examples, _ := pluginStopLoad(t)
	if err := pluginStopCompare(rows, examples); err != nil {
		t.Fatal(err)
	}
}

func pluginStopCode(n ast.Node) string {
	var b bytes.Buffer
	if err := format.Node(&b, token.NewFileSet(), n); err != nil {
		panic(err)
	}
	return b.String()
}

func pluginStopSource(t *testing.T, inv pluginStopInventory) error {
	t.Helper()
	if inv.SHA != "939630cc0e6ddc1a199d4940ee61480d0133b619" || len(inv.Sites) != 7 || len(inv.Exclusions) == 0 {
		return fmt.Errorf("incomplete source inventory")
	}
	// Pin all seven sites, including the wrapper's three separate consumers.
	want := map[string]string{
		"StoppedLine/pluginstop.unknown":    `"a plugin stopped it."`,
		"StoppedLine/pluginstop.failed":     `fmt.Sprintf("the plugin %s failed (%s), and its policy blocks the input.", s.Plugin, s.Reason)`,
		"StoppedLine/pluginstop.stopped":    `fmt.Sprintf("the plugin %s stopped it: %s", s.Plugin, s.Reason)`,
		"call/pluginstop.not_sent":          `"Not sent to the agent: " + StoppedLine(err)`,
		"retryCall/pluginstop.not_sent":     `"Not sent to the agent: " + StoppedLine(err)`,
		"followUp/pluginstop.not_sent":      `"Not sent to the agent: " + StoppedLine(err)`,
		"refuseStopped/command.new.refused": `"Nothing was started: " + StoppedLine(err)`,
	}
	for _, s := range inv.Sites {
		key := s.Function + "/" + s.ID
		path := "internal/chat/frontend.go"
		if s.Function == "call" || s.Function == "retryCall" {
			path = "internal/chat/conversations.go"
		}
		if want[key] != s.Expression || s.Expression == "" || s.Path != path || s.Consumer == "" {
			return fmt.Errorf("invalid source site %s", key)
		}
		delete(want, key)
		values := map[string]string{}
		args := make([]any, len(s.Params))
		for i, p := range s.Params {
			values[p], args[i] = "<"+p+">", "<"+p+">"
		}
		baseline, params, ok := pluginStopBaseline(s.ID, values)
		if s.ID == "command.new.refused" {
			var command []pluginStopRow
			pluginStopRead(t, "data/command.json", &command)
			for _, r := range command {
				if r.ID == s.ID {
					baseline = strings.ReplaceAll(r.EN, "{{.reason}}", values["reason"])
					params, ok = r.Params, true
				}
			}
		}
		if !ok || !slices.Equal(params, s.Params) || fmt.Sprintf(s.Format, args...) != baseline {
			return fmt.Errorf("source format/parameter mismatch for %s", key)
		}
		f, err := parser.ParseFile(token.NewFileSet(), "../../../"+s.Path, nil, 0)
		if err != nil {
			return err
		}
		found := 0
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == s.Function {
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if e, ok := n.(ast.Expr); ok && pluginStopCode(e) == s.Expression {
						found++
					}
					return true
				})
			}
		}
		if found != 1 {
			return fmt.Errorf("%s: source expression occurs %d times", key, found)
		}
	}
	return nil
}

func TestPluginStopDataSourceInventory(t *testing.T) {
	_, _, inv := pluginStopLoad(t)
	if err := pluginStopSource(t, inv); err != nil {
		t.Fatal(err)
	}
}

func TestPluginStopDataNegativeControls(t *testing.T) {
	for _, name := range []string{"missing Japanese", "English period", "English parentheses", "English parameter", "declared parameter", "Japanese parameter", "duplicate ID", "foreign family", "template action", "changed example"} {
		t.Run(name, func(t *testing.T) {
			rows, examples, _ := pluginStopLoad(t)
			switch name {
			case "missing Japanese":
				rows[0].JA = ""
			case "English period":
				rows[2].EN += "."
			case "English parentheses":
				rows[1].EN = strings.ReplaceAll(rows[1].EN, "({{.reason}})", "{{.reason}}")
			case "English parameter":
				rows[1].EN = strings.ReplaceAll(rows[1].EN, "{{.plugin}}", "{{.reason}}")
			case "declared parameter":
				rows[1].Params = []string{"reason"}
			case "Japanese parameter":
				rows[1].JA = strings.ReplaceAll(rows[1].JA, "{{.reason}}", "{{.other}}")
			case "duplicate ID":
				rows[1].ID = rows[0].ID
			case "foreign family":
				rows[0].ID = "command.unknown"
			case "template action":
				rows[1].JA += "{{if .plugin}}x{{end}}"
			case "changed example":
				examples[0].EN += "."
			}
			if err := pluginStopCompare(rows, examples); err == nil {
				t.Fatal("accepted broken catalog/example")
			}
		})
	}
	for _, name := range []string{"missing caller", "changed expression", "changed format", "changed parameter", "duplicate caller"} {
		t.Run(name, func(t *testing.T) {
			_, _, inv := pluginStopLoad(t)
			switch name {
			case "missing caller":
				inv.Sites = inv.Sites[:6]
			case "changed expression":
				inv.Sites[0].Expression = `"different"`
			case "changed format":
				inv.Sites[0].Format += "."
			case "changed parameter":
				inv.Sites[1].Params[0] = "other"
			case "duplicate caller":
				inv.Sites[4] = inv.Sites[3]
			}
			if err := pluginStopSource(t, inv); err == nil {
				t.Fatal("accepted broken source inventory")
			}
		})
	}
}
