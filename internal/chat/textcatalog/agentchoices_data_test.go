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
type agentChoicesCatalogEntry struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

// agentChoicesParams lists every entry of the family with its parameters.
var agentChoicesParams = map[string][]string{
	"agentchoices.header": {},
	"agentchoices.item":   {"agent"},
	"agentchoices.none":   {},
}

func agentChoicesRead(t *testing.T) []agentChoicesCatalogEntry {
	t.Helper()
	b, err := os.ReadFile("data/agentchoices.json")
	if err != nil {
		t.Fatal(err)
	}
	if !utf8.Valid(b) {
		t.Fatal("data/agentchoices.json is not UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	var entries []agentChoicesCatalogEntry
	if err := d.Decode(&entries); err != nil {
		t.Fatal(err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		t.Fatalf("data/agentchoices.json has trailing JSON: %v", err)
	}
	return entries
}

func agentChoicesFields(text string) ([]string, error) {
	t, err := template.New("agentchoices").Parse(text)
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

// agentChoicesValidate checks completeness: exactly the family's entries, each
// with text in both languages, its declared parameters, each used once.
func agentChoicesValidate(entries []agentChoicesCatalogEntry) error {
	seen := make(map[string]bool)
	for _, e := range entries {
		want, known := agentChoicesParams[e.ID]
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
			fields, err := agentChoicesFields(text)
			if err != nil {
				return fmt.Errorf("%s has invalid template fields: %v", e.ID, err)
			}
			if !reflect.DeepEqual(fields, want) {
				return fmt.Errorf("%s has template fields %v, want %v", e.ID, fields, want)
			}
		}
	}
	if len(seen) != len(agentChoicesParams) {
		return fmt.Errorf("the family has %d of its %d entries", len(seen), len(agentChoicesParams))
	}
	return nil
}

func TestAgentChoicesCatalogComplete(t *testing.T) {
	if err := agentChoicesValidate(agentChoicesRead(t)); err != nil {
		t.Fatal(err)
	}
	c, err := Load(os.DirFS("data"))
	if err != nil {
		t.Fatal(err)
	}
	for id, params := range agentChoicesParams {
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

func TestAgentChoicesCatalogRejectsIncompleteData(t *testing.T) {
	type change func([]agentChoicesCatalogEntry) []agentChoicesCatalogEntry
	cases := map[string]change{
		"missing_entry": func(e []agentChoicesCatalogEntry) []agentChoicesCatalogEntry { return e[1:] },
		"duplicate_id":  func(e []agentChoicesCatalogEntry) []agentChoicesCatalogEntry { return append(e, e[0]) },
		"unknown_id": func(e []agentChoicesCatalogEntry) []agentChoicesCatalogEntry {
			e[0].ID = "agentchoices.footer"
			return e
		},
		"mismatched_placeholder": func(e []agentChoicesCatalogEntry) []agentChoicesCatalogEntry {
			e[1].JA = strings.ReplaceAll(e[1].JA, "{{.agent}}", "{{.other}}")
			return e
		},
		"repeated_agent": func(e []agentChoicesCatalogEntry) []agentChoicesCatalogEntry {
			e[1].EN += " {{.agent}}"
			return e
		},
		"agent_in_header": func(e []agentChoicesCatalogEntry) []agentChoicesCatalogEntry {
			e[0].JA += "{{.agent}}"
			return e
		},
		"missing_parameter": func(e []agentChoicesCatalogEntry) []agentChoicesCatalogEntry {
			e[1].Params = e[1].Params[:0]
			return e
		},
		"template_function": func(e []agentChoicesCatalogEntry) []agentChoicesCatalogEntry {
			e[1].EN = strings.ReplaceAll(e[1].EN, "{{.agent}}", "{{printf \"%s\" .agent}}")
			return e
		},
		"button_kind": func(e []agentChoicesCatalogEntry) []agentChoicesCatalogEntry {
			e[0].Kind = "button"
			return e
		},
	}
	for i := range agentChoicesRead(t) {
		cases[fmt.Sprintf("missing_ja_%d", i)] = func(e []agentChoicesCatalogEntry) []agentChoicesCatalogEntry {
			e[i].JA = ""
			return e
		}
		cases[fmt.Sprintf("untranslated_%d", i)] = func(e []agentChoicesCatalogEntry) []agentChoicesCatalogEntry {
			e[i].JA = e[i].EN
			return e
		}
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if err := agentChoicesValidate(tc(agentChoicesRead(t))); err == nil {
				t.Fatal("invalid catalog was accepted")
			}
		})
	}
}
