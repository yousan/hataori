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
	// ReasonCode names a skipped file's Reason stably, one of the Skip
	// codes below, chosen by the branch that skipped it. Reason keeps the
	// English text for older readers. Empty for a delivered file and for a
	// reason recorded before codes existed. Since protocol 4.16.
	ReasonCode string `json:"reason_code,omitempty"`
	Size       int64  `json:"size,omitempty"`
	SHA256     string `json:"sha256,omitempty"`
}

// Skip reason codes. Each is the key of an attachmentreason.skip.* entry of
// the chat text catalog, which this package does not import. A code is never
// derived from a Reason's text: an unknown or missing code stays unknown.
const (
	SkipConfined           = "attachmentreason.skip.confined"
	SkipRemote             = "attachmentreason.skip.remote"
	SkipStorageUnavailable = "attachmentreason.skip.storage_unavailable"
	SkipIdentityMissing    = "attachmentreason.skip.identity_missing"
	SkipCopyChanged        = "attachmentreason.skip.copy_changed"
	SkipCountLimit         = "attachmentreason.skip.count_limit"
	SkipCannotFetch        = "attachmentreason.skip.cannot_fetch"
	SkipMessageLimit       = "attachmentreason.skip.message_limit"
	SkipTypeMismatch       = "attachmentreason.skip.type_mismatch"
	SkipStoragePrepare     = "attachmentreason.skip.storage_prepare"
	SkipSessionLimit       = "attachmentreason.skip.session_limit"
	SkipCreateFailed       = "attachmentreason.skip.create_failed"
	SkipSaveFailed         = "attachmentreason.skip.save_failed"
	SkipNotFetched         = "attachmentreason.skip.not_fetched"
	SkipFileLimit          = "attachmentreason.skip.file_limit"
	SkipUnsupportedType    = "attachmentreason.skip.unsupported_type"
	SkipCopyExpired        = "attachmentreason.skip.copy_expired"
)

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
