package textcatalog

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// agentExecuteParams lists every entry of the agentexecute family with its
// parameters, sorted.
var agentExecuteParams = map[string][]string{
	"agentexecute.invalid":        {},
	"agentexecute.busy":           {"thread"},
	"agentexecute.unknown_agent":  {"agent", "thread"},
	"agentexecute.unknown_effort": {"effort", "efforts"},
	"agentexecute.refused":        {"agent", "thread"},
	"agentexecute.error":          {},
	"agentexecute.not_started":    {"agent", "thread"},
}

// The family has exactly its entries, as text in both languages, each
// rendering with exactly its parameters, inserted literally.
func TestAgentExecuteCatalogComplete(t *testing.T) {
	b, err := os.ReadFile("data/agentexecute.json")
	if err != nil {
		t.Fatal(err)
	}
	var entries []entry
	if err := json.Unmarshal(b, &entries); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, e := range entries {
		want, known := agentExecuteParams[e.ID]
		if !known || seen[e.ID] {
			t.Fatalf("unknown or duplicate ID %q", e.ID)
		}
		seen[e.ID] = true
		params := slices.Clone(e.Params)
		slices.Sort(params)
		if e.Kind != "text" || e.EN == e.JA || !reflect.DeepEqual(params, want) {
			t.Errorf("%s: kind %q, params %v (want %v), en and ja differ %v", e.ID, e.Kind, e.Params, want, e.EN != e.JA)
		}
	}
	if len(seen) != len(agentExecuteParams) {
		t.Fatalf("the family has %d of its %d entries", len(seen), len(agentExecuteParams))
	}
	c, err := Load(fstest.MapFS{"agentexecute.json": {Data: b}})
	if err != nil {
		t.Fatal(err)
	}
	for id, params := range agentExecuteParams {
		values := map[string]string{}
		for _, p := range params {
			values[p] = "{{." + p + "}}"
		}
		for _, language := range []string{"en", "ja"} {
			text, err := c.Render(id, language, values)
			if err != nil {
				t.Errorf("Render %s %s: %v", id, language, err)
				continue
			}
			for _, p := range params {
				if !strings.Contains(text, "{{."+p+"}}") {
					t.Errorf("%s %s: %q does not show %s literally", id, language, text, p)
				}
			}
		}
	}
}
