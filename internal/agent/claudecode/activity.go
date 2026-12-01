package claudecode

import (
	"strings"

	"github.com/yousan/hataori/internal/activity"
)

// visibleActivity receives only parsed tool fields from this session's hook.
// Transcript paths, session environment, thinking and other hook metadata
// never become activity. Failure text is included only for failed tools.
func visibleActivity(p payload) string {
	if !activity.ToolAllowed(p.ToolName) {
		return "[authentication or cross-session activity omitted]"
	}
	if !activity.SafeArguments(p.ToolInput) {
		return "[sensitive tool activity omitted]"
	}
	var b strings.Builder
	if text := activity.JSON(p.ToolInput); text != "" {
		b.WriteString("arguments: " + text + "\n")
	}
	if p.Event != "PreToolUse" {
		if text := activity.JSON(p.ToolResponse); text != "" {
			b.WriteString("result: " + text + "\n")
		}
		if p.Event == "PostToolUseFailure" && p.Error != "" {
			b.WriteString("error: " + activity.Text(p.Error) + "\n")
		}
		b.WriteString("status: " + p.Event + "\n")
	}
	return activity.Text(b.String())
}
