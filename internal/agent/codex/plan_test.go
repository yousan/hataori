package codex

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

func TestCapturedPlanUpdates(t *testing.T) {
	c := NewCodec(agent.Spec{}, Options{}).(*codec)
	c.session = "00000000-0000-4000-8000-000000000066"
	c.nativeTurn = "00000000-0000-4000-8000-000000000067"
	f, err := os.Open("testdata/0.163.0/status-card-plan.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	wants := []string{"- [x] Inspect\n- [~] Implement\n- [ ] Verify", "- [x] Inspect\n- [x] Implement\n- [x] Verify"}
	n := 0
	for s.Scan() {
		events := c.Decode(agent.Output, s.Bytes()).Events
		if n >= len(wants) || len(events) != 1 || events[0].Kind != agent.PlanUpdated || events[0].Text != wants[n] {
			t.Fatalf("update %d: %+v", n, events)
		}
		n++
	}
	if s.Err() != nil || n != len(wants) {
		t.Fatalf("capture: %d updates, %v", n, s.Err())
	}
}

// The stand-in session emits the documented plan notification. This is a fake
// protocol test, not a claim that a live provider capture was obtained.
func TestFakePlanNotificationAndTurnIsolation(t *testing.T) {
	c := NewCodec(agent.Spec{}, Options{}).(*codec)
	c.session = "root"
	c.nativeTurn = "turn"
	c.running = true
	c.started = true
	for _, tc := range []struct {
		thread, turn string
		want         bool
	}{{"other", "turn", false}, {"root", "old", false}, {"root", "turn", true}} {
		line, _ := json.Marshal(map[string]any{"method": "turn/plan/updated", "params": map[string]any{"threadId": tc.thread, "turnId": tc.turn, "plan": []map[string]string{{"step": "Inspect", "status": "completed"}, {"step": "Implement", "status": "in_progress"}, {"step": "Verify", "status": "pending"}}}})
		events := c.Decode(agent.Output, line).Events
		if !tc.want {
			if len(events) != 0 {
				t.Fatalf("foreign plan: %+v", events)
			}
			continue
		}
		if len(events) != 1 || events[0].Kind != agent.PlanUpdated || events[0].Text != "- [x] Inspect\n- [~] Implement\n- [ ] Verify" {
			t.Fatalf("plan: %+v", events)
		}
		if strings.Contains(events[0].Text, "root") {
			t.Fatal("envelope leaked")
		}
	}
}
