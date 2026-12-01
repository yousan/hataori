package codex

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/yousan/hataori/internal/activity"
)

// visibleActivity selects tool UI fields only. Never serialize a provider
// envelope: it can hold auth, private metadata and hidden model content.
func visibleActivity(line []byte, name string) string {
	if !activity.ToolAllowed(name) {
		return "[authentication or cross-session activity omitted]"
	}
	var envelope struct {
		Params struct {
			Item map[string]json.RawMessage `json:"item"`
		} `json:"params"`
	}
	if json.Unmarshal(line, &envelope) != nil {
		return ""
	}
	item := envelope.Params.Item
	var typ string
	json.Unmarshal(item["type"], &typ)
	var fields []string
	switch typ {
	case "commandExecution":
		fields = []string{"command", "status", "aggregatedOutput", "exitCode"}
	case "fileChange":
		fields = []string{"changes", "status"}
	case "mcpToolCall":
		fields = []string{"arguments", "status", "result", "error"}
	case "webSearch":
		fields = []string{"query", "action", "results"}
	case "collabAgentToolCall":
		fields = []string{"tool", "prompt", "receiverThreadIds", "status", "agentsStates"}
	case "sleep":
		fields = []string{"status"}
	default:
		return ""
	}
	for _, key := range []string{"command", "arguments", "changes", "prompt"} {
		if !activity.SafeArguments(item[key]) {
			return "[sensitive tool activity omitted]"
		}
	}
	var b strings.Builder
	for _, key := range fields {
		if text := activity.JSON(item[key]); text != "" {
			fmt.Fprintf(&b, "%s: %s\n", key, text)
		}
	}
	return activity.Text(b.String())
}
