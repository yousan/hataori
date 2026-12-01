package session

import (
	"encoding/json"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
)

func TestToolActivityUsesTextPermissionAndOptionalOmission(t *testing.T) {
	for _, kind := range []agent.Kind{agent.ToolStarted, agent.ToolEnded} {
		for _, text := range []string{"", "command/result user-visible detail"} {
			out := agentOut(agent.Event{Kind: kind, ID: "one", Tool: "shell", Activity: text})
			out.Data["session"] = 1
			rawCheck, _ := json.Marshal(out.Data)
			if err := control.CheckEvent(control.Event{Kind: out.Kind, Data: rawCheck}); err != nil {
				t.Fatal(err)
			}
			if text == "" {
				if _, ok := out.Data["activity"]; ok {
					t.Fatal("empty optional activity encoded")
				}
				continue
			}
			if out.Data["activity"] != text {
				t.Fatal("lost tool detail")
			}
			raw, _ := json.Marshal(out.Data)
			cut := control.WithoutText(control.Event{Kind: out.Kind, Data: raw})
			var d map[string]any
			if err := json.Unmarshal(cut.Data, &d); err != nil {
				t.Fatal(err)
			}
			if _, ok := d["activity"]; ok {
				t.Fatal("text:false leaked activity")
			}
			if d["tool"] != "shell" || d["id"] != "one" {
				t.Fatal("metadata lost")
			}
		}
	}
}
