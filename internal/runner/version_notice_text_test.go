package runner

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// The runner passes notice data; the chat side owns every translation.
func TestRunnerHasNoTranslations(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, name := range files {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range string(b) {
			if unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Han) {
				t.Fatalf("%s contains Japanese text (%q)", name, r)
			}
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, b, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			if path, _ := strconv.Unquote(imp.Path.Value); strings.HasSuffix(path, "/textcatalog") {
				t.Fatalf("%s imports the text catalog", name)
			}
		}
	}
}
