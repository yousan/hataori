package textcatalog

import (
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

func fixtureEntry() entry {
	return entry{
		ID: "example.notice", EN: "Thread {{.thread}} on {{.host}}.\n{{.thread}}",
		JA:     "{{.host}} のスレッド {{.thread}}。\n{{.thread}}",
		Params: []string{"thread", "host"}, Kind: "text",
	}
}

func familyFile(t *testing.T, entries ...entry) *fstest.MapFile {
	t.Helper()
	data, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	return &fstest.MapFile{Data: data}
}

func loadFixture(t *testing.T) *Catalog {
	t.Helper()
	c, err := Load(fstest.MapFS{"example.json": familyFile(t, fixtureEntry())})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestRenderPreservesTextAndNeverReevaluatesValues(t *testing.T) {
	c := loadFixture(t)
	params := map[string]string{"thread": "{{.host}}", "host": "日本 & <host>\n\"quoted\""}
	for _, tt := range []struct{ language, want string }{
		{"en", "Thread {{.host}} on 日本 & <host>\n\"quoted\".\n{{.host}}"},
		{"ja", "日本 & <host>\n\"quoted\" のスレッド {{.host}}。\n{{.host}}"},
	} {
		t.Run(tt.language, func(t *testing.T) {
			got, err := c.Render("example.notice", tt.language, params)
			if err != nil || got != tt.want {
				t.Fatalf("Render = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestLoadRejectsInvalidEntries(t *testing.T) {
	for _, tt := range []struct {
		name string
		edit func(*entry)
	}{
		{"missing English", func(e *entry) { e.EN = "" }},
		{"missing Japanese", func(e *entry) { e.JA = "" }},
		{"Japanese differs", func(e *entry) { e.JA = "{{.thread}}" }},
		{"English differs", func(e *entry) { e.EN = "{{.thread}}" }},
		{"undeclared field", func(e *entry) { e.JA += "{{.extra}}" }},
		{"unused declaration", func(e *entry) { e.Params = append(e.Params, "extra") }},
		{"duplicate declaration", func(e *entry) { e.Params = append(e.Params, "thread") }},
		{"missing params array", func(e *entry) { e.Params = nil }},
		{"invalid param name", func(e *entry) { e.Params[0] = "thread.value" }},
		{"invalid param initial", func(e *entry) { e.Params[0] = "1thread" }},
		{"empty param name", func(e *entry) { e.Params[0] = "" }},
		{"invalid kind", func(e *entry) { e.Kind = "arbitrary" }},
		{"missing ID", func(e *entry) { e.ID = "" }},
		{"empty ID suffix", func(e *entry) { e.ID = "example." }},
		{"wrong family", func(e *entry) { e.ID = "other.notice" }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := fixtureEntry()
			tt.edit(&e)
			c, err := Load(fstest.MapFS{"example.json": familyFile(t, e)})
			if err == nil || c != nil || !strings.Contains(err.Error(), e.ID) {
				t.Fatalf("Load = %v, %v; want refusal naming %q", c, err, e.ID)
			}
		})
	}
}

func TestLoadRequiresBothLanguagesForParameterlessEntries(t *testing.T) {
	for _, language := range []string{"en", "ja"} {
		e := entry{ID: "example.label", EN: "English", JA: "日本語", Params: []string{}, Kind: "button"}
		if language == "en" {
			e.EN = ""
		} else {
			e.JA = ""
		}
		_, err := Load(fstest.MapFS{"example.json": familyFile(t, e)})
		if err == nil || !strings.Contains(err.Error(), e.ID) {
			t.Fatalf("missing %s: got %v; want refusal naming ID", language, err)
		}
	}
}

func TestLoadRejectsTemplateEvaluation(t *testing.T) {
	for _, body := range []string{
		"{{", "{{.thread", "{{.}}", "{{.thread.value}}", "{{index . \"thread\"}}",
		"{{.thread | printf \"%s\"}}", "{{if .thread}}yes{{end}}",
		"{{range .thread}}{{.}}{{end}}", "{{with .thread}}{{.}}{{end}}",
		"{{$x := .thread}}{{$x}}", "{{template \"message\" .}}",
		"{{define \"message\"}}{{.thread}}{{end}}", "{{/* comment */}}",
		"{{printf \"private-template-marker\"}}", "{{(.thread)}}", "{{- .thread -}}",
		"{{\u00a0.thread}}",
	} {
		t.Run(body, func(t *testing.T) {
			for _, language := range []string{"en", "ja"} {
				e := fixtureEntry()
				if language == "en" {
					e.EN = body
				} else {
					e.JA = body
				}
				_, err := Load(fstest.MapFS{"example.json": familyFile(t, e)})
				if err == nil || !strings.Contains(err.Error(), e.ID) || strings.Contains(err.Error(), "private-template-marker") {
					t.Fatalf("Load error = %v; want redacted refusal naming ID", err)
				}
			}
		})
	}
}

func TestLoadFamiliesAndKinds(t *testing.T) {
	files := fstest.MapFS{}
	for _, kind := range []string{"text", "button", "description"} {
		e := entry{ID: kind + ".label", EN: " Keep \"quotes\".\n", JA: " 日本語。\n", Params: []string{}, Kind: kind}
		files[kind+".json"] = familyFile(t, e)
	}
	// The caller selects the data directory; unrelated files are ignored.
	files["README.md"] = &fstest.MapFile{Data: []byte("not JSON")}
	files["nested/ignored.json"] = &fstest.MapFile{Data: []byte("not JSON")}
	c, err := Load(files)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"text", "button", "description"} {
		got, err := c.Render(kind+".label", "en", nil)
		if err != nil || got != " Keep \"quotes\".\n" {
			t.Fatalf("Render %s = %q, %v", kind, got, err)
		}
	}
	e := fixtureEntry()
	e.EN = "{{ .thread }} {{.host}}"
	e.JA = "{{.host}} {{ .thread }}"
	c, err = Load(fstest.MapFS{"example.json": familyFile(t, e)})
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Render(e.ID, "en", map[string]string{"thread": "", "host": "host"})
	if err != nil || got != " host" {
		t.Fatalf("empty value/whitespace = %q, %v", got, err)
	}
}

func TestLoadRejectsDuplicateIDs(t *testing.T) {
	e := fixtureEntry()
	_, err := Load(fstest.MapFS{"example.json": familyFile(t, e, e)})
	if err == nil || !strings.Contains(err.Error(), e.ID) {
		t.Fatalf("Load error = %v; want duplicate ID refusal", err)
	}
}

type unreadableFS struct{}

func (unreadableFS) Open(string) (fs.File, error) {
	return nil, errors.New("private-filesystem-marker")
}

func TestLoadFilesystemAndJSONErrors(t *testing.T) {
	for _, data := range []string{
		"null", "{}", "[", "[null]", "[] []", string([]byte{0xff}),
		`[{"id":"example.notice","en":42,"ja":"private-template-marker","params":[],"kind":"text"}]`,
		`[{"id":"example.notice","en":"yes","ja":"はい","params":[],"kind":"text","extra":"private-template-marker"}]`,
	} {
		_, err := Load(fstest.MapFS{"example.json": {Data: []byte(data)}})
		if err == nil || strings.Contains(err.Error(), "private-template-marker") {
			t.Fatalf("Load error = %v; want redacted JSON refusal", err)
		}
		if strings.Contains(data, `"id":"example.notice"`) && !strings.Contains(err.Error(), "example.notice") {
			t.Fatalf("entry error omits ID: %v", err)
		}
	}
	if _, err := Load(nil); err == nil {
		t.Fatal("nil filesystem accepted")
	}
	if _, err := Load(unreadableFS{}); err == nil || strings.Contains(err.Error(), "private-filesystem-marker") {
		t.Fatalf("filesystem error = %v; want redacted refusal", err)
	}
	for _, files := range []fstest.MapFS{{}, {"empty.json": {Data: []byte("[]")}}} {
		if _, err := Load(files); err != nil {
			t.Fatalf("empty catalog: %v", err)
		}
	}
}

func TestRenderRejectsInvalidRequestsWithoutValues(t *testing.T) {
	c := loadFixture(t)
	for _, tt := range []struct {
		name, id, language string
		params             map[string]string
	}{
		{"unknown ID", "example.missing", "en", nil},
		{"unknown language", "example.notice", "private-language-marker", nil},
		{"empty language", "example.notice", "", nil},
		{"missing", "example.notice", "ja", map[string]string{"host": "private-value-marker"}},
		{"extra", "example.notice", "ja", map[string]string{"host": "private-value-marker", "thread": "1", "extra": "2"}},
		{"wrong name same count", "example.notice", "en", map[string]string{"host": "private-value-marker", "private-key-marker": "1"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := c.Render(tt.id, tt.language, tt.params)
			if got != "" || err == nil || !strings.Contains(err.Error(), tt.id) || strings.Contains(err.Error(), "private-") {
				t.Fatalf("Render = %q, %v; want redacted refusal naming ID", got, err)
			}
		})
	}
	var empty Catalog
	if _, err := empty.Render("example.notice", "en", nil); err == nil {
		t.Fatal("zero catalog accepted unknown ID")
	}
}

func TestResolveLanguage(t *testing.T) {
	for _, instance := range []string{"", "en", "ja"} {
		for _, override := range []string{"", "en", "ja"} {
			want := override
			if want == "" {
				want = instance
			}
			if want == "" {
				want = "en"
			}
			got, err := ResolveLanguage(instance, override)
			if err != nil || got != want {
				t.Fatalf("ResolveLanguage(%q, %q) = %q, %v; want %q", instance, override, got, err, want)
			}
		}
	}
	for _, tt := range []struct{ instance, override, key string }{
		{"private-language-marker", "ja", "instance"},
		{"ja", "private-language-marker", "override"},
		{"EN", "", "instance"}, {"", " ja ", "override"},
	} {
		got, err := ResolveLanguage(tt.instance, tt.override)
		if got != "" || err == nil || !strings.Contains(err.Error(), tt.key) || strings.Contains(err.Error(), "private-") {
			t.Fatalf("ResolveLanguage = %q, %v; want redacted refusal naming setting", got, err)
		}
	}
}
