package chat

import (
	"embed"
	"io/fs"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/control"
)

//go:embed textcatalog/data/reopenreason.json textcatalog/data/thread.json
var reopenReasonFiles embed.FS

var loadReopenReasons = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(reopenReasonFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// reopenReasonIDs maps the codes of a refused reopen
// (control.ReopenRefused's Code) to their catalog entries. Only these codes
// are shown in their own words.
var reopenReasonIDs = map[string]string{
	"not_closed":             "reopenreason.not_closed",
	"taken_in_removed":       "reopenreason.taken_in_removed",
	"lookup":                 "reopenreason.lookup",
	"other_supervisor":       "reopenreason.other_supervisor",
	"never_started":          "reopenreason.never_started",
	"not_a_directory":        "reopenreason.not_a_directory",
	"changed":                "reopenreason.changed",
	"trash_entry_unknown":    "reopenreason.trash_entry_unknown",
	"restore_failed":         "reopenreason.restore_failed",
	"remake_failed":          "reopenreason.remake_failed",
	"personal_gone":          "reopenreason.personal_gone",
	"no_repository":          "reopenreason.no_repository",
	"no_remake":              "reopenreason.no_remake",
	"occupied":               "reopenreason.occupied",
	"unreadable":             "reopenreason.unreadable",
	"worker_not_closed":      "reopenreason.worker_not_closed",
	"worker_unsupported":     "reopenreason.worker_unsupported",
	"worker_recovery_failed": "reopenreason.worker_recovery_failed",
}

// reopenReasonGeneric is shown for a refusal without a known code, such as
// one from an older or newer core: its English words are never translated
// by guessing.
const reopenReasonGeneric = "reopenreason.unknown"

// reopenRefusedFallback is the line when the embedded catalog cannot be
// read, which its tests rule out.
const reopenRefusedFallback = "Not reopened: the reason is not one this version can show"

// reopenRefusedText is the line that answers a press of the Reopen button
// the core refused, in the language of scope, the thread's.
func (f *FrontEnd) reopenRefusedText(scope string, refusal *control.ReopenRefused) string {
	language, err := f.ScopeLanguage(scope)
	if err != nil {
		language = "en"
	}
	catalog, err := loadReopenReasons()
	if err != nil {
		return reopenRefusedFallback
	}
	reason, shown := "", false
	if id, ok := reopenReasonIDs[refusal.Code]; ok {
		params := refusal.Params
		if params == nil {
			params = map[string]string{}
		}
		// Parameters other than the entry's, as from another version,
		// are refused by Render: the generic reason is shown instead.
		reason, err = catalog.Render(id, language, params)
		shown = err == nil
	}
	if !shown {
		if reason, err = catalog.Render(reopenReasonGeneric, language, map[string]string{}); err != nil {
			return reopenRefusedFallback
		}
	}
	text, err := catalog.Render("thread.reopen.refused", language, map[string]string{"reason": reason})
	if err != nil {
		return reopenRefusedFallback
	}
	return text
}
