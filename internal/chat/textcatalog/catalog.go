// Package textcatalog validates and renders surface-neutral chat messages.
package textcatalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"strings"
	"unicode/utf8"
)

type entry struct {
	ID     string   `json:"id"`
	EN     string   `json:"en"`
	JA     string   `json:"ja"`
	Params []string `json:"params"`
	Kind   string   `json:"kind"`
}

type message struct {
	params map[string]bool
	en, ja []part
}

// Catalog is immutable after Load. Its zero value is an empty catalog.
type Catalog struct {
	messages map[string]message
}

// Load reads family JSON arrays from *.json files at the root of fsys.
// It accepts an empty filesystem and never reads configuration or embeds data.
// Validation errors name the entry where available, without its text or values.
func Load(fsys fs.FS) (*Catalog, error) {
	if fsys == nil {
		return nil, fmt.Errorf("text catalog: missing filesystem")
	}
	files, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("text catalog: cannot list families")
	}
	c := &Catalog{messages: make(map[string]message)}
	for _, item := range files {
		if item.IsDir() || !strings.HasSuffix(item.Name(), ".json") {
			continue
		}
		file := item.Name()
		data, err := fs.ReadFile(fsys, file)
		if err != nil {
			return nil, fmt.Errorf("text catalog %q: cannot read family", file)
		}
		var rows []json.RawMessage
		if !utf8.Valid(data) || json.Unmarshal(data, &rows) != nil || rows == nil {
			return nil, fmt.Errorf("text catalog %q: expected a UTF-8 JSON array", file)
		}
		family := strings.TrimSuffix(file, ".json")
		for i, row := range rows {
			var e entry
			decoder := json.NewDecoder(bytes.NewReader(row))
			decoder.DisallowUnknownFields()
			if decoder.Decode(&e) != nil {
				// Extract only the ID; decoder errors can quote message contents.
				var identity struct {
					ID string `json:"id"`
				}
				_ = json.Unmarshal(row, &identity)
				return nil, fmt.Errorf("text catalog %q row %d (%q): invalid entry", file, i+1, identity.ID)
			}
			if !strings.HasPrefix(e.ID, family+".") || len(e.ID) == len(family)+1 {
				return nil, invalid(e.ID, "ID must start with its family and a nonempty suffix")
			}
			if _, exists := c.messages[e.ID]; exists {
				return nil, invalid(e.ID, "duplicate ID")
			}
			if e.Kind != "text" && e.Kind != "button" && e.Kind != "description" {
				return nil, invalid(e.ID, "invalid kind")
			}
			if e.EN == "" || e.JA == "" {
				return nil, invalid(e.ID, "en and ja must both be nonempty")
			}
			if e.Params == nil {
				return nil, invalid(e.ID, "params must be an array")
			}
			params := make(map[string]bool, len(e.Params))
			for _, name := range e.Params {
				if !fieldName(name) || params[name] {
					return nil, invalid(e.ID, "invalid or duplicate parameter name")
				}
				params[name] = true
			}
			en, err := compile(e.ID, e.EN, params)
			if err != nil {
				return nil, err
			}
			ja, err := compile(e.ID, e.JA, params)
			if err != nil {
				return nil, err
			}
			c.messages[e.ID] = message{params: params, en: en, ja: ja}
		}
	}
	return c, nil
}

func invalid(id, reason string) error {
	return fmt.Errorf("text catalog %q: %s", id, reason)
}

func fieldName(s string) bool {
	for i, r := range s {
		if r != '_' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (i == 0 || r < '0' || r > '9') {
			return false
		}
	}
	return s != ""
}

type part struct {
	literal string
	field   string
}

// Compile only the single-field subset of Go text-template syntax. Keeping
// literal and field segments also makes recursive evaluation impossible.
func compile(id, body string, params map[string]bool) ([]part, error) {
	var parts []part
	used := make(map[string]bool)
	for {
		literal, action, found := strings.Cut(body, "{{")
		parts = append(parts, part{literal: literal})
		if !found {
			break
		}
		field, rest, closed := strings.Cut(action, "}}")
		field = strings.Trim(field, " \t\r\n")
		if !closed || !strings.HasPrefix(field, ".") || !fieldName(strings.TrimPrefix(field, ".")) {
			return nil, invalid(id, "only single-field substitutions are allowed")
		}
		name := strings.TrimPrefix(field, ".")
		used[name] = true
		parts = append(parts, part{field: name})
		body = rest
	}
	if !maps.Equal(used, params) {
		return nil, invalid(id, "template fields must match declared params in both languages")
	}
	return parts, nil
}

// Render inserts exactly the declared string parameters once, without escaping
// or evaluating their contents. Language must be explicitly en or ja.
func (c *Catalog) Render(id, language string, params map[string]string) (string, error) {
	m, ok := c.messages[id]
	if !ok {
		return "", invalid(id, "unknown ID")
	}
	if language != "en" && language != "ja" {
		return "", invalid(id, "unsupported language")
	}
	if len(params) != len(m.params) {
		return "", invalid(id, "parameters must exactly match declared params")
	}
	for name := range m.params {
		if _, ok := params[name]; !ok {
			return "", invalid(id, "parameters must exactly match declared params")
		}
	}
	t := m.en
	if language == "ja" {
		t = m.ja
	}
	var out strings.Builder
	for _, part := range t {
		if part.field != "" {
			out.WriteString(params[part.field])
		} else {
			out.WriteString(part.literal)
		}
	}
	return out.String(), nil
}

// ResolveLanguage validates both settings, then prefers a nonempty recipient
// or scope override, the instance setting, and finally en. It performs no IO.
func ResolveLanguage(instance, override string) (string, error) {
	for i, value := range []string{instance, override} {
		if value != "" && value != "en" && value != "ja" {
			key := "instance"
			if i == 1 {
				key = "override"
			}
			return "", fmt.Errorf("text catalog: unsupported %s language", key)
		}
	}
	if override != "" {
		return override, nil
	}
	if instance != "" {
		return instance, nil
	}
	return "en", nil
}
