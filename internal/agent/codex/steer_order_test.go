package codex

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

// These tests exercise internal transitions, not provider response decoding.
func TestRejectedSteersKeepArrivalOrder(t *testing.T) {
	for _, order := range [][2]int{{0, 1}, {1, 0}} {
		for completion := 0; completion <= 2; completion++ {
			for _, later := range []string{"none", "idle", "ordinary"} {
				t.Run(fmt.Sprintf("replies=%v/completion=%d/later=%s", order, completion, later), func(t *testing.T) {
					testSteerFallbackOrder(t, order, completion, later, [2]bool{true, true})
				})
			}
		}
	}
}

// Accepted inputs must never be submitted again while refused siblings wait.
func TestAcceptedSteersAreNotRetried(t *testing.T) {
	for _, refused := range [][2]bool{{false, false}, {true, false}, {false, true}} {
		for _, order := range [][2]int{{0, 1}, {1, 0}} {
			for completion := 0; completion <= 2; completion++ {
				t.Run(fmt.Sprintf("refused=%v/replies=%v/completion=%d", refused, order, completion), func(t *testing.T) {
					testSteerFallbackOrder(t, order, completion, "idle", refused)
				})
			}
		}
	}
}

func testSteerFallbackOrder(t *testing.T, order [2]int, completion int, later string, refused [2]bool) {
	t.Helper()
	c := NewCodec(agent.Spec{}, Options{}).(*codec)
	c.ready, c.running, c.started = true, true, true
	c.session, c.turnID, c.nativeTurn = "thread", "original", "original"
	var requests [2]int
	for i, id := range []string{"A", "B"} {
		a, err := c.Input(agent.Input{ID: id, Text: id})
		if err != nil || len(a.Write) != 1 || !reflect.DeepEqual(a.Inputs, []string{id}) {
			t.Fatalf("initial steer %s: %+v, %v", id, a, err)
		}
		requests[i] = c.sent[i].request
	}
	if later == "idle" {
		// IdleOnly keeps C queued even before the first rejection arrives.
		a, err := c.Input(agent.Input{ID: "C", Text: "C", IdleOnly: true})
		if err != nil || len(a.Write) != 0 {
			t.Fatalf("later queued input: %+v, %v", a, err)
		}
	}
	var got []string
	taken := map[string]int{}
	record := func(a agent.Actions) {
		got = append(got, a.Inputs...)
		for _, e := range a.Events {
			if e.Kind == agent.InputTaken || e.Kind == agent.TurnStarted && e.Input != "" {
				taken[e.Input]++
			}
		}
	}
	for step := 0; step <= 2; step++ {
		if step == completion {
			var a agent.Actions
			c.turnCompleted(&a, params{Turn: wireTurn{ID: "original", Status: "completed"}})
			record(a)
			if later == "ordinary" {
				queued, err := c.Input(agent.Input{ID: "C", Text: "C"})
				if err != nil || len(queued.Write) != 0 {
					t.Fatalf("later ordinary input: %+v, %v", queued, err)
				}
			}
		}
		if step == 2 {
			break
		}
		var a agent.Actions
		i := order[step]
		delete(c.requests, requests[i]) // response removes the request before dispatch
		if refused[i] {
			c.inputSteerFailed(&a, requests[i])
		} else {
			c.inputSteerAccepted(&a, requests[i])
		}
		c.flush(&a)
		record(a)
		if step == 0 && len(got) != 0 {
			t.Fatalf("submitted before the remaining steer resolved: %v", got)
		}
	}
	// Drive each fallback through its normal start and completion transitions.
	// Later ordinary inputs may be steered into the first fallback turn.
	for turn := 0; c.running && turn < 3; turn++ {
		id := fmt.Sprintf("fallback-%d", turn)
		var a agent.Actions
		for _, s := range c.sent {
			if !s.steer {
				delete(c.requests, s.request)
				if s.input.IdleOnly {
					c.rememberDeferred(s.request, deferredReply{turn: id})
					c.confirmDeferred(&a, s.request)
				}
				break
			}
		}
		c.turnStarted(&a, params{Turn: wireTurn{ID: id}})
		record(a)
		for len(c.sent) > 0 && c.sent[0].steer {
			var ack agent.Actions
			request := c.sent[0].request
			delete(c.requests, request)
			c.inputSteerAccepted(&ack, request)
			record(ack)
		}
		var end agent.Actions
		c.turnCompleted(&end, params{Turn: wireTurn{ID: id, Status: "completed"}})
		record(end)
	}
	var want []string
	for i, id := range []string{"A", "B"} {
		if refused[i] {
			want = append(want, id)
		}
		if taken[id] != 1 {
			t.Errorf("input %s taken %d times, want once", id, taken[id])
		}
	}
	if later != "none" {
		want = append(want, "C")
		if taken["C"] != 1 {
			t.Errorf("input C taken %d times, want once", taken["C"])
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("fallback submissions = %v, want %v", got, want)
	}
	if c.running || len(c.queue) != 0 || len(c.sent) != 0 {
		t.Fatalf("inputs left after completion: running=%t queue=%v sent=%v", c.running, c.queue, c.sent)
	}
	if a := c.Tick(time.Now().Add(time.Hour)); len(a.Inputs) != 0 || len(a.Write) != 0 || len(a.Events) != 0 {
		t.Fatalf("completed inputs resurrected: %+v", a)
	}
}
