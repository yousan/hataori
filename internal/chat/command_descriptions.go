package chat

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/surface"
)

// prepareCommandDescriptions returns an independent projection of specs with
// catalog descriptions in the explicitly requested language (en or ja). It
// preserves every other field and never registers commands or changes specs.
// A failure returns no projection, including when only a later option fails.
func prepareCommandDescriptions(catalog *textcatalog.Catalog, specs []surface.CommandSpec, language string) ([]surface.CommandSpec, error) {
	if language != "en" && language != "ja" {
		return nil, fmt.Errorf("command descriptions: unsupported language %q", language)
	}
	if catalog == nil {
		return nil, fmt.Errorf("command descriptions: missing catalog")
	}
	// Explicitly bound support to the catalogued names. A future catalog entry
	// alone must not invent support for other commands or options.
	options := map[string][]string{
		"new":       {"repository", "prompt", "machine", "model", "effort"},
		"stop":      {},
		"status":    {},
		"dashboard": {"action", "reference", "version", "listen", "scope", "route"},
		"attach":    {"number"},
		"agent":     {"agent", "model", "effort"},
		"model":     {"target", "action", "scope", "model", "effort", "field", "version"},
	}
	if specs == nil {
		return nil, nil
	}
	out := make([]surface.CommandSpec, len(specs))
	for i, spec := range specs {
		args, ok := options[spec.Name]
		if !ok {
			return nil, fmt.Errorf("command descriptions: unknown command %q", spec.Name)
		}
		out[i] = spec
		out[i].Args = slices.Clone(spec.Args)
		id := "command.description." + spec.Name
		text, err := renderCommandDescription(catalog, id, language, nil)
		if err != nil {
			return nil, err
		}
		out[i].Description = text
		for j, arg := range spec.Args {
			if !slices.Contains(args, arg.Name) {
				return nil, fmt.Errorf("command descriptions: unknown option %q for command %q", arg.Name, spec.Name)
			}
			var params map[string]string
			if (spec.Name == "new" || spec.Name == "agent") && arg.Name == "effort" {
				params = map[string]string{"efforts": strings.Join(Efforts, ", ")}
			}
			text, err := renderCommandDescription(catalog, id+"."+arg.Name, language, params)
			if err != nil {
				return nil, err
			}
			out[i].Args[j].Description = text
		}
	}
	return out, nil
}

func renderCommandDescription(catalog *textcatalog.Catalog, id, language string, params map[string]string) (string, error) {
	text, err := catalog.Render(id, language, params)
	if err != nil {
		return "", err
	}
	if n := utf8.RuneCountInString(text); !utf8.ValidString(text) || n < 1 || n > 100 {
		return "", fmt.Errorf("command descriptions %q: description must contain 1–100 Unicode characters", id)
	}
	return text, nil
}
