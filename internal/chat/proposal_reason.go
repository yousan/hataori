package chat

import (
	"embed"
	"io/fs"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

//go:embed textcatalog/data/actionreason.json
var actionReasonFiles embed.FS

var loadActionReasons = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(actionReasonFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// proposalReasonIDs maps the reason codes of an approved proposal that
// failed (proposal_answered's reason_code), immediate or deferred, to their
// catalog entries. Only these codes are shown in their own words.
var proposalReasonIDs = map[string]string{
	"plugin_stopped":          "actionreason.proposal.plugin_stopped",
	"not_allowed":             "actionreason.proposal.not_allowed",
	"channel_disabled":        "actionreason.proposal.channel_disabled",
	"no_thread":               "actionreason.proposal.no_thread",
	"unknown_agent":           "actionreason.proposal.unknown_agent",
	"unknown_effort":          "actionreason.proposal.unknown_effort",
	"input_copies":            "actionreason.proposal.input_copies",
	"scope_machine_forbidden": "actionreason.proposal.scope_machine_forbidden",
	"machine_not_configured":  "actionreason.proposal.machine_not_configured",
	"machine_refused":         "actionreason.proposal.machine_refused",
	"supervisor_thread_open":  "actionreason.proposal.supervisor_thread_open",
	"no_input":                "actionreason.proposal.no_input",
	"deferred_changed":        "actionreason.proposal.deferred_changed",
}

// proposalReasonGeneric is shown for a reason without a known code, such
// as one stored before codes, or one from a newer daemon: the daemon's
// own words are never translated by guessing.
const proposalReasonGeneric = "actionreason.proposal.unknown"

// proposalReason is why an approved proposal failed, from its code and
// parameters, in the language of scope, the thread's: the line is a shared
// message posted in that scope's thread.
func (f *FrontEnd) proposalReason(scope string, d eventData) string {
	language, err := f.ScopeLanguage(scope)
	if err != nil {
		language = "en"
	}
	catalog, err := loadActionReasons()
	if err != nil {
		// The embedded catalog is checked by tests; this is not reached.
		return "the call was refused"
	}
	if id, ok := proposalReasonIDs[d.ReasonCode]; ok {
		params := d.ReasonParams
		if params == nil {
			params = map[string]string{}
		}
		if text, err := catalog.Render(id, language, params); err == nil {
			return text
		}
	}
	text, err := catalog.Render(proposalReasonGeneric, language, map[string]string{})
	if err != nil {
		return "the call was refused"
	}
	return text
}
