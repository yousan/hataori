package codex

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

func TestCapturedDetailedToolActivity(t *testing.T) {
	for _, tc := range []struct {
		scenario, want string
		messages       bool
	}{
		{"command", "aggregatedOutput: \"capture-ok\\n\"", false},
		{"file_change", "note.txt", false},
		{"workspace_write_mcp", "pong from sv", true},
		{"workspace_write_no_tools_webfetch", "Example Domain", true},
	} {
		t.Run(tc.scenario, func(t *testing.T) {
			c := NewCodec(agent.Spec{}, Options{})
			var lines []wireLine
			if tc.messages {
				lines = messageCapture(t, tc.scenario)
				for _, line := range lines {
					var m struct {
						Params params `json:"params"`
					}
					json.Unmarshal(line.Msg, &m)
					if m.Params.ThreadID != "" {
						c.(*codec).session = m.Params.ThreadID
						break
					}
				}
			} else {
				lines = replay(t, tc.scenario)
				c.Open()
			}
			var got strings.Builder
			for _, line := range lines {
				if line.Dir != "recv" {
					continue
				}
				for _, e := range c.Decode(agent.Output, line.Msg).Events {
					if e.Kind == agent.ToolStarted || e.Kind == agent.ToolEnded {
						got.WriteString(e.Activity)
					}
				}
				for _, cached := range c.(*codec).tools {
					if cached.Activity != "" {
						t.Fatal("tool activity retained in lifecycle cache")
					}
				}
			}
			if !strings.Contains(got.String(), tc.want) {
				t.Fatalf("missing actual captured detail %q: %s", tc.want, got.String())
			}
			if tc.scenario == "command" {
				for _, want := range []string{"echo capture-ok", "exitCode: 0", "status: \"completed\""} {
					if !strings.Contains(got.String(), want) {
						t.Fatal(got.String())
					}
				}
			}
		})
	}
}

func TestActivitySelectsNoEnvelopeOrHiddenMessages(t *testing.T) {
	lines := replay(t, "command")
	for _, line := range lines {
		var m map[string]any
		if json.Unmarshal(line.Msg, &m) != nil {
			continue
		}
		p, _ := m["params"].(map[string]any)
		it, _ := p["item"].(map[string]any)
		if it["type"] != "commandExecution" {
			continue
		}
		// Mutate a real capture only to test refusal of extra private fields.
		m["auth"] = "private-envelope"
		it["reasoning"] = "private-thinking"
		it["encryptedContent"] = "private-encrypted"
		raw, _ := json.Marshal(m)
		got := visibleActivity(raw, "shell")
		for _, bad := range []string{"private-envelope", "private-thinking", "private-encrypted"} {
			if strings.Contains(got, bad) {
				t.Fatal(got)
			}
		}
		if strings.Contains(visibleActivity(raw, "oauth/login"), "capture-ok") {
			t.Fatal("auth tool exported")
		}
		return
	}
	t.Fatal("no captured command")
}
