package claudecode

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/yousan/hataori/internal/activity"
	"github.com/yousan/hataori/internal/agent"
)

// Native tool names, arguments and checklist statuses are interpreted here,
// before the shared session/chat layers receive normalized presentation.
func (c *codec) toolEvents(kind agent.Kind, p payload) Actions {
	e := agent.Event{Kind: kind, ID: p.ToolUseID, Tool: p.ToolName, Parent: p.AgentID, Activity: visibleActivity(p)}
	if kind == agent.ToolStarted {
		e.Summary = toolSummary(c.spec.Dir, p)
	}
	a := c.events(e)
	if p.ToolName == "TodoWrite" && p.AgentID == "" {
		// A withheld checklist clears the plan: keeping the earlier one
		// would show a stale plan as the current one.
		if !activity.SafeArguments(p.ToolInput) {
			a.Events = append(a.Events, agent.Event{Kind: agent.PlanUpdated})
		} else if plan, ok := todoPlan(p.ToolInput); ok {
			a.Events = append(a.Events, agent.Event{Kind: agent.PlanUpdated, Text: plan})
		}
	}
	return a
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(activity.Limit(strings.Join(strings.Fields(activity.Text(s)), " "), 180)), " ")
}

func toolSummary(workspace string, p payload) string {
	name := oneLine(p.ToolName)
	if !activity.ToolAllowed(p.ToolName) || !activity.SafeArguments(p.ToolInput) {
		return name
	}
	var args struct {
		Command  string `json:"command"`
		FilePath string `json:"file_path"`
	}
	if json.Unmarshal(p.ToolInput, &args) != nil {
		return name
	}
	switch p.ToolName {
	case "Bash":
		words := strings.Fields(args.Command)
		if len(words) > 2 {
			words = words[:2]
		}
		if len(words) > 0 {
			return oneLine(name + ": " + strings.Join(words, " "))
		}
	case "Read", "Edit", "Write", "MultiEdit":
		path := args.FilePath
		if path == "" {
			break
		}
		if filepath.IsAbs(path) {
			if workspace == "" {
				break
			}
			var err error
			path, err = filepath.Rel(workspace, path)
			if err != nil {
				break
			}
		}
		path = filepath.Clean(path)
		if !filepath.IsLocal(path) {
			break
		}
		return oneLine(name + ": " + filepath.ToSlash(path))
	}
	return name
}

func todoPlan(raw json.RawMessage) (string, bool) {
	var v struct {
		Todos *[]struct{ Content, Status string }
	}
	if json.Unmarshal(raw, &v) != nil || v.Todos == nil {
		return "", false
	}
	var b strings.Builder
	for _, t := range *v.Todos {
		mark := "[ ]"
		if t.Status == "completed" {
			mark = "[x]"
		} else if t.Status == "in_progress" {
			mark = "[~]"
		}
		fmt.Fprintf(&b, "- %s %s\n", mark, oneLine(t.Content))
	}
	return activity.Limit(strings.TrimSpace(b.String()), 1200), true
}
