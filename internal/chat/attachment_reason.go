package chat

import (
	"embed"
	"fmt"
	"io/fs"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

//go:embed textcatalog/data/attachmentreason.json
var attachmentReasonFiles embed.FS

var loadAttachmentReasons = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(attachmentReasonFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// attachmentReasonCodes are the stable codes of why an incoming attachment
// was skipped (the rest of the input is delivered) or why a whole input was
// refused. Each code is its catalog entry's ID. Only these codes are shown
// in their own words.
var attachmentReasonCodes = map[string]bool{
	"attachmentreason.skip.confined":            true,
	"attachmentreason.skip.remote":              true,
	"attachmentreason.skip.storage_unavailable": true,
	"attachmentreason.skip.identity_missing":    true,
	"attachmentreason.skip.copy_changed":        true,
	"attachmentreason.skip.count_limit":         true,
	"attachmentreason.skip.cannot_fetch":        true,
	"attachmentreason.skip.message_limit":       true,
	"attachmentreason.skip.type_mismatch":       true,
	"attachmentreason.skip.storage_prepare":     true,
	"attachmentreason.skip.session_limit":       true,
	"attachmentreason.skip.create_failed":       true,
	"attachmentreason.skip.save_failed":         true,
	"attachmentreason.skip.not_fetched":         true,
	"attachmentreason.skip.file_limit":          true,
	"attachmentreason.skip.unsupported_type":    true,
	"attachmentreason.skip.copy_expired":        true,
	"attachmentreason.refused.copies":           true,
}

// attachmentReasonGeneric is shown for a code this version does not know,
// such as one from a newer daemon, and when there is neither a code nor a
// reason: the code and any backend words are never shown or translated by
// guessing.
const attachmentReasonGeneric = "attachmentreason.unknown"

// attachmentReasonText is an incoming attachment's skip or refusal reason in
// language, from the code and the reason text its producer gave.
//
// A known code renders its catalog entry, whatever the text says. An
// unknown, nonempty code renders the generic reason. Without a code, a
// nonempty legacy text, such as one stored before codes, is returned as it
// is, in every language: it is opaque and never translated. An empty
// language is English; any language other than en or ja is an error.
//
// It only renders: it reads no file, fetches nothing, and records or
// publishes nothing.
func attachmentReasonText(code, language, legacy string) (string, error) {
	language, err := textcatalog.ResolveLanguage("", language)
	if err != nil {
		return "", fmt.Errorf("attachment reason: %w", err)
	}
	if code == "" && legacy != "" {
		return legacy, nil
	}
	catalog, err := loadAttachmentReasons()
	if err != nil {
		// The embedded catalog is checked by tests; this is not reached.
		return "", fmt.Errorf("attachment reason: %w", err)
	}
	id := attachmentReasonGeneric
	if attachmentReasonCodes[code] {
		id = code
	}
	return catalog.Render(id, language, map[string]string{})
}
