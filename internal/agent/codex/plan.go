package codex

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yousan/hataori/internal/activity"
	"github.com/yousan/hataori/internal/agent"
)

func (c *codec) planUpdated(a *agent.Actions, raw json.RawMessage) {
	var p struct {
		ThreadID, TurnID string
		Plan             *[]struct{ Step, Status string }
	}
	if json.Unmarshal(raw, &p) != nil || p.Plan == nil || p.ThreadID != c.session || p.TurnID == "" || p.TurnID != c.nativeTurn {
		return
	}
	var b strings.Builder
	for _, item := range *p.Plan {
		mark := "[ ]"
		if item.Status == "completed" {
			mark = "[x]"
		} else if item.Status == "inProgress" || item.Status == "in_progress" {
			mark = "[~]"
		}
		fmt.Fprintf(&b, "- %s %s\n", mark, strings.Join(strings.Fields(activity.Text(item.Step)), " "))
	}
	c.emit(a, agent.Event{Kind: agent.PlanUpdated, Text: activity.Limit(strings.TrimSpace(b.String()), 1200)})
}
