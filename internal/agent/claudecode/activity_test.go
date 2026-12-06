package claudecode

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

func TestCapturedDetailedToolActivity(t *testing.T) {
	c := newTestCodec()
	var got strings.Builder
	for i, file := range []string{"background/hooks/03-PreToolUse.json", "background/hooks/04-PostToolUse.json"} {
		a := decodeFile(t, c, string(rune('a'+i)), file)
		if len(a.Events) != 1 || (a.Events[0].Kind != agent.ToolStarted && a.Events[0].Kind != agent.ToolEnded) {
			t.Fatalf("wrong hook events: %+v", a.Events)
		}
		got.WriteString(a.Events[0].Activity)
	}
	for _, want := range []string{"arguments:", "sleep 8", "result:", "stdout", "stderr", "backgroundTaskId", "status: PostToolUse"} {
		if !strings.Contains(got.String(), want) {
			t.Fatalf("missing %q: %s", want, got.String())
		}
	}
	for _, bad := range []string{"transcript_path", "scratchpad_dir", "permission_mode", "session_id"} {
		if strings.Contains(got.String(), bad) {
			t.Fatal(got.String())
		}
	}
}

func TestCapturedFailedAndSubagentActivity(t *testing.T) {
	paths, _ := filepath.Glob("testdata/2.1.331/failure_resumed/hooks/*PostToolUse*.json")
	if len(paths) == 0 {
		t.Fatal("no committed capture")
	}
	sawParent, sawResult := false, false
	for i, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		a := newTestCodec().Decode(agent.Hook, envelope(string(rune('a'+i)), "", raw))
		for _, e := range a.Events {
			if e.Kind != agent.ToolEnded {
				continue
			}
			sawParent = sawParent || e.Parent != ""
			sawResult = sawResult || strings.Contains(e.Activity, "result:")
		}
	}
	if !sawParent || !sawResult {
		t.Fatal("lost captured subagent relation or result")
	}
}
