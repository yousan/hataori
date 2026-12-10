package chat

import (
	"context"
	"fmt"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/surface"
)

// agentCommand shows the agent of the worker thread it is used in, to the
// owner. Switching the agent is not part of it yet.
const agentCommand = "agent"

// notWorker answers the owner's /agent outside a worker thread.
const notWorker = "This is no worker thread: /agent shows the agent of a hataori worker thread. Nothing was changed."

// agentShow answers the owner's /agent in a worker thread with the
// thread's current agent, model and effort. Anyone else's is ignored with
// one log line, as the owner's other actions are; outside a worker thread
// (a channel, a chat thread hataori does not know, a supervisor's thread)
// the owner is told so. It reads only: nothing changes.
func (f *FrontEnd) agentShow(ctx context.Context, c surface.Command) error {
	if !f.owner(c.Author) {
		f.ignored(c, "not the owner's")
		return nil
	}
	t, ok, err := f.threadHere(ctx, c.Conv)
	if err != nil {
		return err
	}
	if !ok || !isWorker(t) {
		return f.answer(ctx, c, notWorker)
	}
	return f.answer(ctx, c, agentStatus(t))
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
// effort is the agent's default.
func agentStatus(t control.ThreadInfo) string {
	orDefault := func(s string) string {
		if s == "" {
			return "the agent's default"
		}
		return s
	}
	return fmt.Sprintf("Thread #%d\nAgent: %s\nModel: %s\nEffort: %s", t.ID, t.Agent, orDefault(t.Model), orDefault(t.Effort))
}
