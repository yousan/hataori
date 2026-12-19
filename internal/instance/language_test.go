package instance_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/instance"
)

const languageConfig = `{
  "owner":"ada", "trigger":"!go", "idle":"30m",
  "people":[
    {"name":"ada","ids":["chat:a","other:a"]},
    {"name":"bea","ids":["chat:b"],"automation":true},
    {"name":"cy","ids":["chat:c"]}
  ],
  "scopes":[{"key":"room","client":"chat","enabled":true,"people":["bea"]}],
  "drivers":{"chat":{"locale":"ja"},"other":{}}
}`

func languageFixture(t *testing.T, instanceLanguage any, overrides map[int]any) []byte {
	t.Helper()
	var f map[string]any
	if err := json.Unmarshal([]byte(languageConfig), &f); err != nil {
		t.Fatal(err)
	}
	if instanceLanguage != nil {
		f["language"] = instanceLanguage
	}
	for i, value := range overrides {
		f["people"].([]any)[i].(map[string]any)["language"] = value
	}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestLanguageConfigSelectionIsolation(t *testing.T) {
	catalog, err := textcatalog.Load(fstest.MapFS{"fixture.json": &fstest.MapFile{Data: []byte(`[
  {"id":"fixture.private","en":"Private: {{.value}}","ja":"非公開: {{.value}}","params":["value"],"kind":"text"}
]`)}})
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	for _, tc := range []struct {
		name      string
		language  any
		overrides map[int]any
		want      []string // shared, owner, automation, nonmember, unknown
	}{
		{"missing", nil, nil, []string{"en", "en", "en", "en", "en"}},
		{"mixed", " ja ", map[int]any{0: " en ", 2: "ja"}, []string{"ja", "en", "ja", "ja", "ja"}},
		{"other-instance", "en", map[int]any{1: "ja"}, []string{"en", "en", "ja", "en", "en"}},
		{"empty", " ", map[int]any{0: "", 1: " "}, []string{"en", "en", "en", "en", "en"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := instance.ParseConfig(languageFixture(t, tc.language, tc.overrides))
			if err != nil {
				t.Fatal(err)
			}
			f := &chat.FrontEnd{Name: "chat", Language: cfg.Language, People: cfg.People, Log: logger}
			other := &chat.FrontEnd{Name: "other", Language: cfg.Language, People: cfg.People, Log: logger}
			// Repeat in reverse order to catch selection cached for another recipient.
			names := []string{"", "ada", "bea", "cy", "guest"}
			for pass := 0; pass < 2; pass++ {
				for j := range names {
					i := j
					if pass == 1 {
						i = len(names) - 1 - j
					}
					for _, front := range []*chat.FrontEnd{f, other} {
						got, err := front.MessageLanguage(names[i])
						if err != nil || got != tc.want[i] {
							t.Fatalf("%s/%q language = %q, %v; want %q", front.Name, names[i], got, err, tc.want[i])
						}
						private := "private-token-{{.secret}}"
						text, err := catalog.Render("fixture.private", got, map[string]string{"value": private})
						prefix := "Private: "
						if got == "ja" {
							prefix = "非公開: "
						}
						if err != nil || text != prefix+private {
							t.Fatalf("render = %q, %v", text, err)
						}
					}
				}
			}
			if cfg.People.Owner() != "ada" || !cfg.People.May("ada", "elsewhere") || !cfg.People.May("bea", "room") || cfg.People.May("bea", "elsewhere") || cfg.People.May("cy", "room") || cfg.People.May("guest", "room") {
				t.Fatal("language changed authorization")
			}
			if !cfg.People.Automation("bea") || cfg.People.Automation("ada") {
				t.Fatal("language changed automation annotation")
			}
			if name, ok := cfg.People.Resolve("other:a"); !ok || name != "ada" {
				t.Fatal("language changed identity resolution")
			}
		})
	}
	if logs.Len() != 0 {
		t.Fatalf("language selection logged content: %q", logs.String())
	}
	if got, err := (&chat.FrontEnd{}).MessageLanguage("ada"); err != nil || got != "en" {
		t.Fatalf("zero front end = %q, %v", got, err)
	}
}

func TestLanguageConfigInvalidEntryPrivacy(t *testing.T) {
	for _, value := range []any{"private-invalid-token", "JA", "en-US", true, 42, []any{"private-invalid-token"}, map[string]any{"private": "private-invalid-token"}, map[string]any{"private-invalid-token\n": nil}, []any{nil}} {
		for _, person := range []bool{false, true} {
			key := "language"
			data := languageFixture(t, value, nil)
			if person {
				key = "people[2].language"
				data = languageFixture(t, "ja", map[int]any{2: value})
			}
			_, err := instance.ParseConfig(data)
			if err == nil || !strings.Contains(err.Error(), `"`+key+`"`) {
				t.Fatalf("%s: expected exact key error, got %v", key, err)
			}
			if strings.Contains(err.Error(), "private-invalid-token") || strings.Contains(err.Error(), "private\"") || strings.Contains(err.Error(), "\n") {
				t.Fatalf("error disclosed input: %v", err)
			}
		}
	}
	for _, person := range []bool{false, true} {
		// encoding/json accepts case variants of these keys too. Invalid
		// structured values must still not disclose nested private keys.
		data := languageFixture(t, map[string]any{"private-invalid-token\n": nil}, nil)
		key := "language"
		if person {
			data = languageFixture(t, "ja", map[int]any{2: map[string]any{"private-invalid-token\n": nil}})
			key = "people[2].language"
		}
		data = bytes.ReplaceAll(bytes.ReplaceAll(data, []byte(`"people"`), []byte(`"People"`)), []byte(`"language"`), []byte(`"Language"`))
		_, err := instance.ParseConfig(data)
		if err == nil || !strings.Contains(err.Error(), `"`+key+`"`) || strings.Contains(err.Error(), "private-invalid-token") {
			t.Fatalf("case variant %s: %v", key, err)
		}
	}
	for _, person := range []bool{false, true} {
		data := languageFixture(t, "ja", map[int]any{2: nil})
		key := "people[2].language"
		if !person {
			data = []byte(strings.Replace(string(languageFixture(t, "ja", nil)), `"language":"ja"`, `"language":null`, 1))
			key = "language"
		}
		_, err := instance.ParseConfig(data)
		if err == nil || !strings.Contains(err.Error(), `"`+key+`"`) {
			t.Fatalf("null %s: %v", key, err)
		}
	}
}

func TestLanguageConfigOldFormAndUnrelatedSettings(t *testing.T) {
	old := `{"owner":"owner-id","trigger":"!go","idle":"30m","drivers":{"chat":{}},"scopes":[{"key":"room","client":"chat","posters":["poster-id"]}]}`
	a, err := instance.ParseConfig([]byte(old))
	if err != nil {
		t.Fatal(err)
	}
	b, err := instance.ParseConfig([]byte(strings.Replace(old, `"owner":`, `"language":"ja","owner":`, 1)))
	if err != nil {
		t.Fatal(err)
	}
	if !a.OldForm || !b.OldForm || a.Language != "en" || b.Language != "ja" {
		t.Fatal("old-form language defaults")
	}
	f := &chat.FrontEnd{Language: b.Language, People: b.People}
	for _, name := range []string{"", instance.OldOwner, "chat/poster-id", "guest"} {
		if got, err := f.MessageLanguage(name); err != nil || got != "ja" {
			t.Fatalf("old-form %q = %q, %v", name, got, err)
		}
	}
	a.Language = b.Language
	if !reflect.DeepEqual(a, b) {
		t.Fatal("language changed unrelated old-form configuration")
	}
}

const scopeLanguageConfig = `{
  "owner":"ada", "trigger":"!go", "idle":"30m",
  "people":[{"name":"ada","ids":["chat:a"]},{"name":"bea","ids":["chat:b"]}],
  "scopes":[
    {"key":"room","client":"chat","enabled":true,"people":["bea"]},
    {"key":"hall","client":"chat","enabled":true}
  ],
  "drivers":{"chat":{"locale":"ja"}}
}`

// scopeLanguageFixture sets the instance language, the language of each
// scope by index and the override of each person by index; nil leaves a key
// out.
func scopeLanguageFixture(t *testing.T, instanceLanguage any, scopes, persons map[int]any) []byte {
	t.Helper()
	var f map[string]any
	if err := json.Unmarshal([]byte(scopeLanguageConfig), &f); err != nil {
		t.Fatal(err)
	}
	if instanceLanguage != nil {
		f["language"] = instanceLanguage
	}
	for i, value := range scopes {
		f["scopes"].([]any)[i].(map[string]any)["language"] = value
	}
	for i, value := range persons {
		f["people"].([]any)[i].(map[string]any)["language"] = value
	}
	b, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// scopeFront is a front end with the config's scopes, as the daemon gives them.
func scopeFront(cfg *instance.Config) *chat.FrontEnd {
	scopes := map[string]chat.Scope{}
	for _, s := range cfg.Scopes {
		scopes[s.Key] = chat.Scope{Enabled: s.Enabled, Language: s.Language}
	}
	return &chat.FrontEnd{Name: "chat", Language: cfg.Language, People: cfg.People, Scopes: scopes}
}

func TestLanguageConfigScope(t *testing.T) {
	for _, tc := range []struct {
		name             string
		instance         any
		scopes, persons  map[int]any
		room, hall, none string // scope languages: set, not set, not configured
		ada, bea         string // private languages
	}{
		{"missing", nil, nil, nil, "en", "en", "en", "en", "en"},
		{"scope-only", nil, map[int]any{0: " ja "}, nil, "ja", "en", "en", "en", "en"},
		{"scope-over-instance", "ja", map[int]any{0: "en"}, nil, "en", "ja", "ja", "ja", "ja"},
		{"empty-scope-inherits", "ja", map[int]any{0: " ", 1: ""}, nil, "ja", "ja", "ja", "ja", "ja"},
		{"person-not-scope", "en", map[int]any{0: "ja", 1: "ja"}, map[int]any{1: "en"}, "ja", "ja", "en", "en", "en"},
		{"person-override", "en", map[int]any{0: "en"}, map[int]any{0: "ja"}, "en", "en", "en", "ja", "en"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := instance.ParseConfig(scopeLanguageFixture(t, tc.instance, tc.scopes, tc.persons))
			if err != nil {
				t.Fatal(err)
			}
			f := scopeFront(cfg)
			for scope, want := range map[string]string{"room": tc.room, "hall": tc.hall, "elsewhere": tc.none} {
				if got, err := f.ScopeLanguage(scope); err != nil || got != want {
					t.Errorf("scope %q language = %q, %v; want %q", scope, got, err, want)
				}
			}
			// Direct messages follow the person or the instance, never a scope.
			for person, want := range map[string]string{"ada": tc.ada, "bea": tc.bea} {
				if got, err := f.MessageLanguage(person); err != nil || got != want {
					t.Errorf("person %q language = %q, %v; want %q", person, got, err, want)
				}
			}
			if !cfg.People.May("bea", "room") || cfg.People.May("bea", "hall") {
				t.Fatal("scope language changed authorization")
			}
		})
	}
	if got, err := (&chat.FrontEnd{}).ScopeLanguage("room"); err != nil || got != "en" {
		t.Fatalf("zero front end = %q, %v", got, err)
	}
}

func TestLanguageConfigScopeInvalid(t *testing.T) {
	for _, value := range []any{"private-invalid-token", "JA", "en-US", true, 42, []any{"private-invalid-token"}, map[string]any{"private": "private-invalid-token"}, map[string]any{"private-invalid-token\n": nil}, []any{nil}} {
		_, err := instance.ParseConfig(scopeLanguageFixture(t, "ja", map[int]any{0: "en", 1: value}, nil))
		if err == nil || !strings.Contains(err.Error(), `"scopes[1].language"`) {
			t.Fatalf("%v: expected exact key error, got %v", value, err)
		}
		if strings.Contains(err.Error(), "private-invalid-token") || strings.Contains(err.Error(), "private\"") || strings.Contains(err.Error(), "\n") {
			t.Fatalf("error disclosed input: %v", err)
		}
	}
	// encoding/json accepts case variants of these keys too.
	data := scopeLanguageFixture(t, "ja", map[int]any{1: map[string]any{"private-invalid-token\n": nil}}, nil)
	data = bytes.ReplaceAll(bytes.ReplaceAll(data, []byte(`"scopes"`), []byte(`"Scopes"`)), []byte(`"language"`), []byte(`"Language"`))
	if _, err := instance.ParseConfig(data); err == nil || !strings.Contains(err.Error(), `"scopes[1].language"`) || strings.Contains(err.Error(), "private-invalid-token") {
		t.Fatalf("case variant: %v", err)
	}
	if _, err := instance.ParseConfig(scopeLanguageFixture(t, "ja", map[int]any{1: nil}, nil)); err == nil || !strings.Contains(err.Error(), `"scopes[1].language"`) {
		t.Fatalf("null: %v", err)
	}
}
