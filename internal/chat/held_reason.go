package chat

import "github.com/yousan/hataori/internal/chat/textcatalog"

// heldReasonIDs maps the reason codes of a refused machine action
// (machine_action's reason_code) to their catalog entries: a refused held
// action, and queued input or an answer that was withdrawn or no longer
// accepted. Only these codes are shown in their own words.
var heldReasonIDs = map[string]string{
	"unauthorized":        "actionreason.held.unauthorized",
	"not_open":            "actionreason.held.not_open",
	"changed":             "actionreason.held.changed",
	"unsafe":              "actionreason.held.unsafe",
	"answer_not_accepted": "actionreason.held.answer_not_accepted",
	"answer_withdrawn":    "actionreason.held.answer_withdrawn",
	"pending_withdrawn":   "actionreason.held.pending_withdrawn",
	"initial_withdrawn":   "actionreason.held.initial_withdrawn",
}

// heldReasonGeneric is shown for a refusal with a code the chat does not
// know, such as one from a newer daemon: the daemon's own words are never
// translated by guessing.
const heldReasonGeneric = "actionreason.held.unknown"

// heldRefusedNotice is the line that says a queued machine action was
// refused, in the language of scope, the thread's: the line is a shared
// message posted in that scope's thread.
func (f *FrontEnd) heldRefusedNotice(scope string, d eventData) string {
	catalog, err := loadActionReasons()
	if err == nil {
		language, err := f.ScopeLanguage(scope)
		if err != nil {
			language = "en"
		}
		reason := heldReason(catalog, language, d)
		if text, err := catalog.Render("actionreason.held.refused_notice", language, map[string]string{"reason": reason}); err == nil {
			return text
		}
	}
	// The embedded catalog is checked by tests; this is not reached.
	return "Queued machine action refused: " + d.Reason
}

// heldReason is why a queued action was refused, in language. A refusal
// without a code keeps its producer's words unchanged: refusals stored before
// codes, and any from a producer that gives none, are never translated by
// guessing. A code the chat does not know shows a
// generic reason.
func heldReason(catalog *textcatalog.Catalog, language string, d eventData) string {
	if d.ReasonCode == "" {
		return d.Reason
	}
	if id, ok := heldReasonIDs[d.ReasonCode]; ok {
		if text, err := catalog.Render(id, language, map[string]string{}); err == nil {
			return text
		}
	}
	text, err := catalog.Render(heldReasonGeneric, language, map[string]string{})
	if err != nil {
		return "the queued action was refused"
	}
	return text
}
