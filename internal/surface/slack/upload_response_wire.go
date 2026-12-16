package slack

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// Errors from the upload response readers are fixed sentinels: they never
// carry the upload handle, a response URL, file text or the raw body.
var (
	errUploadWireInput     = errors.New("slack: invalid upload response input")
	errUploadWireHTTP      = errors.New("slack: upload response HTTP status was not success")
	errUploadWireAPI       = errors.New("slack: upload response was not ok")
	errUploadWireMalformed = errors.New("slack: malformed upload response")
	errUploadWireIdentity  = errors.New("slack: upload completion did not return the allocated file exactly once")
)

// uploadAllocationFacts is a decoded files.getUploadURLExternal success. Handle
// is the opaque upload_url: it may be a secret, and nothing about its validity,
// safety or endpoint is inferred from it. Formatting the value redacts it.
// Allocation alone is never completion.
type uploadAllocationFacts struct {
	FileID string
	Handle string
}

// Format keeps the handle out of any %v, %+v, %#v or %s output.
func (f uploadAllocationFacts) Format(s fmt.State, _ rune) {
	fmt.Fprintf(s, "{FileID:%q Handle:redacted}", f.FileID)
}

// uploadCompletedFile is the observed, nonsecret metadata of one returned
// file: no URL, preview or other file text. Size is meaningful only when
// SizeKnown.
type uploadCompletedFile struct {
	ID        string
	Name      string
	Title     string
	Mimetype  string
	Filetype  string
	Size      int64
	SizeKnown bool
}

// uploadCompletionFacts is a decoded files.completeUploadExternal success in
// which the expected allocation file ID occurs exactly once. FileID is that
// ID; Files are all returned files in response order. These facts do not
// confirm delivery on their own: request, attempt, workspace and target
// correlation and the transfer's confirmation remain the integrating caller's
// to establish before it may set uploadCompletion.Confirmed.
type uploadCompletionFacts struct {
	FileID string
	Files  []uploadCompletedFile
}

type uploadAllocationWire struct {
	OK        *bool   `json:"ok"`
	FileID    *string `json:"file_id"`
	UploadURL *string `json:"upload_url"`
}

type uploadCompletionWire struct {
	OK    *bool                      `json:"ok"`
	Files *[]uploadCompletedFileWire `json:"files"`
}

type uploadCompletedFileWire struct {
	ID       *string `json:"id"`
	Name     string  `json:"name"`
	Title    string  `json:"title"`
	Mimetype string  `json:"mimetype"`
	Filetype string  `json:"filetype"`
	Size     *int64  `json:"size"`
}

// decodeUploadAllocation reads one files.getUploadURLExternal response. It
// requires HTTP 200, "ok": true, and both a nonempty file_id and a nonempty
// upload_url. It performs no request and keeps no input.
func decodeUploadAllocation(status int, body []byte) (uploadAllocationFacts, error) {
	if status != http.StatusOK {
		return uploadAllocationFacts{}, errUploadWireHTTP
	}
	var wire uploadAllocationWire
	if json.Unmarshal(body, &wire) != nil || wire.OK == nil {
		return uploadAllocationFacts{}, errUploadWireMalformed
	}
	if !*wire.OK {
		return uploadAllocationFacts{}, errUploadWireAPI
	}
	if wire.FileID == nil || *wire.FileID == "" || wire.UploadURL == nil || *wire.UploadURL == "" {
		return uploadAllocationFacts{}, errUploadWireMalformed
	}
	return uploadAllocationFacts{FileID: *wire.FileID, Handle: *wire.UploadURL}, nil
}

// decodeUploadCompletion reads one files.completeUploadExternal response for
// the explicitly supplied allocation file ID. It requires HTTP 200, "ok": true,
// a files array whose entries all carry distinct nonempty IDs, and the
// expected ID among them exactly once. Anything else confirms nothing. It
// performs no request and keeps no input.
func decodeUploadCompletion(status int, body []byte, expectedFileID string) (uploadCompletionFacts, error) {
	if expectedFileID == "" {
		return uploadCompletionFacts{}, errUploadWireInput
	}
	if status != http.StatusOK {
		return uploadCompletionFacts{}, errUploadWireHTTP
	}
	var wire uploadCompletionWire
	if json.Unmarshal(body, &wire) != nil || wire.OK == nil {
		return uploadCompletionFacts{}, errUploadWireMalformed
	}
	if !*wire.OK {
		return uploadCompletionFacts{}, errUploadWireAPI
	}
	if wire.Files == nil {
		return uploadCompletionFacts{}, errUploadWireMalformed
	}
	files := make([]uploadCompletedFile, 0, len(*wire.Files))
	seen := make(map[string]bool, len(*wire.Files))
	expected := 0
	for _, f := range *wire.Files {
		if f.ID == nil || *f.ID == "" {
			return uploadCompletionFacts{}, errUploadWireMalformed
		}
		id := *f.ID
		if id == expectedFileID {
			expected++
		} else if seen[id] {
			return uploadCompletionFacts{}, errUploadWireMalformed
		}
		seen[id] = true
		file := uploadCompletedFile{ID: id, Name: f.Name, Title: f.Title, Mimetype: f.Mimetype, Filetype: f.Filetype}
		if f.Size != nil {
			file.Size, file.SizeKnown = *f.Size, true
		}
		files = append(files, file)
	}
	if expected != 1 {
		return uploadCompletionFacts{}, errUploadWireIdentity
	}
	return uploadCompletionFacts{FileID: expectedFileID, Files: files}, nil
}
