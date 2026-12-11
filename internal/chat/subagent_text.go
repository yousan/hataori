package chat

import (
	"embed"
	"fmt"
	"io/fs"
	"strconv"
	"sync"
	"time"

	"github.com/yousan/hataori/internal/chat/textcatalog"
)

// Keep this loader separate from the other activity notices. Reader wiring and
// scope language selection remain part of the parent integration (#1736).
//
//go:embed textcatalog/data/activity.json
var subagentTextFiles embed.FS

var loadSubagentText = sync.OnceValues(func() (*textcatalog.Catalog, error) {
	files, err := fs.Sub(subagentTextFiles, "textcatalog/data")
	if err != nil {
		return nil, err
	}
	return textcatalog.Load(files)
})

type subagentEndKind string

const (
	subagentEndedNormally  subagentEndKind = ""
	subagentEndedWithTurn  subagentEndKind = "turn"
	subagentEndedWithAgent subagentEndKind = "agent"
)

// formatSubagentStarted takes an explicit catalog language and a name already
// resolved by the reader. It never interprets the name as template content.
func formatSubagentStarted(language, name string) (string, error) {
	catalog, err := loadSubagentText()
	if err != nil {
		return "", err
	}
	return catalog.Render("activity.subagent_started", language, map[string]string{"name": name})
}

// formatSubagentEnded formats normalized lifecycle facts only. Keep duration's
// existing truncation and clamp, and insert localized fragments literally once.
func formatSubagentEnded(language, name string, elapsed time.Duration, tools int, kind subagentEndKind) (string, error) {
	catalog, err := loadSubagentText()
	if err != nil {
		return "", err
	}
	var how string
	switch kind {
	case subagentEndedNormally:
	case subagentEndedWithTurn:
		how, err = catalog.Render("activity.ended_with_turn", language, nil)
	case subagentEndedWithAgent:
		how, err = catalog.Render("activity.ended_with_agent", language, nil)
	default:
		return "", fmt.Errorf("subagent text: unsupported end kind %q", kind)
	}
	if err != nil {
		return "", err
	}
	var calls string
	if tools == 1 {
		calls, err = catalog.Render("activity.tool_call", language, nil)
	} else {
		calls, err = catalog.Render("activity.tool_calls", language, map[string]string{"count": strconv.Itoa(tools)})
	}
	if err != nil {
		return "", err
	}
	return catalog.Render("activity.subagent_ended", language, map[string]string{
		"name": name, "how": how, "elapsed": duration(elapsed), "calls": calls,
	})
}
