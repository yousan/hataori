package chat

import (
	"context"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

func TestFakePlanEventReplacesCardPlan(t *testing.T) {
	f := newFront(t, workspaces{})
	id := f.runningThread(t)
	r := &reader{quiet: map[control.ThreadID]*quiet{}}
	r.track(control.Event{Thread: id, Pos: 1, Kind: "turn_started", Time: t0})
	r.track(control.Event{Thread: id, Pos: 2, Kind: "plan_updated", Time: t0, Data: []byte(`{"text":"- [~] Implement\n- [ ] Verify"}`)})
	m := f.fe.cardMessage(context.Background(), id, r.quiet[id], t0)
	if !strings.Contains(m.Text, "Plan:\n- [~] Implement\n- [ ] Verify") {
		t.Fatal(m.Text)
	}
	r.track(control.Event{Thread: id, Pos: 3, Kind: "plan_updated", Time: t0, Data: []byte(`{"text":""}`)})
	if m = f.fe.cardMessage(context.Background(), id, r.quiet[id], t0); strings.Contains(m.Text, "Plan:") {
		t.Fatal("cleared plan remains")
	}
}

func TestCardUsesNormalizedStepWithoutParsingActivity(t *testing.T) {
	f := newFront(t, workspaces{})
	id := f.runningThread(t)
	r := &reader{quiet: map[control.ThreadID]*quiet{}}
	r.track(control.Event{Thread: id, Pos: 1, Kind: "turn_started", Time: t0})
	r.track(control.Event{Thread: id, Pos: 2, Kind: "tool_started", Time: t0,
		Data: []byte(`{"id":"step","tool":"ToolName","summary":"Agent supplied step","activity":"opaque adapter detail"}`)})
	text := f.fe.cardMessage(context.Background(), id, r.quiet[id], t0).Text
	if !strings.Contains(text, "Now: Agent supplied step") || strings.Contains(text, "opaque adapter detail") {
		t.Fatal(text)
	}
}
