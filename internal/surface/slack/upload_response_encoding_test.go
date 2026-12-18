package slack

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

// replacementText is U+FFFD as the service could send it literally.
const replacementText = string(utf8.RuneError)

// uEscape returns one JSON backslash-u escape per UTF-16 code unit given in
// hex. The escapes are built from a backslash byte so that the source holds
// no escape text that an editor or tool could decode into a character.
func uEscape(units ...string) string {
	var b strings.Builder
	for _, unit := range units {
		b.WriteString("\x5cu" + unit)
	}
	return b.String()
}

// replaceUploadWireOnce returns a copy of a captured body with old replaced by
// new exactly once. Byte-level mutation is needed because encoding/json can
// not write an unpaired surrogate escape or invalid UTF-8.
func replaceUploadWireOnce(t *testing.T, body []byte, old, new string) []byte {
	t.Helper()
	if n := bytes.Count(body, []byte(old)); n != 1 {
		t.Fatalf("capture holds %q %d times, want once", old, n)
	}
	return bytes.Replace(body, []byte(old), []byte(new), 1)
}

func TestDecodeUploadAllocationEncodingRefusals(t *testing.T) {
	c := loadUploadWireCapture(t, uploadWireURLCapture)
	mutate := func(old, new string) []byte { return replaceUploadWireOnce(t, c.Body, old, new) }
	cases := []struct {
		name string
		body []byte
	}{
		{"mutated: unknown key with lone high surrogate", mutate(`"ok": true,`, `"ok": true, "x\ud800": 0,`)},
		{"mutated: unknown key with lone low surrogate", mutate(`"ok": true,`, `"ok": true, "\udc00": 0,`)},
		{"mutated: file_id ends with lone high surrogate", mutate(`"F0000000057"`, `"F0000000057\ud800"`)},
		{"mutated: file_id with lone low surrogate", mutate(`"F0000000057"`, `"F00000\udfff00057"`)},
		{"mutated: file_id high surrogate before non-surrogate escape", mutate(`"F0000000057"`, `"F0000000057`+uEscape("d800", "0041")+`"`)},
		{"mutated: file_id surrogates in reverse order", mutate(`"F0000000057"`, `"F0000000057\udc00\ud800"`)},
		{"mutated: file_id with invalid UTF-8", mutate(`"F0000000057"`, "\"F0000000057\xff\"")},
		{"mutated: upload_url with lone high surrogate", mutate(`"redacted-credential"`, `"redacted-\uD800credential"`)},
		{"mutated: upload_url with invalid UTF-8", mutate(`"redacted-credential"`, "\"redacted-\xc3credential\"")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeUploadAllocation(c.Status, tc.body)
			if !errors.Is(err, errUploadWireMalformed) {
				t.Fatalf("err = %v, want %v", err, errUploadWireMalformed)
			}
			if got != (uploadAllocationFacts{}) {
				t.Fatal("refused allocation returned facts")
			}
			checkUploadWireErrorText(t, err, tc.body)
		})
	}
}

func TestDecodeUploadAllocationEncodingAccepted(t *testing.T) {
	c := loadUploadWireCapture(t, uploadWireURLCapture)
	mutate := func(old, new string) []byte { return replaceUploadWireOnce(t, c.Body, old, new) }
	cases := []struct {
		name   string
		body   []byte
		fileID string
		handle string
	}{
		{"unmodified capture", c.Body, uploadWireFileID, uploadWireHandle},
		{"mutated: file_id with paired surrogate escape", mutate(`"F0000000057"`, `"F0000000057`+uEscape("d83d", "de00")+`"`), uploadWireFileID + "\U0001F600", uploadWireHandle},
		{"mutated: upload_url with literal U+FFFD", mutate(`"redacted-credential"`, `"redacted-`+replacementText+`credential"`), uploadWireFileID, "redacted-" + replacementText + "credential"},
		{"mutated: upload_url with escaped U+FFFD", mutate(`"redacted-credential"`, `"redacted-`+uEscape("fffd")+`credential"`), uploadWireFileID, "redacted-" + replacementText + "credential"},
		{"mutated: upload_url with escaped backslash before u", mutate(`"redacted-credential"`, `"redacted-\\ud800credential"`), uploadWireFileID, `redacted-\ud800credential`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeUploadAllocation(c.Status, tc.body)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if got.FileID != tc.fileID || got.Handle != tc.handle {
				t.Fatalf("allocation facts = %+v", got)
			}
			if strings.Contains(fmt.Sprintf("%+v", got), tc.handle) {
				t.Fatal("formatting reveals the upload handle")
			}
		})
	}
}

func TestDecodeUploadCompletionEncodingRefusals(t *testing.T) {
	c := loadUploadWireCapture(t, uploadWireDoneCapture)
	mutate := func(old, new string) []byte { return replaceUploadWireOnce(t, c.Body, old, new) }
	cases := []struct {
		name string
		body []byte
	}{
		{"mutated: top-level unknown key with lone surrogate", mutate(`"ok": true,`, `"ok": true, "x\ud800": 0,`)},
		{"mutated: nested unknown key with lone surrogate", mutate(`"pretty_type":`, `"pretty\udc00_type":`)},
		{"mutated: deeply nested metadata with lone surrogate", mutate(`"source": "UNKNOWN"`, `"source": "UNKNOWN\ud800"`)},
		{"mutated: nested id with lone high surrogate", mutate(`"id": "F0000000057"`, `"id": "F0000000057\ud800"`)},
		{"mutated: nested id with lone low surrogate", mutate(`"id": "F0000000057"`, `"id": "F\udc000000000057"`)},
		{"mutated: nested id with invalid UTF-8", mutate(`"id": "F0000000057"`, "\"id\": \"F0000000057\xed\xa0\x80\"")},
		{"mutated: nested name with lone surrogate", mutate(`"name": "name-5"`, `"name": "name-5\udbff"`)},
		{"mutated: nested name high surrogate before high surrogate", mutate(`"name": "name-5"`, `"name": "name-5\ud800\ud800"`)},
		{"mutated: nested name with invalid UTF-8", mutate(`"name": "name-5"`, "\"name\": \"name-5\x80\"")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeUploadCompletion(c.Status, tc.body, uploadWireFileID)
			if !errors.Is(err, errUploadWireMalformed) {
				t.Fatalf("err = %v, want %v", err, errUploadWireMalformed)
			}
			if got.FileID != "" || got.Files != nil {
				t.Fatal("refused completion returned facts")
			}
			checkUploadWireErrorText(t, err, tc.body)
		})
	}
}

// Replacement decoding turns a lone surrogate into U+FFFD, so without the
// guard a malformed returned ID would match an expected ID ending in U+FFFD.
func TestDecodeUploadCompletionReplacementCannotMatch(t *testing.T) {
	c := loadUploadWireCapture(t, uploadWireDoneCapture)
	expected := uploadWireFileID + replacementText
	for _, escape := range []string{`\ud800`, `\udc00`} {
		body := replaceUploadWireOnce(t, c.Body, `"id": "F0000000057"`, `"id": "F0000000057`+escape+`"`)
		got, err := decodeUploadCompletion(c.Status, body, expected)
		if !errors.Is(err, errUploadWireMalformed) {
			t.Fatalf("mutated: id with %s: err = %v, want %v", escape, err, errUploadWireMalformed)
		}
		if got.FileID != "" || got.Files != nil {
			t.Fatalf("mutated: id with %s: refused completion returned facts", escape)
		}
	}
	// The same expected ID still matches where the service sent U+FFFD itself.
	for _, text := range []string{replacementText, uEscape("fffd"), uEscape("FFFD")} {
		body := replaceUploadWireOnce(t, c.Body, `"id": "F0000000057"`, `"id": "F0000000057`+text+`"`)
		got, err := decodeUploadCompletion(c.Status, body, expected)
		if err != nil || got.FileID != expected || len(got.Files) != 1 || got.Files[0].ID != expected {
			t.Fatalf("mutated: id with U+FFFD as %q: facts = %+v, err = %v", text, got, err)
		}
	}
}

func TestDecodeUploadCompletionEncodingAccepted(t *testing.T) {
	c := loadUploadWireCapture(t, uploadWireDoneCapture)
	mutate := func(old, new string) []byte { return replaceUploadWireOnce(t, c.Body, old, new) }
	captured := uploadCompletedFile{
		ID: uploadWireFileID, Name: "name-5", Title: "name-5", Mimetype: "text/plain",
		Filetype: "text", Size: 26, SizeKnown: true,
	}
	withName, withTitle := captured, captured
	withName.Name = "name-5\U0001F600"
	withTitle.Title = "name-" + replacementText + "5"
	cases := []struct {
		name string
		body []byte
		want uploadCompletedFile
	}{
		{"unmodified capture", c.Body, captured},
		{"mutated: nested name with paired surrogate escape", mutate(`"name": "name-5"`, `"name": "name-5`+uEscape("D83D", "DE00")+`"`), withName},
		{"mutated: nested title with literal U+FFFD", mutate(`"title": "name-5"`, `"title": "name-`+replacementText+`5"`), withTitle},
		{"mutated: nested metadata with paired surrogate escape", mutate(`"source": "UNKNOWN"`, `"source": "`+uEscape("d83d", "de00")+`"`), captured},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeUploadCompletion(c.Status, tc.body, uploadWireFileID)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if got.FileID != uploadWireFileID || len(got.Files) != 1 || got.Files[0] != tc.want {
				t.Fatalf("completion facts = %+v", got)
			}
		})
	}
}
