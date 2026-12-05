package codex

import (
	"encoding/json"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

// These tests reorder existing benign captures. Failure is exercised at the
// decoded transition: no failed-root wire capture exists in the repository.
func backgroundFixture1407(t *testing.T) (*codec, string, []byte, []byte, []byte) {
	t.Helper()
	c := NewCodec(agent.Spec{}, Options{}).(*codec)
	c.Open()
	var child string
	var activityEnd, childEnd, rootEnd []byte
	held := false
	for _, l := range replay(t, "subagent") {
		if l.Dir != "recv" {
			continue
		}
		var m struct {
			Method string `json:"method"`
			Params params `json:"params"`
		}
		if err := json.Unmarshal(l.Msg, &m); err != nil {
			t.Fatal(err)
		}
		if m.Params.Item.Type == "subAgentActivity" && m.Params.Item.Kind == "started" {
			child = m.Params.Item.AgentThreadID
		}
		if m.Params.Item.Type == "subAgentActivity" && m.Params.Item.Kind == "completed" {
			held = true
			if activityEnd == nil {
				activityEnd = l.Msg
			}
		}
		if m.Method == "turn/completed" {
			if m.Params.ThreadID == child {
				childEnd = l.Msg
			} else {
				rootEnd = l.Msg
			}
		}
		if !held {
			c.Decode(agent.Output, l.Msg)
		}
	}
	if child == "" || activityEnd == nil || childEnd == nil || rootEnd == nil {
		t.Fatal("missing captured lifecycle")
	}
	return c, child, activityEnd, childEnd, rootEnd
}

func childCommand1407(t *testing.T, child string) (start, end []byte) {
	t.Helper()
	for _, l := range replay(t, "command") {
		if l.Dir != "recv" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(l.Msg, &m); err != nil {
			t.Fatal(err)
		}
		p, _ := m["params"].(map[string]any)
		it, _ := p["item"].(map[string]any)
		if it["type"] != "commandExecution" {
			continue
		}
		// Only relocate the captured command's owning thread; not new wire evidence.
		p["threadId"] = child
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		switch m["method"] {
		case "item/started":
			start = b
		case "item/completed":
			end = b
		}
	}
	if start == nil || end == nil {
		t.Fatal("missing captured command")
	}
	return
}

func TestRootBackground1407(t *testing.T) {
	for _, status := range []string{"failed", "interrupted", "completed"} {
		t.Run(status, func(t *testing.T) {
			c, child, activityEnd, childEnd, rootEnd := backgroundFixture1407(t)
			start, end := childCommand1407(t, child)
			c.Decode(agent.Output, start)
			var a agent.Actions
			if status == "completed" {
				a = c.Decode(agent.Output, rootEnd)
			} else {
				// Schema/decoded-state control, not a fabricated captured failure.
				c.turnCompleted(&a, params{Turn: wireTurn{ID: c.turnID, Status: status}})
			}
			var ended *agent.Event
			for i, e := range a.Events {
				if e.Kind == agent.SubagentEnded || e.Kind == agent.ToolEnded && e.Parent == child {
					t.Fatalf("root ended child: %+v", e)
				}
				if e.Kind == agent.TurnEnded {
					ended = &a.Events[i]
				}
			}
			if ended == nil || ended.Background != 1 || !reflect.DeepEqual(ended.Subagents, []string{child}) {
				t.Fatalf("root end: %+v", ended)
			}
			if status == "failed" && (ended.Status != agent.Failed || ended.Reason != agent.APIError) {
				t.Fatal(*ended)
			}
			if status == "interrupted" && (ended.Status != agent.Interrupted || len(a.Write) != 1) {
				t.Fatal(a)
			}
			if status != "interrupted" && len(a.Write) != 0 {
				t.Fatalf("unsolicited recovery: %+v", a)
			}
			if c.subagents[child].Kind != agent.SubagentStarted {
				t.Fatal("child lost")
			}
			events := c.Decode(agent.Output, end).Events
			if len(events) != 1 || events[0].Kind != agent.ToolEnded || events[0].Parent != child {
				t.Fatal(events)
			}
			ends := 0
			for _, line := range [][]byte{activityEnd, childEnd, activityEnd, childEnd} {
				a := c.Decode(agent.Output, line)
				if len(a.Write) != 0 {
					t.Fatalf("child completion wrote input: %+v", a)
				}
				for _, e := range a.Events {
					if e.Kind == agent.TurnStarted || e.Kind == agent.TurnEnded {
						t.Fatalf("false root wake: %+v", e)
					}
					if e.Kind == agent.SubagentEnded {
						ends++
					}
				}
			}
			if ends != 1 || len(c.backgroundSubagents()) != 0 {
				t.Fatalf("ends %d, remaining %v", ends, c.backgroundSubagents())
			}
		})
	}
}

func TestChildTerminalBeforeRoot1407(t *testing.T) {
	c, child, _, childEnd, rootEnd := backgroundFixture1407(t)
	start, _ := childCommand1407(t, child)
	c.Decode(agent.Output, start)
	a := c.Decode(agent.Output, childEnd)
	if len(a.Events) != 2 || a.Events[0].Kind != agent.ToolEnded || a.Events[0].Parent != child || a.Events[1].Kind != agent.SubagentEnded {
		t.Fatal(a.Events)
	}
	for _, e := range c.Decode(agent.Output, rootEnd).Events {
		if e.Kind == agent.TurnEnded && (e.Background != 0 || len(e.Subagents) != 0) {
			t.Fatal(e)
		}
	}
}

func TestBackgroundReplayAndConcurrentRead1407(t *testing.T) {
	c, child, activityEnd, childEnd, rootEnd := backgroundFixture1407(t)
	// Rebuilding from retained output has the same children without emitting writes.
	again, againChild, _, _, againRoot := backgroundFixture1407(t)
	a, b := c.Decode(agent.Output, rootEnd), again.Decode(agent.Output, againRoot)
	if child != againChild || !reflect.DeepEqual(a, b) {
		t.Fatal("replay differs")
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			c.Tick(time.Time{})
		}
	}()
	go func() { defer wg.Done(); c.Decode(agent.Output, activityEnd); c.Decode(agent.Output, childEnd) }()
	wg.Wait()
	if len(c.backgroundSubagents()) != 0 {
		t.Fatal("child still running")
	}
}

// Reactivation has no matching runtime capture. Exercise decoded transitions
// after genuine initial child events, without writing a synthetic wire fixture.
func TestChildReactivation1407(t *testing.T) {
	for _, missedStart := range []bool{false, true} {
		t.Run(map[bool]string{false: "observed-first-start", true: "missed-first-start"}[missedStart], func(t *testing.T) {
			c, child, activityEnd, childEnd, _ := backgroundFixture1407(t)
			if missedStart {
				delete(c.childTurns, child)
			}
			c.Decode(agent.Output, childEnd)
			var a agent.Actions
			c.startChildTurn(&a, child, "next-benign-child-turn")
			if len(a.Events) != 1 || a.Events[0].Kind != agent.SubagentStarted {
				t.Fatal(a)
			}
			a = agent.Actions{}
			c.startChildTurn(&a, child, "next-benign-child-turn")
			if len(a.Events) != 0 {
				t.Fatal("duplicate start", a)
			}
			var old struct {
				Params params `json:"params"`
			}
			if err := json.Unmarshal(childEnd, &old); err != nil {
				t.Fatal(err)
			}
			c.startChildTurn(&a, child, old.Params.Turn.ID)
			if c.childTurns[child].current != "next-benign-child-turn" {
				t.Fatal("late terminal turn start replaced the active child")
			}
			c.completeChildTurn(&a, child, "unmatched-completed-child-turn")
			c.startChildTurn(&a, child, "unmatched-completed-child-turn")
			if len(a.Events) != 0 || c.childTurns[child].current != "next-benign-child-turn" {
				t.Fatal("unmatched terminal replay replaced active child", a)
			}
			start, _ := childCommand1407(t, child)
			c.Decode(agent.Output, start)
			for _, line := range [][]byte{activityEnd, childEnd} {
				a := c.Decode(agent.Output, line)
				if len(a.Events) != 0 || len(a.Write) != 0 {
					t.Fatal("stale completion released new child", a)
				}
			}
			a = agent.Actions{}
			c.turnCompleted(&a, params{Turn: wireTurn{ID: c.turnID, Status: "failed"}})
			for _, e := range a.Events {
				if e.Kind == agent.SubagentEnded || e.Kind == agent.ToolEnded && e.Parent == child {
					t.Fatal("reactivated child ended", e)
				}
				if e.Kind == agent.TurnEnded && (e.Background != 1 || !reflect.DeepEqual(e.Subagents, []string{child}) || e.Status != agent.Failed) {
					t.Fatal(e)
				}
			}
			a = agent.Actions{}
			c.completeChildTurn(&a, child, "next-benign-child-turn")
			if len(a.Events) != 2 || a.Events[0].Kind != agent.ToolEnded || a.Events[1].Kind != agent.SubagentEnded || len(a.Write) != 0 {
				t.Fatal(a)
			}
			a = agent.Actions{}
			c.startChildTurn(&a, child, "next-benign-child-turn")
			c.completeChildTurn(&a, child, "next-benign-child-turn")
			if len(a.Events) != 0 || len(c.backgroundSubagents()) != 0 {
				t.Fatal("duplicate lifecycle", a)
			}
		})
	}
}
