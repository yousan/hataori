package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/session"
)

const modelNotFound = "The 'claude-sonnet-5-5' model is not supported when using Codex with a ChatGPT account."

// errorLine1895 is the error notification a Codex worker sent before its
// failed turn (testdata/README.md, "A turn's error").
func errorLine1895(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/turn_error/model_not_found.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	return bytes.TrimSpace(b)
}

// turnEnd1895 runs the start capture up to its turn/completed, decodes
// before, and then that turn/completed with status, and returns the turn's
// end and every event the extra lines gave.
func turnEnd1895(t *testing.T, status string, before ...[]byte) (agent.Event, []agent.Event) {
	t.Helper()
	c, lines, _ := setup(t)
	n := findMethod(t, lines, "turn/completed")
	feed(t, c, lines[:n], 0)
	var events []agent.Event
	for _, l := range before {
		events = append(events, c.Decode(agent.Output, l).Events...)
	}
	var end map[string]any
	if err := json.Unmarshal(lines[n].Msg, &end); err != nil {
		t.Fatal(err)
	}
	// No failed turn/completed has been captured; the captured one with
	// its status changed, as the 0.163.0 schema allows.
	end["params"].(map[string]any)["turn"].(map[string]any)["status"] = status
	b, err := json.Marshal(end)
	if err != nil {
		t.Fatal(err)
	}
	evs := c.Decode(agent.Output, b).Events
	events = append(events, evs...)
	for _, e := range evs {
		if e.Kind == agent.TurnEnded {
			return e, events
		}
	}
	t.Fatalf("no turn end: %+v", evs)
	return agent.Event{}, nil
}

// Without reading the error notification, the failure has no text and the
// line is reported as unknown.
func TestFailedTurnKeepsErrorNotification1895(t *testing.T) {
	end, events := turnEnd1895(t, "failed", errorLine1895(t))
	for _, e := range events {
		if e.Kind == agent.Unknown {
			t.Fatalf("error notification not read: %q", e.Text)
		}
	}
	if end.Status != agent.Failed || end.Reason != agent.APIError {
		t.Fatalf("end: %+v", end)
	}
	if want := modelNotFound + " (modelNotFound)"; end.Text != want {
		t.Fatalf("failure text %q, want %q", end.Text, want)
	}

	// The session keeps it as the turn's detail, which only callers with
	// text access see.
	r, err := session.Step(session.Snapshot{State: control.Running, Turn: &session.OpenTurn{By: session.ByCaller}},
		session.Input{Kind: session.AgentEvent, Agent: end})
	if err != nil {
		t.Fatal(err)
	}
	var d map[string]any
	for _, o := range r.Out {
		if o.Kind == session.KindTurnEnded {
			d = o.Data
		}
	}
	if d["reason"] != "api_error" || !strings.Contains(fmt.Sprint(d["detail"]), modelNotFound) {
		t.Fatalf("turn_ended: %v", d)
	}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var hidden map[string]any
	if err := json.Unmarshal(control.WithoutText(control.Event{Kind: session.KindTurnEnded, Data: raw}).Data, &hidden); err != nil {
		t.Fatal(err)
	}
	if _, ok := hidden["detail"]; ok {
		t.Fatal("provider message visible to a caller without text access")
	}
}

// An error the turn recovers from is not carried into a later failure.
func TestCompletedTurnDropsErrorNotification1895(t *testing.T) {
	end, _ := turnEnd1895(t, "completed", errorLine1895(t))
	if end.Status != agent.Completed || end.Text != "" {
		t.Fatalf("end: %+v", end)
	}
	c, lines, _ := setup(t)
	n := findMethod(t, lines, "turn/completed")
	feed(t, c, lines[:n], 0)
	cc := c.(*codec)
	cc.Decode(agent.Output, errorLine1895(t))
	cc.Decode(agent.Output, lines[n].Msg)
	var a agent.Actions
	cc.turnCompleted(&a, params{Turn: wireTurn{Status: "failed"}})
	for _, e := range a.Events {
		if e.Kind == agent.TurnEnded && e.Text != "" {
			t.Fatalf("stale error kept: %+v", e)
		}
	}
}

func TestTurnErrorKind1895(t *testing.T) {
	for raw, want := range map[string]string{
		`"modelNotFound"`: "modelNotFound",
		`{"httpConnectionFailed":{"httpStatusCode":502}}`: "httpConnectionFailed",
		`null`: "",
		``:     "",
	} {
		if got := (wireTurnError{CodexErrorInfo: json.RawMessage(raw)}).kind(); got != want {
			t.Errorf("kind(%s) = %q, want %q", raw, got, want)
		}
	}
}
