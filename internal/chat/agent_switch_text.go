package chat

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
)

//go:embed textcatalog/data/agentswitch.json
var agentSwitchTextFiles embed.FS

var loadAgentSwitchText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(agentSwitchTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// agentSwitchLine is the kind of line a worker thread posts about moving
// to another agent.
type agentSwitchLine string

const (
	// agentSwitchSwitched: the thread switched to the requested agent.
	agentSwitchSwitched agentSwitchLine = "switched"
	// agentSwitchMoved: the thread moved to the agent because its own
	// agent's usage window is used up.
	agentSwitchMoved agentSwitchLine = "moved"
	// agentSwitchPending: the thread will switch to the agent when the
	// current turn ends.
	agentSwitchPending agentSwitchLine = "pending"
	// agentSwitchNotApplied: a pending switch to the agent was not applied,
	// for the line's reason code.
	agentSwitchNotApplied agentSwitchLine = "not_applied"
)

var agentSwitchLineIDs = map[agentSwitchLine]string{
	agentSwitchSwitched:   "agentswitch.switched",
	agentSwitchMoved:      "agentswitch.moved",
	agentSwitchPending:    "agentswitch.pending",
	agentSwitchNotApplied: "agentswitch.not_applied",
}

// Reason codes of a pending switch that was not applied.
const (
	agentSwitchNotConfigured = "agent_not_configured"
	agentSwitchUnavailable   = "agent_unavailable"
	agentSwitchNotAllowed    = "not_allowed"
)

var agentSwitchReasonIDs = map[string]string{
	agentSwitchNotConfigured: "agentswitch.reason_not_configured",
	agentSwitchUnavailable:   "agentswitch.reason_unavailable",
	agentSwitchNotAllowed:    "agentswitch.reason_not_allowed",
}

// agentSwitchReasonGeneric is shown for a reason code this version does not
// know: the reason is never guessed.
const agentSwitchReasonGeneric = "agentswitch.reason_unknown"

// agentSwitchText composes a worker thread's agent-switch line in the
// explicit language. The agent name is inserted literally. reason is used
// only by agentSwitchNotApplied; the other kinds ignore it. Language
// selection and delivery belong to the caller.
func agentSwitchText(language string, kind agentSwitchLine, agent, reason string) (string, error) {
	id, ok := agentSwitchLineIDs[kind]
	if !ok {
		return "", fmt.Errorf("unknown agent switch line %q", kind)
	}
	catalog, err := loadAgentSwitchText()
	if err != nil {
		return "", err
	}
	params := map[string]string{"agent": agent}
	if kind == agentSwitchNotApplied {
		reasonID, known := agentSwitchReasonIDs[reason]
		if !known {
			reasonID = agentSwitchReasonGeneric
		}
		text, err := catalog.Render(reasonID, language, map[string]string{})
		if err != nil {
			return "", err
		}
		params["reason"] = text
	}
	return catalog.Render(id, language, params)
}

// agentSwitchedLine renders an agent switch in the scope's language. A recorded
// worker fallback move keeps its usage-window line; other switches name the
// requested agent. Other replacement reasons keep their existing line.
func (f *FrontEnd) agentSwitchedLine(ctx context.Context, e control.Event) (string, bool, error) {
	var d struct {
		NewSession int64  `json:"new_session"`
		Reason     string `json:"reason"`
		Agent      string `json:"agent"`
	}
	if json.Unmarshal(e.Data, &d) != nil || d.Reason != core.ReasonAgentSwitched || d.NewSession == 0 || e.Thread == 0 {
		return "", false, nil
	}
	sid, ok, err := core.WorkerFallbackMove(ctx, f.Outbox.Store.DB, e.Scope, e.Thread)
	if err != nil {
		return "", false, err
	}
	kind := agentSwitchSwitched
	if ok && sid == d.NewSession {
		kind = agentSwitchMoved
	}
	language, err := f.ScopeLanguage(e.Scope)
	if err != nil {
		language = "en"
	}
	text, err := agentSwitchText(language, kind, d.Agent, "")
	if err != nil {
		return "", false, err
	}
	return text, true, nil
}
