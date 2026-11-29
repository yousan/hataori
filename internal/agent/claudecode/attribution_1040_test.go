package claudecode

import (
	"reflect"
	"slices"
	"testing"

	"github.com/yousan/hataori/internal/agent"
)

// Standalone parsing and pre-contract warm replay do not yet have durable
// attribution. A skipped start hook must not suppress a real failed end,
// its background count, or the identities learned from captured starts.
func TestAttribution1040SparseHookReplayKeepsFailedEnd(t *testing.T) {
	c := newTestCodec()
	events := background331(t, c, failedTurn, 11, 12)
	var started []string
	var failures []agent.Event
	for _, e := range events {
		if e.Kind == agent.SubagentStarted {
			started = append(started, e.ID)
		}
		if e.Kind == agent.TurnEnded && e.Status == agent.Failed {
			failures = append(failures, e)
		}
	}
	if len(started) != 1 || started[0] == "" {
		t.Fatalf("captured subagent starts: %v", started)
	}
	if len(failures) != 1 {
		t.Fatalf("failed ends: %+v; all ends: %s", failures, ends(events))
	}
	if e := failures[0]; e.Background != 2 || e.Reason != agent.APIError || !slices.Equal(e.Subagents, started) {
		t.Fatalf("failed end lost captured tasks: %+v, subagent starts: %v", e, started)
	}
	if got, want := ends(events), "end(failed,bg=2) end(completed,bg=1) end(completed,bg=0)"; got != want {
		t.Fatalf("ends %s, want %s", got, want)
	}
}

func TestAttribution1040PendingTranscript(t *testing.T) {
	for _, scenario := range []string{"plain", "interrupt", "question"} {
		t.Run(scenario, func(t *testing.T) {
			baseline, _ := run(t, newTestCodec(), scenario, true)
			c := newTestCodec()
			c.RestoreTurnAttribution(agent.TurnAttribution{Current: 7})
			got, _ := run(t, c, scenario, true)
			for i := range got.Events {
				got.Events[i].NativeTurn, got.Events[i].Turn = "", 0
			}
			if !reflect.DeepEqual(baseline, got) {
				t.Fatal("attribution changed legitimate transcript-before-hook output")
			}
		})
	}
}

func TestAttribution1040RestoreHasNoInputEffects(t *testing.T) {
	c := newTestCodec()
	decodeFile(t, c, "start", "plain/hooks/01-SessionStart.json")
	before := []any{c.pasted, c.queue, c.sent, c.leftover, c.unconfirmed, c.requests}
	a := agent.TurnAttribution{Current: 7, Native: "native", Turns: map[string]int64{"native": 7}}
	c.RestoreTurnAttribution(a)
	a.Turns["native"] = 9
	if got := c.TurnAttribution().Turns["native"]; got != 7 {
		t.Fatal("restore retained a mutable caller map", got)
	}
	after := []any{c.pasted, c.queue, c.sent, c.leftover, c.unconfirmed, c.requests}
	if !reflect.DeepEqual(before, after) {
		t.Fatal("metadata restoration changed input or request state")
	}
	text := "already written"
	if a, err := c.Input(agent.Input{ID: "pending", Text: text, Written: true, WrittenText: &text}); err != nil || len(a.Keys) != 0 || len(a.Events) != 0 {
		t.Fatal("written restoration produced side effects", a, err)
	}
	if got := c.TurnAttribution().Current; got != 7 {
		t.Fatal("written input reopened its historical owning turn", got)
	}
}
