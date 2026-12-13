package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

// The adapter says that the CLI reports each background task's end in a
// turn of its own. The capture shows it: each end of a background
// subagent, after a turn that completed (Stop) and after one that failed
// (StopFailure), is followed by the task notification's turn for it.
func TestReportsBackgroundEnds1875(t *testing.T) {
	a := &Adapter{}
	if !agent.ReportsBackgroundEnds(a) || !agent.ReportsBackgroundEnds(a.ForWorker()) {
		t.Fatal("the adapter does not say that the CLI reports background ends")
	}
	files, err := filepath.Glob(filepath.Join("testdata/2.1.331", resumedTurn, "hooks/*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no hooks: %v", err)
	}
	type hook struct {
		Event     string `json:"hook_event_name"`
		AgentID   string `json:"agent_id"`
		AgentType string `json:"agent_type"`
		Prompt    string `json:"prompt"`
	}
	hooks := make([]hook, len(files))
	for i, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, &hooks[i]); err != nil {
			t.Fatal(err)
		}
	}
	var after []string
	for i, h := range hooks {
		if h.Event != "SubagentStop" || h.AgentType == "" {
			continue // the CLI's own agents end without a notification
		}
		if i+1 == len(hooks) {
			t.Fatalf("%s: the capture ends at the subagent's end", files[i])
		}
		next := hooks[i+1]
		if next.Event != "UserPromptSubmit" || !strings.HasPrefix(next.Prompt, notificationTag) || tagged(next.Prompt, "task-id") != h.AgentID {
			t.Errorf("%s: followed by %s %.40q, not the notification of %s", files[i], next.Event, next.Prompt, h.AgentID)
		}
		for j := i - 1; j >= 0; j-- {
			if e := hooks[j].Event; e == "Stop" || e == "StopFailure" {
				after = append(after, e)
				break
			}
		}
	}
	if strings.Join(after, ",") != "Stop,StopFailure" {
		t.Fatalf("background ends after %v, want one after Stop and one after StopFailure", after)
	}
}
