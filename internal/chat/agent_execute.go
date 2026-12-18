package chat

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"strconv"
	"strings"
	"sync"

	"github.com/yousan/hataori/internal/chat/textcatalog"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface"
)

// The owner's /agent with options switches the worker thread it is used in
// to another agent (#2401), through the core's SwitchAgent: the thread
// keeps its workspace, and its next session starts on the agent with the
// thread's handoff as its first input. Without options /agent shows the
// thread's agent (agentShow), as before.
//
// This is the idle-only part of #2162. A switch is made only while the
// thread is idle or asleep: the core refuses a thread with a running turn
// or anything else in flight as busy, and the owner is told that /agent
// does not wait for the turn yet. Nothing is queued, and the turn is never
// interrupted. Switching once the running turn ends, and the text-trigger
// form of /agent, are the parent's.
//
// A switch made posts nothing more for the command: the thread shows the
// existing switched-agent line of its session_replaced event, and the
// command's own transient response is dismissed. Every refusal is
// answered in place, in the channel's language, as the other /agent
// answers are.

//go:embed textcatalog/data/agentexecute.json
var agentExecuteTextFiles embed.FS

var loadAgentExecuteText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(agentExecuteTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

// agentSwitchKeyPrefix starts the key of the SwitchAgent call a /agent
// command makes. The rest is the command's own safe-to-repeat id, so the
// same command delivered again switches once.
const agentSwitchKeyPrefix = "agent:"

// agentSwitchKey is the SwitchAgent key of command c.
func agentSwitchKey(c surface.Command) string { return agentSwitchKeyPrefix + c.ID }

// agentAnsweredKey is the key under which a command's own answer is
// recorded. The core remembers a switch that was made, but a refusal leaves
// nothing: delivered again after the thread went idle, the same command
// would switch it, after the owner was told that nothing was switched or
// queued. A command with an answer of its own is final, so it is not sent
// to the core again, and the answer stays the only word on it.
func agentAnsweredKey(c surface.Command) string { return "agent-answered:" + c.ID }

// agentAnswered reports whether command c was answered by agentRefuse.
func (f *FrontEnd) agentAnswered(ctx context.Context, c surface.Command) (bool, error) {
	var n int
	err := f.Outbox.Store.DB.QueryRowContext(ctx, `SELECT count(*) FROM chat_notices WHERE client = ? AND channel = ? AND message = ?`,
		f.Name, c.Conv.Channel, agentAnsweredKey(c)).Scan(&n)
	return n > 0, err
}

// agentRefuse answers command c in place with text and makes that final: c
// delivered again switches nothing and dismisses nothing. The mark is
// forgotten when the answer could not be given, so that a delivery
// again can give it.
func (f *FrontEnd) agentRefuse(ctx context.Context, c surface.Command, text string) error {
	if _, err := f.once(ctx, c.Conv.Channel, agentAnsweredKey(c), true); err != nil {
		return err
	}
	err := f.answer(ctx, c, text)
	if err != nil {
		f.once(ctx, c.Conv.Channel, agentAnsweredKey(c), false)
	}
	return err
}

// agentExecute handles /agent: without options it is agentShow, unchanged;
// with them it is agentSwitch.
func (f *FrontEnd) agentExecute(ctx context.Context, c surface.Command) error {
	if len(c.Args) == 0 {
		return f.agentShow(ctx, c)
	}
	return f.agentSwitch(ctx, c)
}

// agentSwitch switches the worker thread c is used in to the agent, model
// and effort c's options give. Only the owner's command does anything:
// anyone else's is ignored with one log line, as agentShow does. Options
// that do not decode, a conversation that is no worker thread, and each
// refusal of the core are answered in place and switch nothing.
func (f *FrontEnd) agentSwitch(ctx context.Context, c surface.Command) error {
	if !f.owner(c.Author) {
		f.ignored(c, "not the owner's")
		return nil
	}
	if done, err := f.agentAnswered(ctx, c); err != nil || done {
		return err // answered before: the answer stands, nothing is switched or dismissed now
	}
	language, err := f.ScopeLanguage(c.Conv.Channel)
	if err != nil {
		language = ""
	}
	intent, err := agentNamedArgs(c.Args)
	if err != nil {
		f.Log.Warn("agent: options refused", "channel", c.Conv.Channel, "id", c.ID, "err", err)
		return f.answer(ctx, c, agentExecuteText(language, agentExecuteInvalid, nil))
	}
	if intent.Status {
		// Defensive: agentExecute sends a command with no options to
		// agentShow and agentNamedArgs refuses blank values, so no native
		// option set decodes to none. Options that did would ask for the
		// status, as no options do.
		return f.agentShow(ctx, c)
	}
	t, ok, err := f.threadHere(ctx, c.Conv)
	if err != nil {
		return err
	}
	if !ok || !isWorker(t) {
		return f.answer(ctx, c, agentNotWorkerText(language))
	}
	api := f.API(control.Caller{Webhook: c.Author.Kind == surface.Webhook, From: f.from(c.Author), Scopes: f.scopesIn(c.Conv.Channel),
		May: control.OpRead | control.OpStart})
	sid, err := api.SwitchAgent(ctx, control.SwitchAgentRequest{ID: t.ID, Key: agentSwitchKey(c),
		Agent: intent.Agent, Model: intent.Model, Effort: intent.Effort})
	thread := strconv.FormatInt(int64(t.ID), 10)
	switch {
	case err != nil && sid != 0:
		// The switch was recorded, so the thread shows its switched-agent
		// line; only starting the new session's agent failed.
		f.Log.Error("agent: switched, but the new agent did not start", "thread", int64(t.ID), "session", sid,
			"agent", intent.Agent, "err", err)
		return f.agentRefuse(ctx, c, agentExecuteText(language, agentExecuteNotStarted,
			map[string]string{"agent": intent.Agent, "thread": thread}))
	case err == nil:
		return f.agentSwitched(ctx, c)
	case errors.Is(err, control.ErrForbidden):
		return nil // the core logged it; nothing is shown
	case errors.Is(err, core.ErrBusy):
		return f.agentRefuse(ctx, c, agentExecuteText(language, agentExecuteBusy, map[string]string{"thread": thread}))
	case errors.Is(err, control.ErrUnknownAgent):
		return f.agentRefuse(ctx, c, agentExecuteText(language, agentExecuteUnknownAgent,
			map[string]string{"agent": intent.Agent, "thread": thread}))
	case errors.Is(err, control.ErrUnknownEffort):
		return f.agentRefuse(ctx, c, agentExecuteText(language, agentExecuteUnknownEffort,
			map[string]string{"effort": intent.Effort, "efforts": strings.Join(Efforts, ", ")}))
	case errors.Is(err, session.ErrRefused):
		f.Log.Warn("agent: switch refused", "thread", int64(t.ID), "agent", intent.Agent, "err", err)
		return f.agentRefuse(ctx, c, agentExecuteText(language, agentExecuteRefused,
			map[string]string{"agent": intent.Agent, "thread": thread}))
	}
	f.agentRefuse(ctx, c, agentExecuteText(language, agentExecuteError, nil))
	return err
}

// agentSwitched ends a command whose switch was made: the thread's
// switched-agent line is the only notice of it, so the command's transient
// response is dismissed where the surface can, and nothing else is posted.
func (f *FrontEnd) agentSwitched(ctx context.Context, c surface.Command) error {
	if d, ok := f.Driver.(surface.CommandFinisher); ok && c.Reply != nil {
		return d.FinishCommand(ctx, *c.Reply)
	}
	return nil
}

// The answers of a /agent switch that was not made, and of one made whose
// new agent did not start.
type agentExecuteLine string

const (
	agentExecuteInvalid       agentExecuteLine = "agentexecute.invalid"
	agentExecuteBusy          agentExecuteLine = "agentexecute.busy"
	agentExecuteUnknownAgent  agentExecuteLine = "agentexecute.unknown_agent"
	agentExecuteUnknownEffort agentExecuteLine = "agentexecute.unknown_effort"
	agentExecuteRefused       agentExecuteLine = "agentexecute.refused"
	agentExecuteError         agentExecuteLine = "agentexecute.error"
	agentExecuteNotStarted    agentExecuteLine = "agentexecute.not_started"
)

// agentExecuteText renders line in language, English when language is empty
// or the catalog cannot render it. Values are inserted literally.
func agentExecuteText(language string, line agentExecuteLine, params map[string]string) string {
	if params == nil {
		params = map[string]string{}
	}
	catalog, err := loadAgentExecuteText()
	if err != nil {
		return agentExecuteEnglish(line, params)
	}
	if language == "" {
		language = "en"
	}
	text, err := catalog.Render(string(line), language, params)
	if err != nil {
		if language != "en" {
			if text, err = catalog.Render(string(line), "en", params); err == nil {
				return text
			}
		}
		return agentExecuteEnglish(line, params)
	}
	return text
}

// agentExecuteEnglish is the last resort when the embedded catalog cannot
// be read: one line that still says whether the thread was switched.
func agentExecuteEnglish(line agentExecuteLine, params map[string]string) string {
	switch line {
	case agentExecuteBusy:
		return "Thread #" + params["thread"] + " is busy: /agent switches only an idle thread for now. Nothing was switched or queued."
	case agentExecuteNotStarted:
		return "Thread #" + params["thread"] + " switched to " + params["agent"] + ", but its agent did not start."
	}
	return "Nothing was switched."
}
