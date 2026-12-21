package chat

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/surface"
)

type descriptionEntry struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

func descriptionEntries(t *testing.T) []descriptionEntry {
	t.Helper()
	data, err := os.ReadFile("textcatalog/data/command.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []descriptionEntry
	if err := json.Unmarshal(data, &rows); err != nil {
		t.Fatal(err)
	}
	return rows
}

func descriptionCatalog(t *testing.T, rows []descriptionEntry) *textcatalog.Catalog {
	t.Helper()
	data, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := textcatalog.Load(fstest.MapFS{"command.json": &fstest.MapFile{Data: data}})
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func copyDescriptionSpecs(specs []surface.CommandSpec) []surface.CommandSpec {
	out := slices.Clone(specs)
	for i := range out {
		out[i].Args = slices.Clone(specs[i].Args)
	}
	return out
}

func TestCommandDescriptionsCatalogAndEnglishParity(t *testing.T) {
	rows := descriptionEntries(t)
	catalog := descriptionCatalog(t, rows)
	specs := (&FrontEnd{}).Commands()
	before := copyDescriptionSpecs(specs)
	for _, language := range []string{"en", "ja"} {
		t.Run(language, func(t *testing.T) {
			got, err := prepareCommandDescriptions(catalog, specs, language)
			if err != nil {
				t.Fatal(err)
			}
			if language == "en" && !reflect.DeepEqual(got, before) {
				t.Fatalf("English projection changed registered specs: %#v", got)
			}
			byID := map[string]string{}
			for _, spec := range got {
				id := "command.description." + spec.Name
				byID[id] = spec.Description
				for _, arg := range spec.Args {
					byID[id+"."+arg.Name] = arg.Description
				}
			}
			count := 0
			for _, row := range rows {
				if !strings.HasPrefix(row.ID, "command.description.") {
					continue
				}
				count++
				want := row.EN
				if language == "ja" {
					want = row.JA
				}
				want = strings.ReplaceAll(want, "{{.efforts}}", strings.Join(Efforts, ", "))
				if text, ok := byID[row.ID]; !ok || text != want {
					t.Errorf("%s: got %q, want %q", row.ID, text, want)
				}
			}
			if len(byID) != count || count != 29 {
				t.Fatalf("description coverage: projected %d, catalog %d", len(byID), count)
			}
			// Normalize descriptions to compare all remaining fields, including
			// option ordering, required flags and command privacy.
			for i := range got {
				got[i].Description = before[i].Description
				for j := range got[i].Args {
					got[i].Args[j].Description = before[i].Args[j].Description
				}
			}
			if !reflect.DeepEqual(got, before) || !reflect.DeepEqual(specs, before) {
				t.Fatal("projection changed command structure or input specs")
			}
			got[0].Name = "changed"
			got[0].Args[0].Name = "changed"
			if !reflect.DeepEqual(specs, before) {
				t.Fatal("projection aliases input specs")
			}
		})
	}
}

func TestCommandDescriptionsExplicitNamesAndOrder(t *testing.T) {
	catalog := descriptionCatalog(t, descriptionEntries(t))
	// Caller-supplied subsets, ordering and flags are preserved, rather than
	// replacing them with the front end's current command definitions.
	specs := []surface.CommandSpec{
		{Name: "dashboard", Args: []surface.ArgSpec{{Name: "route", Required: true}, {Name: "action"}}},
		{Name: "new", Private: true, Args: []surface.ArgSpec{{Name: "effort", Required: true}, {Name: "prompt"}}},
		{Name: "agent", Args: []surface.ArgSpec{}},
	}
	before := copyDescriptionSpecs(specs)
	got, err := prepareCommandDescriptions(catalog, specs, "ja")
	if err != nil {
		t.Fatal(err)
	}
	for i := range got {
		got[i].Description = ""
		for j := range got[i].Args {
			got[i].Args[j].Description = ""
		}
	}
	if !reflect.DeepEqual(got, before) || !reflect.DeepEqual(specs, before) {
		t.Fatal("explicit spec structure or input changed")
	}
}

func TestCommandDescriptionsRefuseUnknownNamesAndLanguages(t *testing.T) {
	rows := descriptionEntries(t)
	// Even catalog entries added ahead of implementation do not create support.
	for _, id := range []string{"command.description.supervisor", "command.description.agent.machine", "command.description.new.agent"} {
		rows = append(rows, descriptionEntry{ID: id, EN: "Future", JA: "将来", Params: []string{}, Kind: "description"})
	}
	catalog := descriptionCatalog(t, rows)
	for _, spec := range []surface.CommandSpec{
		{Name: ""}, {Name: "supervisor"}, {Name: "New"}, {Name: "/agent"},
		{Name: "agent", Args: []surface.ArgSpec{{Name: "machine"}}},
		{Name: "new", Args: []surface.ArgSpec{{Name: "agent"}}},
		{Name: "new", Args: []surface.ArgSpec{{Name: ""}}},
		{Name: "dashboard", Args: []surface.ArgSpec{{Name: "number"}}},
	} {
		specs := append([]surface.CommandSpec{{Name: "stop"}}, spec)
		before := copyDescriptionSpecs(specs)
		got, err := prepareCommandDescriptions(catalog, specs, "en")
		if err == nil || got != nil || !reflect.DeepEqual(specs, before) {
			t.Errorf("unknown spec %#v: got %#v, err %v", spec, got, err)
		}
	}
	for _, language := range []string{"", "fr", "ja-JP", "EN", " en"} {
		for _, specs := range [][]surface.CommandSpec{nil, {{Name: "stop"}}} {
			if got, err := prepareCommandDescriptions(catalog, specs, language); err == nil || got != nil {
				t.Errorf("language %q: got %#v, err %v", language, got, err)
			}
		}
	}
	if got, err := prepareCommandDescriptions(nil, nil, "en"); err == nil || got != nil {
		t.Fatalf("nil catalog: got %#v, err %v", got, err)
	}
}

func TestCommandDescriptionsMissingCatalogEntries(t *testing.T) {
	rows := descriptionEntries(t)
	for i, row := range rows {
		if !strings.HasPrefix(row.ID, "command.description.") {
			continue
		}
		t.Run(row.ID, func(t *testing.T) {
			missing := append(slices.Clone(rows[:i]), rows[i+1:]...)
			catalog := descriptionCatalog(t, missing)
			for _, language := range []string{"en", "ja"} {
				specs := (&FrontEnd{}).Commands()
				before := copyDescriptionSpecs(specs)
				got, err := prepareCommandDescriptions(catalog, specs, language)
				if err == nil || got != nil || !strings.Contains(err.Error(), row.ID) || !reflect.DeepEqual(specs, before) {
					t.Fatalf("%s missing %s: got %#v, err %v", language, row.ID, got, err)
				}
			}
		})
	}
}

func TestCommandDescriptionsUnicodeLength(t *testing.T) {
	for _, id := range []string{"command.description.agent", "command.description.new.effort"} {
		for _, language := range []string{"en", "ja"} {
			for _, n := range []int{1, 100, 101} {
				rows := descriptionEntries(t)
				want := strings.Repeat("界", n)
				for i := range rows {
					if rows[i].ID != id {
						continue
					}
					text := want
					if strings.HasSuffix(id, ".effort") {
						// The limit applies after parameter substitution.
						efforts := strings.Join(Efforts, ", ")
						want = strings.Repeat("界", max(0, n-utf8.RuneCountInString(efforts))) + efforts
						text = strings.Repeat("界", max(0, n-utf8.RuneCountInString(efforts))) + "{{.efforts}}"
					}
					if language == "en" {
						rows[i].EN = text
					} else {
						rows[i].JA = text
					}
				}
				catalog := descriptionCatalog(t, rows)
				specs := (&FrontEnd{}).Commands()
				before := copyDescriptionSpecs(specs)
				got, err := prepareCommandDescriptions(catalog, specs, language)
				if utf8.RuneCountInString(want) > 100 {
					if err == nil || got != nil || !strings.Contains(err.Error(), id) {
						t.Fatalf("%s %s length %d: got %#v, err %v", language, id, n, got, err)
					}
				} else if err != nil || got == nil {
					t.Fatalf("%s %s length %d: %v", language, id, n, err)
				}
				if !reflect.DeepEqual(specs, before) {
					t.Fatal("length validation changed input")
				}
			}
		}
	}
	// A nonempty, valid template can render to empty or invalid UTF-8 text.
	// Catalog loading alone cannot validate substituted parameter values.
	catalog := descriptionCatalog(t, []descriptionEntry{{ID: "command.description.new.effort", EN: "{{.efforts}}", JA: "{{.efforts}}", Params: []string{"efforts"}, Kind: "description"}})
	for _, language := range []string{"en", "ja"} {
		for _, value := range []string{"", string([]byte{0xff})} {
			if got, err := renderCommandDescription(catalog, "command.description.new.effort", language, map[string]string{"efforts": value}); err == nil || got != "" {
				t.Fatalf("invalid description parameter %q: got %q, err %v", value, got, err)
			}
		}
	}
}
