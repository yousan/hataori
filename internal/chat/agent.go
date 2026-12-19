package chat

import (
	"context"
	"fmt"
	"strconv"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

// agentCommand shows the agent of the worker thread it is used in, to the
// owner. Switching the agent is not part of it yet.
const agentCommand = "agent"

// notWorker answers the owner's /agent outside a worker thread, in English:
// the command catalog's command.agent.not_worker.
const notWorker = "This is no worker thread: /agent shows the agent of a hataori worker thread. Nothing was changed."

// agentShow answers the owner's /agent in a worker thread with the
// thread's current agent, model, effort and eligible alternatives. Anyone
// else's is ignored with one log line, as the owner's other actions are; outside a worker thread
// (a channel, a chat thread hataori does not know, a supervisor's thread)
// the owner is told so. It reads only: nothing changes. Each answer is in
// the language of the channel it is posted in, as /attach's.
func (f *FrontEnd) agentShow(ctx context.Context, c surface.Command) error {
	if !f.owner(c.Author) {
		f.ignored(c, "not the owner's")
		return nil
	}
	t, ok, err := f.threadHere(ctx, c.Conv)
	if err != nil {
		return err
	}
	language, err := f.ScopeLanguage(c.Conv.Channel)
	if err != nil {
		language = ""
	}
	if !ok || !isWorker(t) {
		return f.answer(ctx, c, agentNotWorkerText(language))
	}
	choices := agentChoicesUnavailableText(language)
	if f.AgentStatusChoices != nil {
		// Match threadHere's authenticated owner and visible scopes. The query
		// checks start authority, but only reads; it does not attempt a switch.
		caller := control.Caller{Principal: f.ownerPrincipal(), Scopes: f.scopesIn(c.Conv.Channel), May: control.OpRead | control.OpStart}
		names, err := f.AgentStatusChoices(ctx, caller, t.ID)
		if err == nil {
			if text, err := agentChoicesText(language, names, true); err == nil {
				choices = text
			}
		}
	}
	return f.answer(ctx, c, agentStatusText(language, t)+"\n\n"+choices)
}

func agentChoicesUnavailableText(language string) string {
	if language == "ja" {
		return "切り替え先のエージェント一覧は取得できません。"
	}
	return "The list of agents this thread can switch to is unavailable."
}

// isWorker reports whether t is a worker thread: an ordinary one, not a
// supervisor's. A daemon of before the kinds gives none; a confined thread
// is a supervisor's then too.
func isWorker(t control.ThreadInfo) bool {
	if t.Kind == "" {
		return !t.Confined
	}
	return t.Kind == control.KindOrdinary
}

// agentStatus shows a thread's agent, model and effort; an empty model or
// effort is the agent's default. It is the English of the command
// catalog's command.agent.status and command.agent.default.
func agentStatus(t control.ThreadInfo) string {
	orDefault := func(s string) string {
		if s == "" {
			return "the agent's default"
		}
		return s
	}
	return fmt.Sprintf("Thread #%d\nAgent: %s\nModel: %s\nEffort: %s", t.ID, t.Agent, orDefault(t.Model), orDefault(t.Effort))
}

// agentNotWorkerText is notWorker in language; English when language is
// empty or the embedded catalog cannot render it.
func agentNotWorkerText(language string) string {
	if language == "" {
		return notWorker
	}
	catalog, err := loadCommandText()
	if err != nil {
		return notWorker
	}
	text, err := catalog.Render("command.agent.not_worker", language, nil)
	if err != nil {
		return notWorker
	}
	return text
}

// agentStatusText is agentStatus in language; English when language is
// empty or the embedded catalog cannot render it. The agent, model and
// effort are inserted literally, never evaluated.
func agentStatusText(language string, t control.ThreadInfo) string {
	english := agentStatus(t)
	if language == "" {
		return english
	}
	catalog, err := loadCommandText()
	if err != nil {
		return english
	}
	def, err := catalog.Render("command.agent.default", language, nil)
	if err != nil {
		return english
	}
	orDefault := func(s string) string {
		if s == "" {
			return def
		}
		return s
	}
	text, err := catalog.Render("command.agent.status", language, map[string]string{
		"thread": strconv.FormatInt(int64(t.ID), 10),
		"agent":  t.Agent,
		"model":  orDefault(t.Model),
		"effort": orDefault(t.Effort),
	})
	if err != nil {
		return english
	}
	return text
}
