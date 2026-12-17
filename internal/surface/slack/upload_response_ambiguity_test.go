package slack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// All cases start with committed HTTP captures. Raw member insertion preserves
// duplicates that a map-based mutation would silently discard.
func mutateUploadResponseObject(t *testing.T, body []byte, nested bool, mutate func([]byte) []byte) []byte {
	t.Helper()
	if !nested {
		return mutate(append([]byte(nil), body...))
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(body, &root); err != nil {
		t.Fatal(err)
	}
	var files []json.RawMessage
	if err := json.Unmarshal(root["files"], &files); err != nil || len(files) != 1 {
		t.Fatal("capture must contain one file")
	}
	files[0] = mutate(files[0])
	var err error
	root["files"], err = json.Marshal(files)
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func insertUploadResponseMember(body []byte, key string, value []byte) []byte {
	encoded, _ := json.Marshal(key)
	prefix := append(append(append([]byte{'{'}, encoded...), ':'), value...)
	prefix = append(prefix, ',')
	return append(prefix, bytes.TrimSpace(body)[1:]...)
}

func TestUploadResponseAmbiguousMembers(t *testing.T) {
	for _, response := range []struct {
		name   string
		path   string
		keys   []string
		nested bool
	}{
		{"allocation", uploadWireURLCapture, []string{"ok", "file_id", "upload_url"}, false},
		{"completion", uploadWireDoneCapture, []string{"ok", "files"}, false},
		{"completed file", uploadWireDoneCapture, []string{"id", "name", "title", "mimetype", "filetype", "size"}, true},
	} {
		c := loadUploadWireCapture(t, response.path)
		for _, key := range response.keys {
			for _, mutation := range []string{"duplicate", "conflicting duplicate", "case alias", "case alias only", "escaped duplicate"} {
				t.Run(response.name+"/mutated: "+key+" "+mutation, func(t *testing.T) {
					body := mutateUploadResponseObject(t, c.Body, response.nested, func(object []byte) []byte {
						var members map[string]json.RawMessage
						if err := json.Unmarshal(object, &members); err != nil {
							t.Fatal(err)
						}
						value := members[key]
						switch mutation {
						case "duplicate":
							return insertUploadResponseMember(object, key, value)
						case "conflicting duplicate":
							// The original valid value follows an earlier conflicting value.
							other := []byte(`"different"`)
							if key == "ok" {
								other = []byte(`false`)
							}
							if key == "files" {
								other = []byte(`[]`)
							}
							if key == "size" {
								other = []byte(`-1`)
							}
							return insertUploadResponseMember(object, key, other)
						case "case alias":
							return insertUploadResponseMember(object, strings.ToUpper(key), value)
						case "case alias only":
							delete(members, key)
							members[strings.ToUpper(key)] = value
							out, err := json.Marshal(members)
							if err != nil {
								t.Fatal(err)
							}
							return out
						default:
							out := insertUploadResponseMember(object, key, value)
							// Escape the first character without changing the decoded key.
							escaped := fmt.Sprintf(`"\u%04x%s"`, key[0], key[1:])
							return bytes.Replace(out, []byte(`"`+key+`"`), []byte(escaped), 1)
						}
					})
					checkAmbiguousUploadResponse(t, response.path, c.Status, body)
				})
			}
		}
	}
}

func checkAmbiguousUploadResponse(t *testing.T, path string, status int, body []byte) {
	t.Helper()
	var err error
	if path == uploadWireURLCapture {
		var got uploadAllocationFacts
		got, err = decodeUploadAllocation(status, body)
		if got != (uploadAllocationFacts{}) {
			t.Error("rejected allocation exposed facts")
		}
	} else {
		var got uploadCompletionFacts
		got, err = decodeUploadCompletion(status, body, uploadWireFileID)
		if got.FileID != "" || got.Files != nil {
			t.Error("rejected completion exposed facts")
		}
	}
	if !errors.Is(err, errUploadWireMalformed) {
		t.Fatalf("error = %v, want malformed response", err)
	}
	checkUploadWireErrorText(t, err, body)
}

func TestUploadResponseAmbiguousEnvelope(t *testing.T) {
	for _, path := range []string{uploadWireURLCapture, uploadWireDoneCapture} {
		c := loadUploadWireCapture(t, path)
		for _, mutation := range []struct {
			name   string
			mutate func([]byte) []byte
		}{
			{"ok conflicts with error", func(b []byte) []byte { return insertUploadResponseMember(b, "error", []byte(`"invalid_auth"`)) }},
			{"error alias", func(b []byte) []byte { return insertUploadResponseMember(b, "ERROR", []byte(`"invalid_auth"`)) }},
			{"duplicate error", func(b []byte) []byte {
				return insertUploadResponseMember(insertUploadResponseMember(b, "error", []byte(`"invalid_auth"`)), "error", []byte(`"other_error"`))
			}},
			{"invalid UTF-8 in ignored member", func(b []byte) []byte { return insertUploadResponseMember(b, "ignored", []byte{'"', 0xff, '"'}) }},
			{"invalid UTF-8 in file identity", func(b []byte) []byte {
				return bytes.Replace(b, []byte(uploadWireFileID), []byte{'F', 0xff}, 1)
			}},
			{"trailing value", func(b []byte) []byte { return append(append([]byte(nil), b...), []byte(` null`)...) }},
			{"trailing garbage", func(b []byte) []byte { return append(append([]byte(nil), b...), 'x') }},
		} {
			t.Run(path+"/mutated: "+mutation.name, func(t *testing.T) { checkAmbiguousUploadResponse(t, path, c.Status, mutation.mutate(c.Body)) })
		}
	}
}

func TestUploadCompletionSizeBoundaries(t *testing.T) {
	c := loadUploadWireCapture(t, uploadWireDoneCapture)
	for _, size := range []string{"absent", "0", "9223372036854775807"} {
		t.Run("mutated: size "+size, func(t *testing.T) {
			body := mutateUploadResponseObject(t, c.Body, true, func(b []byte) []byte {
				var members map[string]json.RawMessage
				if err := json.Unmarshal(b, &members); err != nil {
					t.Fatal(err)
				}
				if size == "absent" {
					delete(members, "size")
				} else {
					members["size"] = json.RawMessage(size)
				}
				out, err := json.Marshal(members)
				if err != nil {
					t.Fatal(err)
				}
				return out
			})
			got, err := decodeUploadCompletion(c.Status, body, uploadWireFileID)
			if err != nil || got.FileID != uploadWireFileID || len(got.Files) != 1 {
				t.Fatalf("valid size boundary rejected: %v", err)
			}
			file := got.Files[0]
			if file.SizeKnown != (size != "absent") || (size == "9223372036854775807" && file.Size != 9223372036854775807) || (size != "9223372036854775807" && file.Size != 0) {
				t.Fatal("size boundary metadata changed")
			}
		})
	}
}

func TestUploadCompletionInvalidSize(t *testing.T) {
	c := loadUploadWireCapture(t, uploadWireDoneCapture)
	for _, size := range []string{`-1`, `null`, `"26"`, `true`, `[]`, `{}`, `26.5`, `26e0`, `9223372036854775808`} {
		t.Run("mutated: size "+size, func(t *testing.T) {
			body := mutateUploadResponseObject(t, c.Body, true, func(b []byte) []byte {
				var members map[string]json.RawMessage
				if err := json.Unmarshal(b, &members); err != nil {
					t.Fatal(err)
				}
				members["size"] = json.RawMessage(size)
				out, err := json.Marshal(members)
				if err != nil {
					t.Fatal(err)
				}
				return out
			})
			checkAmbiguousUploadResponse(t, uploadWireDoneCapture, c.Status, body)
		})
	}
}
