package control

import (
	"path/filepath"
	"strconv"
)

// IncomingFile is an authorized input file. Only daemon input providers set
// these references; control socket input cannot supply them.
type IncomingFile struct {
	Name string     `json:"name"`
	URL  string     `json:"url"`
	Copy *InputCopy `json:"copy,omitempty"`
}

// InputCopy names an immutable, daemon-prepared attachment ledger entry.
// It is private durable state, never a filesystem path or socket capability.
type InputCopy struct {
	Session int64  `json:"session"`
	Message string `json:"message"`
	Ordinal int    `json:"ordinal"`
}

// InputFile reports a delivered or skipped attachment, without its signed URL.
// Since protocol 4.5, in the input and answer events. Path or Reason is set.
// Internally Path is absolute for delivery; events carry only its generated name.
type InputFile struct {
	Name   string `json:"name"`
	Path   string `json:"path,omitempty"`
	Reason string `json:"reason,omitempty"`
	Size   int64  `json:"size,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}

// EventFiles returns public metadata without exposing instance filesystem paths.
// The stored pending/first input retains the full paths for delivery receipts.
func EventFiles(files []InputFile) []InputFile {
	if len(files) == 0 {
		return nil
	}
	out := append([]InputFile(nil), files...)
	for i := range out {
		if out[i].Path != "" {
			out[i].Path = filepath.Base(out[i].Path)
		}
	}
	return out
}

func FileLines(files []InputFile) string {
	var text string
	for _, f := range files {
		if f.Reason != "" {
			text += "\nAttachment " + strconv.Quote(f.Name) + " skipped: " + f.Reason
		} else {
			text += "\nAttachment " + strconv.Quote(f.Name) + ": " + strconv.Quote(f.Path)
		}
	}
	return text
}
