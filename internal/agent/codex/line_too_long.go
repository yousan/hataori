package codex

import "github.com/yousan/hataori/internal/agent"

// lineTooLongText tells a person why the conversation was not resumed.
const lineTooLongText = "The agent's answer to resuming the conversation was too long to read, so the conversation could not be resumed."

// LineTooLong ends a resumed session whose next line is too long to read
// while its answer to thread/resume is still to come (#2137). Between the
// app-server's answer to initialize and the thread's report, that answer is
// the one line whose size grows with the conversation (what else comes then
// is small status notifications), and the answer to a long thread holds its
// whole history when the app-server ignores excludeTurns. No later read gets
// past it, so the conversation is out of reach as when the app-server says it
// has no rollout. A session that starts a new thread, which never has a
// resume answer, gets no events, as does one past its start or already
// ended: the line could then be anything.
func (c *codec) LineTooLong() agent.Actions {
	c.mu.Lock()
	defer c.mu.Unlock()
	var a agent.Actions
	if c.spec.ResumeID == "" || !c.initialized || c.session != "" || c.ready || c.closed {
		return a
	}
	c.closed = true
	c.emit(&a, agent.Event{Kind: agent.SessionEnded, Reason: agent.CannotResume, Text: lineTooLongText})
	return a
}
