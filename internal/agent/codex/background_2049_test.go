package codex

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
)

// A turn whose input fails before it runs (rejected turn/start, an input
// timeout, a refusal) leaves the children of earlier turns running, so its
// end lists them as the completed root turn's end did.
func TestFailedInputKeepsBackground2049(t *testing.T) {
	for _, how := range []string{"rejected", "timeout", "refused"} {
		t.Run(how, func(t *testing.T) {
			c, child, _, _, rootEnd := backgroundFixture1407(t)
			c.opts.InputTimeout = time.Second
			var root *agent.Event
			for _, e := range c.Decode(agent.Output, rootEnd).Events {
				if e.Kind == agent.TurnEnded {
					root = &e
				}
			}
			if root == nil || root.Background != 1 || !reflect.DeepEqual(root.Subagents, []string{child}) {
				t.Fatalf("root end: %+v", root)
			}
			in, _ := c.Input(agent.Input{ID: "in-2049", Text: "next"})
			if len(in.Write) == 0 {
				t.Fatalf("no turn/start: %+v", in)
			}
			req := parse(t, in.Write[len(in.Write)-1])
			if req.Method != "turn/start" {
				t.Fatalf("not turn/start: %s", in.Write[len(in.Write)-1])
			}
			var a agent.Actions
			switch how {
			case "rejected":
				// Reuse the captured resume error object as the turn/start error.
				var raw map[string]any
				for _, l := range replay(t, "resume_unknown") {
					if strings.Contains(string(l.Msg), "no rollout found") {
						if err := json.Unmarshal(l.Msg, &raw); err != nil {
							t.Fatal(err)
						}
						break
					}
				}
				if raw == nil {
					t.Fatal("missing captured error")
				}
				raw["id"] = req.ID
				b, err := json.Marshal(raw)
				if err != nil {
					t.Fatal(err)
				}
				a = c.Decode(agent.Output, b)
			case "timeout":
				now := time.Now()
				c.Tick(now)
				a = c.Tick(now.Add(time.Second))
			case "refused":
				a = c.RefuseInput([]string{"in-2049"}, agent.NotDelivered)
			}
			var ended *agent.Event
			for i, e := range a.Events {
				if e.Kind == agent.TurnEnded {
					ended = &a.Events[i]
				}
			}
			if ended == nil || ended.Input != "in-2049" || ended.Status != agent.Failed {
				t.Fatalf("failed end: %+v", a)
			}
			if ended.Background != 1 || !reflect.DeepEqual(ended.Subagents, []string{child}) {
				t.Fatalf("failed end dropped running child %s: %+v", child, *ended)
			}
		})
	}
}
