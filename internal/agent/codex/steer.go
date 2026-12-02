package codex

import (
	"strings"

	"github.com/yousan/hataori/internal/agent"
)

// flushSteers writes queued inputs into a known, reported running turn.
func (c *codec) flushSteers(a *agent.Actions) bool {
	if !c.ready || c.closed || c.steerBlocked || !c.running || c.turnID == "" || !c.started {
		return false
	}
	for _, s := range c.sent {
		if !s.steer && !s.input.Written {
			return false
		}
	}
	for len(c.queue) > 0 {
		in := c.queue[0]
		if in.IdleOnly {
			return false
		}
		c.queue = c.queue[1:]
		id := c.write(a, "turn/steer", map[string]any{"threadId": c.session, "expectedTurnId": c.turnID, "input": []any{c.textInput(in.Text)}}, true)
		if a.InputCommands == nil {
			a.InputCommands = map[string][][]byte{}
		}
		a.InputCommands[in.ID] = [][]byte{append([]byte(nil), a.Write[len(a.Write)-1]...)}
		a.Inputs = append(a.Inputs, in.ID)
		c.sent = append(c.sent, &pendingInput{input: in, request: id, steer: true})
	}
	return true
}

// inputSteerAccepted reports a successfully delivered input.
func (c *codec) inputSteerAccepted(a *agent.Actions, id int) {
	if s := c.writtenRecovery[id]; s != nil {
		s.conflict = s.conflict || s.refused
		s.accepted = true
		return
	}
	for i, s := range c.sent {
		if s.steer && s.request == id {
			c.emit(a, agent.Event{Kind: agent.InputTaken, Input: s.input.ID})
			c.sent = append(c.sent[:i], c.sent[i+1:]...)
			c.requeueRefusedSteers()
			return
		}
	}
}

// inputSteerFailed queues a refused input for a later turn.
func (c *codec) inputSteerFailed(a *agent.Actions, id int) {
	if s := c.writtenRecovery[id]; s != nil {
		s.conflict = s.conflict || s.accepted
		s.refused = true
		return
	}
	for _, s := range c.sent {
		if s.steer && s.request == id {
			c.steerBlocked = c.running
			s.refused = true
			c.requeueRefusedSteers()
			return
		}
	}
}

// requeueRefusedSteers waits for outstanding replies so response order cannot
// reorder refused inputs. The sent slice retains their original arrival order.
func (c *codec) requeueRefusedSteers() {
	for _, s := range c.sent {
		if s.steer && !s.refused {
			return
		}
	}
	var refused []agent.Input
	remaining := c.sent[:0]
	for _, s := range c.sent {
		if s.refused {
			in := s.input
			in.Written, in.Command, in.WrittenText = false, nil, nil
			refused = append(refused, in)
		} else {
			remaining = append(remaining, s)
		}
	}
	c.sent = remaining
	if len(refused) > 0 {
		c.queue = append(refused, c.queue...)
	}
}

// matchWrittenSteer recognizes a previously written input after restart.
func (c *codec) matchWrittenSteer(a *agent.Actions, p params) {
	var parts []string
	for _, v := range p.Item.Content {
		parts = append(parts, v.Text)
	}
	for i, s := range c.sent {
		if !s.input.IdleOnly && len(s.input.Command) == 0 && s.input.Written && normalize(c.inputText(s.input.Text)) == normalize(strings.Join(parts, "")) {
			c.emit(a, agent.Event{Kind: agent.InputTaken, Input: s.input.ID})
			c.sent = append(c.sent[:i], c.sent[i+1:]...)
			return
		}
	}
}
