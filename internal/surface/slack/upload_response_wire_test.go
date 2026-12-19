package slack

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

const (
	uploadWireCaptureDir   = "testdata/captures/bot-2026-11-28/"
	uploadWireURLCapture   = uploadWireCaptureDir + "00156-upload-url.json"
	uploadWireBytesCapture = uploadWireCaptureDir + "00157-upload-bytes.json"
	uploadWireDoneCapture  = uploadWireCaptureDir + "00158-upload-complete.json"
	uploadWireFileID       = "F0000000057"
	uploadWireHandle       = "redacted-credential"
)

// uploadWireCapture is the recorded HTTP response of one capture: its status
// and its body exactly as received (a JSON string body is unquoted).
type uploadWireCapture struct {
	Status int
	Body   []byte
}

func loadUploadWireCapture(t *testing.T, path string) uploadWireCapture {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(b, &c); err != nil || c.Status == 0 || len(c.Body) == 0 {
		t.Fatalf("%s: unreadable capture", path)
	}
	body := []byte(c.Body)
	var text string
	if json.Unmarshal(c.Body, &text) == nil {
		body = []byte(text)
	}
	return uploadWireCapture{Status: c.Status, Body: body}
}

// mutateUploadWireBody returns a copy of a captured JSON body changed by fn,
// for negative cases derived from the real capture.
func mutateUploadWireBody(t *testing.T, body []byte, fn func(map[string]any)) []byte {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatal("capture body is not a JSON object")
	}
	fn(doc)
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func uploadWireCapturedFiles(t *testing.T, doc map[string]any) []any {
	t.Helper()
	files, ok := doc["files"].([]any)
	if !ok || len(files) != 1 {
		t.Fatal("capture has no single file")
	}
	return files
}

// uploadWireSecrets are recorded values that must never reach error text.
func uploadWireSecrets(t *testing.T) []string {
	t.Helper()
	secrets := []string{uploadWireHandle, "example.invalid", "redacted-url", "hataori test capture file", "OK - 26"}
	for _, path := range []string{uploadWireURLCapture, uploadWireBytesCapture, uploadWireDoneCapture} {
		secrets = append(secrets, string(loadUploadWireCapture(t, path).Body))
	}
	return secrets
}

func checkUploadWireErrorText(t *testing.T, err error, extra ...[]byte) {
	t.Helper()
	text := err.Error()
	for _, s := range uploadWireSecrets(t) {
		if strings.Contains(text, s) {
			t.Fatal("error text includes recorded response content")
		}
	}
	for _, b := range extra {
		if len(b) > 0 && strings.Contains(text, string(b)) {
			t.Fatal("error text includes the raw body")
		}
	}
}

func TestDecodeUploadAllocationCapture(t *testing.T) {
	c := loadUploadWireCapture(t, uploadWireURLCapture)
	got, err := decodeUploadAllocation(c.Status, c.Body)
	if err != nil {
		t.Fatalf("decode captured allocation: %v", err)
	}
	// The public handle is redacted and not a URL: it stays opaque data.
	if got.FileID != uploadWireFileID || got.Handle != uploadWireHandle {
		t.Fatalf("allocation facts = %+v", got)
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		if strings.Contains(fmt.Sprintf(verb, got), uploadWireHandle) {
			t.Fatalf("%s formatting reveals the upload handle", verb)
		}
	}
}

func TestDecodeUploadAllocationRefusals(t *testing.T) {
	c := loadUploadWireCapture(t, uploadWireURLCapture)
	mutate := func(fn func(map[string]any)) []byte { return mutateUploadWireBody(t, c.Body, fn) }
	cases := []struct {
		name   string
		status int
		body   []byte
		want   error
	}{
		{"mutated: HTTP 500", 500, c.Body, errUploadWireHTTP},
		{"mutated: HTTP 429", 429, c.Body, errUploadWireHTTP},
		{"mutated: ok false", 200, mutate(func(d map[string]any) { d["ok"] = false; d["error"] = "invalid_auth" }), errUploadWireAPI},
		{"mutated: ok missing", 200, mutate(func(d map[string]any) { delete(d, "ok") }), errUploadWireMalformed},
		{"mutated: ok string", 200, mutate(func(d map[string]any) { d["ok"] = "true" }), errUploadWireMalformed},
		{"mutated: file_id missing", 200, mutate(func(d map[string]any) { delete(d, "file_id") }), errUploadWireMalformed},
		{"mutated: file_id empty", 200, mutate(func(d map[string]any) { d["file_id"] = "" }), errUploadWireMalformed},
		{"mutated: file_id number", 200, mutate(func(d map[string]any) { d["file_id"] = 57 }), errUploadWireMalformed},
		{"mutated: upload_url missing", 200, mutate(func(d map[string]any) { delete(d, "upload_url") }), errUploadWireMalformed},
		{"mutated: upload_url empty", 200, mutate(func(d map[string]any) { d["upload_url"] = "" }), errUploadWireMalformed},
		{"mutated: truncated body", 200, c.Body[:len(c.Body)/2], errUploadWireMalformed},
		{"mutated: trailing data", 200, append(append([]byte{}, c.Body...), []byte(` {"ok":true}`)...), errUploadWireMalformed},
		{"mutated: null body", 200, []byte(`null`), errUploadWireMalformed},
		{"mutated: empty body", 200, nil, errUploadWireMalformed},
		{"captured completion is not an allocation", 200, loadUploadWireCapture(t, uploadWireDoneCapture).Body, errUploadWireMalformed},
		{"captured byte acknowledgement is not an allocation", 200, loadUploadWireCapture(t, uploadWireBytesCapture).Body, errUploadWireMalformed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeUploadAllocation(tc.status, tc.body)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if got != (uploadAllocationFacts{}) {
				t.Fatal("refused allocation returned facts")
			}
			checkUploadWireErrorText(t, err, tc.body)
		})
	}
}

func TestDecodeUploadCompletionCapture(t *testing.T) {
	c := loadUploadWireCapture(t, uploadWireDoneCapture)
	got, err := decodeUploadCompletion(c.Status, c.Body, uploadWireFileID)
	if err != nil {
		t.Fatalf("decode captured completion: %v", err)
	}
	want := uploadCompletedFile{
		ID: uploadWireFileID, Name: "name-5", Title: "name-5", Mimetype: "text/plain",
		Filetype: "text", Size: 26, SizeKnown: true,
	}
	if got.FileID != uploadWireFileID || len(got.Files) != 1 || got.Files[0] != want {
		t.Fatalf("completion facts = %+v", got)
	}
	// The recorded allocation names the same file the completion returns.
	alloc, err := decodeUploadAllocation(loadUploadWireCapture(t, uploadWireURLCapture).Status, loadUploadWireCapture(t, uploadWireURLCapture).Body)
	if err != nil || alloc.FileID != got.FileID {
		t.Fatal("captured allocation and completion do not correlate")
	}
	text := fmt.Sprintf("%+v", got)
	for _, s := range []string{"example.invalid", "hataori test capture file", uploadWireHandle} {
		if strings.Contains(text, s) {
			t.Fatal("completion facts carry a URL, file text or handle")
		}
	}
}

func TestDecodeUploadCompletionOtherFiles(t *testing.T) {
	c := loadUploadWireCapture(t, uploadWireDoneCapture)
	body := mutateUploadWireBody(t, c.Body, func(d map[string]any) {
		files := uploadWireCapturedFiles(t, d)
		d["files"] = []any{map[string]any{"id": "F0000000099", "name": "name-9"}, files[0]}
	})
	got, err := decodeUploadCompletion(c.Status, body, uploadWireFileID)
	if err != nil {
		t.Fatalf("mutated: extra returned file: %v", err)
	}
	if got.FileID != uploadWireFileID || len(got.Files) != 2 || got.Files[0].ID != "F0000000099" ||
		got.Files[0].SizeKnown || got.Files[1].ID != uploadWireFileID {
		t.Fatalf("completion facts = %+v", got)
	}
}

func TestDecodeUploadCompletionRefusals(t *testing.T) {
	c := loadUploadWireCapture(t, uploadWireDoneCapture)
	mutate := func(fn func(map[string]any)) []byte { return mutateUploadWireBody(t, c.Body, fn) }
	withFiles := func(fn func([]any) []any) []byte {
		return mutate(func(d map[string]any) { d["files"] = fn(uploadWireCapturedFiles(t, d)) })
	}
	cases := []struct {
		name     string
		status   int
		body     []byte
		expected string
		want     error
	}{
		{"no expected file ID", c.Status, c.Body, "", errUploadWireInput},
		{"different expected file ID", c.Status, c.Body, "F0000000058", errUploadWireIdentity},
		{"mutated: HTTP 500", 500, c.Body, uploadWireFileID, errUploadWireHTTP},
		{"mutated: HTTP 201", 201, c.Body, uploadWireFileID, errUploadWireHTTP},
		{"mutated: ok false", 200, mutate(func(d map[string]any) { d["ok"] = false; d["error"] = "invalid_auth" }), uploadWireFileID, errUploadWireAPI},
		{"mutated: ok missing", 200, mutate(func(d map[string]any) { delete(d, "ok") }), uploadWireFileID, errUploadWireMalformed},
		{"mutated: files missing", 200, mutate(func(d map[string]any) { delete(d, "files") }), uploadWireFileID, errUploadWireMalformed},
		{"mutated: files null", 200, mutate(func(d map[string]any) { d["files"] = nil }), uploadWireFileID, errUploadWireMalformed},
		{"mutated: files object", 200, mutate(func(d map[string]any) { d["files"] = map[string]any{"id": uploadWireFileID} }), uploadWireFileID, errUploadWireMalformed},
		{"mutated: files empty", 200, withFiles(func([]any) []any { return []any{} }), uploadWireFileID, errUploadWireIdentity},
		{"mutated: file id missing", 200, withFiles(func(f []any) []any { delete(f[0].(map[string]any), "id"); return f }), uploadWireFileID, errUploadWireMalformed},
		{"mutated: file id empty", 200, withFiles(func(f []any) []any { f[0].(map[string]any)["id"] = ""; return f }), uploadWireFileID, errUploadWireMalformed},
		{"mutated: file id different", 200, withFiles(func(f []any) []any { f[0].(map[string]any)["id"] = "F0000000058"; return f }), uploadWireFileID, errUploadWireIdentity},
		{"mutated: file id duplicated", 200, withFiles(func(f []any) []any { return []any{f[0], f[0]} }), uploadWireFileID, errUploadWireIdentity},
		{"mutated: other file id duplicated", 200, withFiles(func(f []any) []any {
			other := map[string]any{"id": "F0000000099"}
			return []any{f[0], other, other}
		}), uploadWireFileID, errUploadWireMalformed},
		{"mutated: size string", 200, withFiles(func(f []any) []any { f[0].(map[string]any)["size"] = "26"; return f }), uploadWireFileID, errUploadWireMalformed},
		{"mutated: truncated body", 200, c.Body[:len(c.Body)/2], uploadWireFileID, errUploadWireMalformed},
		{"mutated: empty body", 200, nil, uploadWireFileID, errUploadWireMalformed},
		// Allocation and the byte-transfer acknowledgement never count as completion.
		{"captured allocation is not a completion", 200, loadUploadWireCapture(t, uploadWireURLCapture).Body, uploadWireFileID, errUploadWireMalformed},
		{"captured byte acknowledgement is not a completion", 200, loadUploadWireCapture(t, uploadWireBytesCapture).Body, uploadWireFileID, errUploadWireMalformed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeUploadCompletion(tc.status, tc.body, tc.expected)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if got.FileID != "" || got.Files != nil {
				t.Fatal("refused completion returned facts")
			}
			checkUploadWireErrorText(t, err, tc.body)
		})
	}
}

func TestUploadWireCapturedByteAcknowledgement(t *testing.T) {
	// Guard the separation test above: the capture really is the transfer's
	// plain-text acknowledgement, not a JSON response.
	c := loadUploadWireCapture(t, uploadWireBytesCapture)
	if c.Status != 200 || string(c.Body) != "OK - 26" {
		t.Fatal("unexpected byte-transfer capture")
	}
}
