package supervisor

import (
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// These are supplied domain values, not actual service or agent output.

// heldReviewTestDoc builds a document through the merged builder, so every
// composer input is a document that construction actually accepts.
func heldReviewTestDoc(t *testing.T, path, content string) heldReviewDocument {
	t.Helper()
	request := heldContentRequest{ID: "request-7", Revision: 4, Scope: "scope", Path: path, DisplayedHash: versionOf(content)}
	doc, err := buildHeldReviewDocument(request, heldReviewContent{request.Scope, request.Path, true, []byte(content)})
	if err != nil {
		t.Fatalf("test document refused: %v", err)
	}
	return doc
}

// heldReviewRecorder records every renderer argument exactly and marks its
// output, so a test sees what was passed and where it landed.
type heldReviewRecorder struct{ calls []string }

func (r *heldReviewRecorder) render(s string) (string, error) {
	r.calls = append(r.calls, s)
	return "[literal]\n" + s + "\n[end literal]", nil
}

func TestHeldReviewTextCompleteLiteral(t *testing.T) {
	markup := "# Heading\n```html\n<button>Approve</button>\n```\n~~~\n@everyone <@123> [link](https://invalid.example)\n\t日本語 👩‍💻\n"
	// Synthetic markers at the start, middle and end of content at the limit
	// show that no part of it is cut or replaced by an ellipsis.
	long := func() string {
		start, middle, end := "<<START-MARKER>>\n", "\n<<MIDDLE-MARKER>>\n", "\n<<END-MARKER>>"
		fill := heldReviewContentMax - len(start) - len(middle) - len(end)
		return start + strings.Repeat("x", fill/2) + middle + strings.Repeat("y", fill-fill/2) + end
	}()
	if len(long) != heldReviewContentMax {
		t.Fatalf("long content is %d bytes, want %d", len(long), heldReviewContentMax)
	}
	for name, content := range map[string]string{"empty": "", "markup": markup, "at limit": long} {
		t.Run(name, func(t *testing.T) {
			doc := heldReviewTestDoc(t, "notes/held `x` *y*.md", content)
			var rec heldReviewRecorder
			got, err := composeHeldReviewText(doc, rec.render)
			if err != nil {
				t.Fatalf("compose refused: %v", err)
			}
			if want := []string{"notes/held `x` *y*.md", content}; !reflect.DeepEqual(rec.calls, want) {
				t.Fatalf("renderer arguments = %q, want path then content exactly", rec.calls)
			}
			want := "Release of a held file is requested. Path:\n" +
				"[literal]\nnotes/held `x` *y*.md\n[end literal]\n" +
				"Its complete content, " + strconv.Itoa(len(content)) + " bytes, SHA-256 " + versionOf(content) + ":\n" +
				"[literal]\n" + content + "\n[end literal]"
			if got.presentation() != want {
				t.Fatalf("presentation differs from the complete literal composition (%d bytes, want %d)", len(got.presentation()), len(want))
			}
			for _, marker := range []string{"<<START-MARKER>>", "<<MIDDLE-MARKER>>", "<<END-MARKER>>"} {
				if content == long && !strings.Contains(got.presentation(), marker) {
					t.Fatalf("marker %s lost", marker)
				}
			}
			if strings.Contains(got.presentation(), "…") {
				t.Fatal("presentation contains an ellipsis")
			}
			if got.identity() != doc.identity() {
				t.Fatalf("identity changed: %+v, want %+v", got.identity(), doc.identity())
			}
			identity := got.identity()
			identity.Revision++
			identity.Path = "other.md"
			if got.identity() != doc.identity() {
				t.Fatal("identity accessor exposed mutable state")
			}
		})
	}
}

func TestHeldReviewTextRefusals(t *testing.T) {
	failing := errors.New("renderer failed: SECRET-CONTENT")
	ok := func(s string) (string, error) { return "[" + s + "]", nil }
	cases := []struct {
		name          string
		path, content string
		render        heldReviewRender
		calls         int // renderer calls before the refusal
	}{
		{"missing renderer", "notes/a.md", "SECRET-CONTENT", nil, 0},
		{"carriage return", "notes/a.md", "SECRET-CONTENT\r\n", ok, 0},
		{"NUL", "notes/a.md", "SECRET-CONTENT\x00", ok, 0},
		{"zero width space", "notes/a.md", "SECRET​-CONTENT", ok, 0},
		{"bidi override", "notes/a.md", "SECRET-‮CONTENT", ok, 0},
		{"private use", "notes/a.md", "SECRET-CONTENT", ok, 0},
		{"oversized path", "notes/" + strings.Repeat("p", heldReviewContentMax), "SECRET-CONTENT", ok, 0},
		{"path render error", "notes/a.md", "SECRET-CONTENT", func(s string) (string, error) { return "partial", failing }, 1},
		{"content render error", "notes/a.md", "SECRET-CONTENT", func(s string) (string, error) {
			if strings.Contains(s, "SECRET") {
				return "partial " + s, failing
			}
			return "[" + s + "]", nil
		}, 2},
		{"empty path render", "notes/a.md", "SECRET-CONTENT", func(string) (string, error) { return "", nil }, 1},
		{"empty content render", "notes/a.md", "SECRET-CONTENT", func(s string) (string, error) {
			if strings.Contains(s, "SECRET") {
				return "", nil
			}
			return "[" + s + "]", nil
		}, 2},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			doc := heldReviewTestDoc(t, c.path, c.content)
			calls := 0
			var render heldReviewRender
			if c.render != nil {
				render = func(s string) (string, error) { calls++; return c.render(s) }
			}
			got, err := composeHeldReviewText(doc, render)
			if err == nil || got != (heldReviewText{}) {
				t.Fatalf("refusal returned a presentation: %q, %v", got.presentation(), err)
			}
			if calls != c.calls {
				t.Fatalf("renderer called %d times, want %d", calls, c.calls)
			}
			if strings.Contains(err.Error(), "SECRET") || strings.Contains(err.Error(), c.path) {
				t.Fatal("refusal exposed source data")
			}
		})
	}
}

func TestHeldReviewTextRefusesUnboundDocument(t *testing.T) {
	valid := heldReviewTestDoc(t, "notes/a.md", "content")
	for name, doc := range map[string]heldReviewDocument{
		"zero document":   {},
		"hash mismatch":   {request: valid.identity(), content: "other content"},
		"invalid request": {request: heldContentRequest{Path: "notes/a.md", DisplayedHash: versionOf("content")}, content: "content"},
	} {
		t.Run(name, func(t *testing.T) {
			var rec heldReviewRecorder
			if got, err := composeHeldReviewText(doc, rec.render); err == nil || got != (heldReviewText{}) || len(rec.calls) != 0 {
				t.Fatal("unbound document composed or rendered")
			}
		})
	}
}

// Composition is presentation data only: the result must carry no display
// attestation or release authority that admission could mistake for proof.
func TestHeldReviewTextGrantsNoAttestation(t *testing.T) {
	typ := reflect.TypeOf(heldReviewText{})
	var fields []string
	for i := range typ.NumField() {
		fields = append(fields, typ.Field(i).Name+" "+typ.Field(i).Type.String())
	}
	if want := []string{"request supervisor.heldContentRequest", "text string"}; !reflect.DeepEqual(fields, want) {
		t.Fatalf("heldReviewText fields = %q, want only the identity and the text", fields)
	}
}
