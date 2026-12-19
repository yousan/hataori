package chat

import (
	"embed"
	"fmt"
	"io/fs"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

//go:embed textcatalog/data/pendingreason.json
var pendingReasonFiles embed.FS

var loadPendingReasons = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(pendingReasonFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// pendingReason is the stable code of why accepted machine actions are
// pending: the reason of a machine_action pending notice, as a code.
type pendingReason string

// pendingMachineUnavailable: the action's machine is unavailable, so accepted
// actions wait for reconciliation, and a pending stop has stopped nothing.
const pendingMachineUnavailable pendingReason = "machine_unavailable"

// pendingReasonIDs maps the known pending codes to their catalog entries.
// Only these codes are shown in their own words.
var pendingReasonIDs = map[pendingReason]string{
	"machine_unavailable": "pendingreason.machine_unavailable",
}

// pendingReasonGeneric is shown for a code this version does not know, such
// as one from a newer daemon: the code and the producer's words are never
// shown or translated by guessing.
const pendingReasonGeneric = "pendingreason.unknown"

// pendingReasonText is the pending notice for code in language. A known code
// renders its catalog entry; any other code, the empty one included, renders
// the bounded generic notice. It takes no English text to classify. An empty
// language is English; any language other than en or ja is an error.
//
// It only renders: it reads no file, fetches nothing, and records or
// publishes nothing.
func pendingReasonText(code pendingReason, language string) (string, error) {
	language, err := textcatalog.ResolveLanguage("", language)
	if err != nil {
		return "", fmt.Errorf("pending reason: %w", err)
	}
	catalog, err := loadPendingReasons()
	if err != nil {
		// The embedded catalog is checked by tests; this is not reached.
		return "", fmt.Errorf("pending reason: %w", err)
	}
	id, ok := pendingReasonIDs[code]
	if !ok {
		id = pendingReasonGeneric
	}
	return catalog.Render(id, language, map[string]string{})
}

// pendingNotice renders coded notices in the thread's scope language.
// Legacy events retain their opaque reason, without classifying its prose.
func (f *FrontEnd) pendingNotice(scope string, d eventData) string {
	if d.ReasonCode == "" {
		return d.Reason
	}
	language, err := f.ScopeLanguage(scope)
	if err != nil {
		language = "en"
	}
	if text, err := pendingReasonText(pendingReason(d.ReasonCode), language); err == nil {
		return text
	}
	// The embedded catalog is checked by tests; this is not reached.
	return "An accepted machine action is waiting."
}
