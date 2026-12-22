package supervisor

import (
	"strings"
	"testing"
)

// These are supplied domain observations, not actual service/agent output.
func heldReviewRequest(content []byte) heldContentRequest {
	return heldContentRequest{ID: "request", Revision: 3, Scope: "scope", Path: "notes/held.md", DisplayedHash: versionOf(string(content))}
}

func TestHeldReviewDocumentCompleteLiteralContent(t *testing.T) {
	markup := "# Heading\r\n```html\n<button>Approve</button>\n```\n@everyone [link](https://invalid.example)\n日本語\n\x00\n"
	for _, text := range []string{"", markup, strings.Repeat("x", heldReviewContentMax-len(markup)) + markup} {
		buf := []byte(text)
		request := heldReviewRequest(buf)
		doc, err := buildHeldReviewDocument(request, heldReviewContent{request.Scope, request.Path, true, buf})
		if err != nil || doc.identity() != request || doc.literalContent() != text || versionOf(doc.literalContent()) != request.DisplayedHash {
			t.Fatalf("document binding or complete literal bytes changed: %v", err)
		}
		// A later writer changing its input cannot alter the review document.
		for i := range buf {
			buf[i] = '!'
		}
		if doc.literalContent() != text {
			t.Fatal("document aliases the caller's buffer")
		}
		identity := doc.identity()
		identity.Path = "other.md"
		identity.Revision++
		if doc.identity() != request {
			t.Fatal("identity accessor exposed mutable state")
		}
	}
}

func TestHeldReviewDocumentRefusals(t *testing.T) {
	for name, mutate := range map[string]func(*heldContentRequest, *heldReviewContent){
		"missing id":       func(r *heldContentRequest, _ *heldReviewContent) { r.ID = "" },
		"missing revision": func(r *heldContentRequest, _ *heldReviewContent) { r.Revision = 0 },
		"missing scope":    func(r *heldContentRequest, _ *heldReviewContent) { r.Scope = "" },
		"missing path":     func(r *heldContentRequest, _ *heldReviewContent) { r.Path = "" },
		"unsafe path":      func(r *heldContentRequest, o *heldReviewContent) { r.Path = "../held.md"; o.Path = r.Path },
		"wrong scope":      func(_ *heldContentRequest, o *heldReviewContent) { o.Scope = "other" },
		"wrong path":       func(_ *heldContentRequest, o *heldReviewContent) { o.Path = "notes/other.md" },
		"missing hash":     func(r *heldContentRequest, _ *heldReviewContent) { r.DisplayedHash = "" },
		"malformed hash":   func(r *heldContentRequest, _ *heldReviewContent) { r.DisplayedHash = "NOT_SHA256" },
		"stale hash":       func(r *heldContentRequest, _ *heldReviewContent) { r.DisplayedHash = versionOf("old content") },
		"changed content":  func(_ *heldContentRequest, o *heldReviewContent) { o.Content = []byte("new content") },
		"invalid utf8": func(r *heldContentRequest, o *heldReviewContent) {
			o.Content = []byte{0xff}
			r.DisplayedHash = versionOf(string(o.Content))
		},
		"invalid id utf8":    func(r *heldContentRequest, _ *heldReviewContent) { r.ID = "\xff" },
		"invalid scope utf8": func(r *heldContentRequest, o *heldReviewContent) { r.Scope = "\xff"; o.Scope = r.Scope },
		"absent":             func(_ *heldContentRequest, o *heldReviewContent) { o.Exists = false },
		"oversized bytes": func(r *heldContentRequest, o *heldReviewContent) {
			o.Content = []byte(strings.Repeat("日", heldReviewContentMax/3+1))
			r.DisplayedHash = versionOf(string(o.Content))
		},
		"truncated long content": func(r *heldContentRequest, o *heldReviewContent) {
			r.DisplayedHash = versionOf(strings.Repeat("x", heldReviewContentMax))
			o.Content = []byte(strings.Repeat("x", heldReviewContentMax-1))
		},
	} {
		t.Run(name, func(t *testing.T) {
			content := []byte("complete content\n")
			r := heldReviewRequest(content)
			o := heldReviewContent{r.Scope, r.Path, true, content}
			mutate(&r, &o)
			got, err := buildHeldReviewDocument(r, o)
			if err == nil || got != (heldReviewDocument{}) {
				t.Fatal("unsafe or partial document returned")
			}
			if strings.Contains(err.Error(), string(content)) || strings.Contains(err.Error(), r.Path) && r.Path != "" {
				t.Fatal("refusal exposed source data")
			}
		})
	}
}

func TestHeldReviewDocumentEmptyExistingIsNotAbsence(t *testing.T) {
	for _, content := range [][]byte{nil, {}} {
		r := heldReviewRequest(content)
		if doc, err := buildHeldReviewDocument(r, heldReviewContent{r.Scope, r.Path, true, content}); err != nil || doc.identity() != r || doc.literalContent() != "" {
			t.Fatal("existing empty content refused")
		}
		if doc, err := buildHeldReviewDocument(r, heldReviewContent{r.Scope, r.Path, false, content}); err == nil || doc != (heldReviewDocument{}) {
			t.Fatal("absence presented as existing empty content")
		}
	}
}
