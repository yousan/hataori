package chat

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type attachmentReasonCase struct {
	ID string `json:"id"`
	EN string `json:"en"`
	JA string `json:"ja"`
}

// attachmentReasonExamples reads the catalog's IDs and its independent
// bilingual examples, keyed by ID.
func attachmentReasonExamples(t *testing.T) ([]string, map[string]attachmentReasonCase) {
	t.Helper()
	var entries []attachmentReasonCase
	var examples []attachmentReasonCase
	for path, out := range map[string]any{
		"textcatalog/data/attachmentreason.json":              &entries,
		"textcatalog/testdata/attachmentreason/examples.json": &examples,
	} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatal(err)
		}
	}
	var ids []string
	for _, e := range entries {
		ids = append(ids, e.ID)
	}
	byID := map[string]attachmentReasonCase{}
	for _, ex := range examples {
		byID[ex.ID] = ex
	}
	return ids, byID
}

// Every skip and refusal entry of the catalog is a code, and renders its
// exact example in each language, whatever the producer's words were.
func TestAttachmentReasonRendersEveryCode(t *testing.T) {
	ids, examples := attachmentReasonExamples(t)
	codes := 0
	for _, id := range ids {
		if !strings.HasPrefix(id, "attachmentreason.skip.") && !strings.HasPrefix(id, "attachmentreason.refused.") {
			continue
		}
		codes++
		if !attachmentReasonCodes[id] {
			t.Errorf("catalog entry %s is not a code", id)
		}
		ex, ok := examples[id]
		if !ok {
			t.Fatalf("%s: no example", id)
		}
		for _, legacy := range []string{"", ex.EN, "open /var/lib/x: permission denied"} {
			for language, want := range map[string]string{"": ex.EN, "en": ex.EN, "ja": ex.JA} {
				got, err := attachmentReasonText(id, language, legacy)
				if err != nil {
					t.Fatalf("%s/%q: %v", id, language, err)
				}
				if got != want {
					t.Errorf("%s/%q with %q: got %q, want %q", id, language, legacy, got, want)
				}
			}
		}
	}
	if codes == 0 || codes != len(attachmentReasonCodes) {
		t.Errorf("%d catalog codes, %d mapped", codes, len(attachmentReasonCodes))
	}
}

// A nonempty code this version does not know gives the generic reason in
// each language, and never shows the code or the producer's words.
func TestAttachmentReasonUnknownCode(t *testing.T) {
	_, examples := attachmentReasonExamples(t)
	generic, ok := examples[attachmentReasonGeneric]
	if !ok {
		t.Fatal("no example for the generic reason")
	}
	legacy := "dial tcp 10.0.0.1:443: backend-secret-detail"
	for _, code := range []string{
		"attachmentreason.skip.too_new",
		"attachmentreason.refused.other",
		"attachmentreason.unknown",
		"attachmentreason.skip.",
		"skip.confined",
		"confined",
		"ATTACHMENTREASON.SKIP.CONFINED",
		" attachmentreason.skip.confined",
		"{{.reason}}",
		"thread.reopen.refused",
	} {
		for language, want := range map[string]string{"": generic.EN, "en": generic.EN, "ja": generic.JA} {
			got, err := attachmentReasonText(code, language, legacy)
			if err != nil {
				t.Fatalf("%q/%q: %v", code, language, err)
			}
			if got != want {
				t.Errorf("%q/%q: got %q, want %q", code, language, got, want)
			}
			if strings.Contains(got, strings.TrimSpace(code)) || strings.Contains(got, "backend") {
				t.Errorf("%q/%q echoes its input: %q", code, language, got)
			}
		}
	}
}

// Without a code, the producer's words are kept byte for byte in every
// language, never translated or evaluated, even when they are a catalog
// entry's English or look like a template. With no words either, the
// generic reason is shown.
func TestAttachmentReasonMissingCode(t *testing.T) {
	_, examples := attachmentReasonExamples(t)
	for _, legacy := range []string{
		"attachments for confined sessions are not enabled",
		"too many files (limit 10)",
		"{{.reason}}",
		"{{printf \"%s\" .x}} {{template \"t\"}}",
		"日本語の理由",
		"\"quoted\"\n\t<&>",
		" ",
	} {
		for _, language := range []string{"", "en", "ja"} {
			got, err := attachmentReasonText("", language, legacy)
			if err != nil {
				t.Fatalf("%q/%q: %v", legacy, language, err)
			}
			if got != legacy {
				t.Errorf("%q/%q: got %q", legacy, language, got)
			}
		}
	}
	generic := examples[attachmentReasonGeneric]
	for language, want := range map[string]string{"": generic.EN, "en": generic.EN, "ja": generic.JA} {
		if got, err := attachmentReasonText("", language, ""); err != nil || got != want {
			t.Errorf("no code and no words in %q: got %q, %v; want %q", language, got, err, want)
		}
	}
}

// A language other than empty, en or ja fails the same way for a known, an
// unknown and a missing code, without echoing the language.
func TestAttachmentReasonInvalidLanguage(t *testing.T) {
	for _, language := range []string{"fr", "EN", "Ja", "ja-JP", " ja", "en ", "{{.x}}"} {
		for _, code := range []string{"attachmentreason.skip.confined", "attachmentreason.skip.too_new", ""} {
			got, err := attachmentReasonText(code, language, "legacy words")
			if err == nil || got != "" {
				t.Fatalf("%q/%q: got %q, %v; want an error", code, language, got, err)
			}
			if strings.Contains(err.Error(), language) || strings.Contains(err.Error(), "legacy") {
				t.Errorf("%q/%q: error echoes its input: %v", code, language, err)
			}
		}
	}
}

// The formatter only renders: its file imports nothing that reads files,
// fetches, records or publishes, and it is a plain function, so it holds
// no front end, store or event stream.
func TestAttachmentReasonOnlyRenders(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "attachment_reason.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	allowed := []string{"embed", "fmt", "io/fs", "sync", "github.com/yousan/hataori/internal/chat/textcatalog"}
	for _, imp := range f.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(allowed, path) {
			t.Errorf("attachment_reason.go imports %s", path)
		}
	}
	found := false
	for _, decl := range f.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "attachmentReasonText" {
			found = true
			if fn.Recv != nil {
				t.Error("attachmentReasonText must be a plain function")
			}
		}
	}
	if !found {
		t.Fatal("attachmentReasonText not found")
	}
}
