package textcatalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"text/template"
	"text/template/parse"
	"unicode/utf8"
)

// These tests depend only on this family's data and the standard library.
type agentSwitchCatalogEntry struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

// agentSwitchParams lists every entry of the family with its parameters.
var agentSwitchParams = map[string][]string{
	"agentswitch.switched":              {"agent"},
	"agentswitch.moved":                 {"agent"},
	"agentswitch.pending":               {"agent"},
	"agentswitch.not_applied":           {"agent", "reason"},
	"agentswitch.reason_not_configured": {},
	"agentswitch.reason_unavailable":    {},
	"agentswitch.reason_not_allowed":    {},
	"agentswitch.reason_unknown":        {},
}

func agentSwitchRead(t *testing.T) []agentSwitchCatalogEntry {
	t.Helper()
	b, err := os.ReadFile("data/agentswitch.json")
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(b) {
		t.Fatal("data/agentswitch.json is not UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var entries []agentSwitchCatalogEntry
	if err := d.Decode(&entries); err != nil {
		t.Fatal(err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		t.Fatalf("data/agentswitch.json has trailing JSON: %v", err)
	}
	return entries
}

func agentSwitchFields(text string) ([]string, error) {
	t, err := template.New("agentswitch").Parse(text)
	if err != nil {
		return nil, err
	}
	if len(t.Templates()) != 1 {
		return nil, fmt.Errorf("template definitions are not allowed")
	}
	names := []string{}
	for _, node := range t.Tree.Root.Nodes {
		switch n := node.(type) {
		case *parse.TextNode:
		case *parse.ActionNode:
			p := n.Pipe
			if len(p.Decl) != 0 || len(p.Cmds) != 1 || len(p.Cmds[0].Args) != 1 {
				return nil, fmt.Errorf("only plain field substitution is allowed")
			}
			f, ok := p.Cmds[0].Args[0].(*parse.FieldNode)
			if !ok || len(f.Ident) != 1 {
				return nil, fmt.Errorf("only one-level fields are allowed")
			}
			names = append(names, f.Ident[0])
		default:
			return nil, fmt.Errorf("unexpected template node %T", node)
		}
	}
	slices.Sort(names)
	return names, nil
}

// agentSwitchValidate checks completeness: exactly the family's entries, each
// with text in both languages, its declared parameters, each used once.
func agentSwitchValidate(entries []agentSwitchCatalogEntry) error {
	seen := make(map[string]bool)
	for _, e := range entries {
		want, known := agentSwitchParams[e.ID]
		if !known || seen[e.ID] {
			return fmt.Errorf("unknown or duplicate ID %q", e.ID)
		}
		seen[e.ID] = true
		if e.Kind != "text" || strings.TrimSpace(e.EN) == "" || strings.TrimSpace(e.JA) == "" {
			return fmt.Errorf("%s requires text in both languages", e.ID)
		}
		if e.EN == e.JA {
			return fmt.Errorf("%s has the same English and Japanese text", e.ID)
		}
		if e.Params == nil || !reflect.DeepEqual(e.Params, want) {
			return fmt.Errorf("%s has parameters %v, want %v", e.ID, e.Params, want)
		}
		for _, text := range []string{e.EN, e.JA} {
			fields, err := agentSwitchFields(text)
			if err != nil {
				return fmt.Errorf("%s has invalid template fields: %v", e.ID, err)
			}
			if !reflect.DeepEqual(fields, want) {
				return fmt.Errorf("%s has template fields %v, want %v", e.ID, fields, want)
			}
		}
	}
	if len(seen) != len(agentSwitchParams) {
		return fmt.Errorf("the family has %d of its %d entries", len(seen), len(agentSwitchParams))
	}
	return nil
}

func TestAgentSwitchCatalogComplete(t *testing.T) {
	if err := agentSwitchValidate(agentSwitchRead(t)); err != nil {
		t.Fatal(err)
	}
	c, err := Load(os.DirFS("data"))
	if err != nil {
		t.Fatal(err)
	}
	for id, params := range agentSwitchParams {
		values := map[string]string{}
		for _, p := range params {
			values[p] = "{{." + p + "}}"
		}
		for _, language := range []string{"en", "ja"} {
			if _, err := c.Render(id, language, values); err != nil {
				t.Errorf("Render %s %s: %v", id, language, err)
			}
		}
	}
}

func TestAgentSwitchCatalogRejectsIncompleteData(t *testing.T) {
	type change func([]agentSwitchCatalogEntry) []agentSwitchCatalogEntry
	cases := map[string]change{
		"missing_entry": func(e []agentSwitchCatalogEntry) []agentSwitchCatalogEntry { return e[1:] },
		"duplicate_id":  func(e []agentSwitchCatalogEntry) []agentSwitchCatalogEntry { return append(e, e[0]) },
		"unknown_id": func(e []agentSwitchCatalogEntry) []agentSwitchCatalogEntry {
			e[0].ID = "agentswitch.moved_back"
			return e
		},
		"mismatched_placeholder": func(e []agentSwitchCatalogEntry) []agentSwitchCatalogEntry {
			e[2].JA = strings.ReplaceAll(e[2].JA, "{{.reason}}", "{{.other}}")
			return e
		},
		"repeated_agent": func(e []agentSwitchCatalogEntry) []agentSwitchCatalogEntry {
			e[0].EN += " {{.agent}}"
			return e
		},
		"missing_parameter": func(e []agentSwitchCatalogEntry) []agentSwitchCatalogEntry {
			e[2].Params = e[2].Params[:1]
			return e
		},
		"template_function": func(e []agentSwitchCatalogEntry) []agentSwitchCatalogEntry {
			e[0].EN = strings.ReplaceAll(e[0].EN, "{{.agent}}", "{{printf \"%s\" .agent}}")
			return e
		},
		"button_kind": func(e []agentSwitchCatalogEntry) []agentSwitchCatalogEntry {
			e[0].Kind = "button"
			return e
		},
	}
	for i := range agentSwitchRead(t) {
		cases[fmt.Sprintf("missing_ja_%d", i)] = func(e []agentSwitchCatalogEntry) []agentSwitchCatalogEntry {
			e[i].JA = ""
			return e
		}
		cases[fmt.Sprintf("untranslated_%d", i)] = func(e []agentSwitchCatalogEntry) []agentSwitchCatalogEntry {
			e[i].JA = e[i].EN
			return e
		}
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if err := agentSwitchValidate(tc(agentSwitchRead(t))); err == nil {
				t.Fatal("invalid catalog was accepted")
			}
		})
	}
}
