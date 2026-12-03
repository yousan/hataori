package chat

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/control"
)

func TestCapturedCodexSessionPlanReachesCard(t *testing.T) {
	f := newFront(t, workspaces{})
	id := f.runningThread(t)
	codec := codex.NewCodec(agent.Spec{}, codex.Options{})
	codec.Open()
	codec.Input(agent.Input{ID: "prompt", Text: "fixture"})
	start, err := os.Open("../agent/codex/testdata/0.163.0/start/wire.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer start.Close()
	scanner := bufio.NewScanner(start)
	for scanner.Scan() {
		var line struct {
			Dir string
			Msg json.RawMessage
		}
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			t.Fatal(err)
		}
		if line.Dir != "recv" {
			continue
		}
		codec.Decode(agent.Output, line.Msg)
		var envelope struct{ Method string }
		json.Unmarshal(line.Msg, &envelope)
		if envelope.Method == "turn/started" {
			break
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	plan, err := os.Open("../agent/codex/testdata/0.163.0/status-card-plan.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer plan.Close()
	r := &reader{quiet: map[control.ThreadID]*quiet{}}
	r.track(control.Event{Thread: id, Pos: 1, Kind: "turn_started", Time: t0})
	scanner = bufio.NewScanner(plan)
	n := 0
	for scanner.Scan() {
		for _, e := range codec.Decode(agent.Output, scanner.Bytes()).Events {
			if e.Kind != agent.PlanUpdated {
				continue
			}
			raw, _ := json.Marshal(map[string]string{"text": e.Text})
			r.track(control.Event{Thread: id, Pos: uint64(n + 2), Kind: "plan_updated", Time: t0, Data: raw})
			text := f.fe.cardMessage(context.Background(), id, r.quiet[id], t0).Text
			want := "- [~] Implement"
			if n == 1 {
				want = "- [x] Verify"
			}
			if !strings.Contains(text, want) {
				t.Fatalf("missing %q: %s", want, text)
			}
			n++
		}
	}
	if scanner.Err() != nil || n != 2 {
		t.Fatalf("%d plans: %v", n, scanner.Err())
	}
}

func TestCapturedTodoWriteAndBashReachStatusCard(t *testing.T) {
	f := newFront(t, workspaces{})
	id := f.runningThread(t)
	codec := new(claudecode.Adapter).NewCodec(agent.Spec{})
	file, err := os.Open("testdata/status-card/claude-todos.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	r := &reader{quiet: map[control.ThreadID]*quiet{}}
	r.track(control.Event{Thread: id, Pos: 10, Kind: "turn_started", Time: t0})
	scanner := bufio.NewScanner(file)
	seq := uint64(10)
	sawBash, sawDone := false, false
	for scanner.Scan() {
		envelope := []byte(fmt.Sprintf(`{"hook":"hook-%d","payload":%s}`, seq, scanner.Bytes()))
		events := codec.Decode(agent.Hook, envelope).Events
		for _, e := range events {
			seq++
			kind := "tool_started"
			if e.Kind == agent.ToolEnded {
				kind = "tool_ended"
			} else if e.Kind != agent.ToolStarted {
				continue
			}
			raw, _ := json.Marshal(map[string]any{"id": e.ID, "tool": e.Tool, "activity": e.Activity, "parent": e.Parent})
			r.track(control.Event{Thread: id, Pos: seq, Kind: control.EventKind(kind), Time: t0.Add(time.Second), Data: raw})
			m := f.fe.cardMessage(context.Background(), id, r.quiet[id], t0.Add(2*time.Second))
			if e.Tool == "Bash" && e.Kind == agent.ToolStarted {
				for _, want := range []string{"- [x] Inspect", "- [~] Implement", "- [ ] Verify", "Now: Bash: go test"} {
					if !strings.Contains(m.Text, want) {
						t.Fatalf("missing %q: %s", want, m.Text)
					}
				}
				sawBash = true
			}
			if strings.Contains(m.Text, "- [x] Verify") {
				sawDone = true
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if !sawBash || !sawDone {
		t.Fatalf("bash=%t done=%t", sawBash, sawDone)
	}
}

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
