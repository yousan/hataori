package codex

import (
	"path"

	"github.com/yousan/hataori/internal/agent"
)

// toolState tracks tool and subagent lifecycles in start order.
type toolState struct {
	tools      map[string]agent.Event // lifecycle metadata only; activity is never cached
	toolOrder  []string
	subagents  map[string]agent.Event
	subOrder   []string
	childTurns map[string]*childTurns
}

// childTurns distinguishes a child's later turns from duplicate terminal
// notifications. Parent activity notifications carry no child turn identity.
type childTurns struct {
	current    string
	seen       map[string]bool
	nativeOnly bool
}

func (c *codec) childTurnState(id string) *childTurns {
	if c.childTurns == nil {
		c.childTurns = make(map[string]*childTurns)
	}
	state := c.childTurns[id]
	if state == nil {
		state = &childTurns{seen: make(map[string]bool)}
		c.childTurns[id] = state
	}
	return state
}

func (c *codec) startChildTurn(a *agent.Actions, id, turn string) {
	if turn == "" {
		return
	}
	state := c.childTurnState(id)
	if state.seen[turn] {
		return
	}
	state.seen[turn] = true
	state.current = turn
	state.nativeOnly = state.nativeOnly || len(state.seen) > 1
	if e := c.subagents[id]; e.Kind == agent.SubagentEnded {
		state.nativeOnly = true
		e.Kind = agent.SubagentStarted
		c.subagents[id] = e
		c.emit(a, e)
	}
}

func (c *codec) completeChildTurn(a *agent.Actions, id, turn string) {
	if turn == "" {
		return
	}
	state := c.childTurnState(id)
	// Retained output may omit a start. Remember every observed terminal
	// identity so its delayed start cannot replace newer active work.
	state.seen[turn] = true
	state.nativeOnly = state.nativeOnly || len(state.seen) > 1
	if state.current == "" {
		state.current = turn
	}
	if state.current != turn {
		return
	}
	c.endSubagent(a, id)
}

// startSubagent reports a subagent once.
func (c *codec) startSubagent(a *agent.Actions, id, name string) {
	if id == "" {
		return
	}
	if c.subagents == nil {
		c.subagents = map[string]agent.Event{}
	}
	if _, ok := c.subagents[id]; ok {
		return
	}
	e := agent.Event{Kind: agent.SubagentStarted, ID: id, Tool: name}
	c.subagents[id] = e
	c.subOrder = append(c.subOrder, id)
	c.emit(a, e)
}

// endSubagent ends a previously reported subagent once.
func (c *codec) endSubagent(a *agent.Actions, id string) {
	e, ok := c.subagents[id]
	if !ok || e.Kind == agent.SubagentEnded {
		return
	}
	e.Kind = agent.SubagentEnded
	c.subagents[id] = e
	c.endThreadTools(a, id)
	c.emit(a, e)
}

// backgroundSubagents returns only children with no observed terminal event.
// A root turn ending is not evidence that its children have stopped.
func (c *codec) backgroundSubagents() []string {
	var ids []string
	for _, id := range c.subOrder {
		if c.subagents[id].Kind == agent.SubagentStarted {
			ids = append(ids, id)
		}
	}
	return ids
}

// failedTurn is the end of a turn whose input failed before the turn ran: it
// was rejected, refused or not delivered. The children that earlier turns left
// running are still running, so the end lists them as every turn end does.
func (c *codec) failedTurn(input string, reason agent.Reason) agent.Event {
	children := c.backgroundSubagents()
	return agent.Event{Kind: agent.TurnEnded, Input: input, Status: agent.Failed, Reason: reason, Background: len(children), Subagents: children}
}

// toolItem handles tool and subagent activity items.
func (c *codec) toolItem(a *agent.Actions, p params, method string, line []byte) bool {
	it := p.Item
	if it.Type == "subAgentActivity" {
		_, known := c.subagents[it.AgentThreadID]
		if it.Kind == "started" && !known && !c.started && p.ThreadID == c.session {
			c.reportStart(a, agent.ByAgent, -1)
		}
		name := path.Base(it.AgentPath)
		if name == "." || name == "/" {
			name = "subagent"
		}
		if it.Kind == "started" {
			c.startSubagent(a, it.AgentThreadID, name)
		} else if it.Kind == "completed" {
			// After reactivation, only the native child's turn/completed
			// identifies which turn ended. A late parent activity may belong
			// to an older turn; it cannot end the new work.
			if state := c.childTurns[it.AgentThreadID]; state == nil || !state.nativeOnly {
				c.endSubagent(a, it.AgentThreadID)
			}
		}
		return true
	}
	var name string
	switch it.Type {
	case "commandExecution":
		name = "shell"
	case "fileChange":
		name = "apply_patch"
	case "mcpToolCall":
		name = it.Server + "/" + it.Tool
	case "webSearch":
		name = "web_search"
	case "collabAgentToolCall":
		name = it.Tool
	case "sleep":
		name = "sleep"
	default:
		return false
	}
	if method == "item/completed" && c.tools[it.ID].Kind == agent.ToolEnded {
		return true
	}
	if method == "item/completed" && !c.running && p.ThreadID == c.session {
		return true
	}
	if !c.started && p.ThreadID == c.session {
		c.reportStart(a, agent.ByAgent, -1)
	}
	if c.tools == nil {
		c.tools = map[string]agent.Event{}
	}
	if method == "item/started" {
		if _, ok := c.tools[it.ID]; !ok && it.ID != "" {
			parent := ""
			if p.ThreadID != c.session {
				parent = p.ThreadID
			}
			e := agent.Event{Kind: agent.ToolStarted, ID: it.ID, Tool: name, Parent: parent}
			c.tools[it.ID] = e
			c.toolOrder = append(c.toolOrder, it.ID)
			e.Activity = visibleActivity(line, name)
			c.emit(a, e)
		}
	} else {
		// A completion without a seen start does not create a tool event.
		if e, ok := c.tools[it.ID]; ok && e.Kind == agent.ToolStarted {
			e.Kind = agent.ToolEnded
			c.tools[it.ID] = e
			e.Activity = visibleActivity(line, name)
			c.emit(a, e)
		}
		if it.Type == "collabAgentToolCall" && it.Tool == "spawnAgent" {
			for _, id := range it.ReceiverThreadIDs {
				c.startSubagent(a, id, "subagent")
			}
		}
	}
	return true
}

// endTools closes only the root's tools. Children have their own lifecycle.
func (c *codec) endTools(a *agent.Actions) {
	c.endThreadTools(a, "")
}

// endThreadTools closes tools owned by the thread whose turn ended.
func (c *codec) endThreadTools(a *agent.Actions, parent string) {
	var remaining []string
	for _, id := range c.toolOrder {
		e := c.tools[id]
		if e.Parent != parent {
			remaining = append(remaining, id)
			continue
		}
		if e.Kind == agent.ToolStarted {
			e.Kind = agent.ToolEnded
			c.tools[id] = e
			e.Activity = "[no tool completion reported before turn ended]"
			c.emit(a, e)
		}
	}
	c.toolOrder = remaining
}
