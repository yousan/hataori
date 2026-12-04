package main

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
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface/fake"
)

// Concrete codecs belong at the composition root, never in shared chat.
// This replay uses the real machine, event store, front end and outbox, but
// starts no daemon, provider, terminal or external service.
func TestCapturedPlansThroughMachineAndStatusCard(t *testing.T) {
	for _, provider := range []string{"claude", "codex"} {
		t.Run(provider, func(t *testing.T) {
			machine, front, driver, conv := capturedActivityFront(t)
			clock := &clock{}
			front.Now, front.Tick, front.Outbox.Now = clock.now, 10*time.Millisecond, clock.now
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- front.Run(ctx) }()
			t.Cleanup(func() { cancel(); <-done })
			seq := uint64(0)
			apply := func(actions agent.Actions) {
				for _, event := range actions.Events {
					if event.Kind != agent.ToolStarted && event.Kind != agent.ToolEnded && event.Kind != agent.PlanUpdated {
						continue
					}
					seq++
					event.Seq = seq
					if err := machine.Apply(ctx, 1, session.Input{Kind: session.AgentEvent, Agent: event}); err != nil {
						t.Fatal(err)
					}
				}
			}
			shown := func(wants ...string) {
				t.Helper()
				eventually(t, "captured plan on the status card", 5*time.Second, func() bool {
					for _, call := range driver.Calls(conv) {
						if call.Op != fake.OpPost && call.Op != fake.OpEdit {
							continue
						}
						matches := true
						for _, want := range wants {
							matches = matches && strings.Contains(call.Message.Text, want)
						}
						if matches {
							// The driver records a call before outbox commits sent_at.
							// Advancing the clock in that gap changes the edit gate.
							var sent int
							front.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM chat_outbox WHERE state='sent' AND json_extract(message,'$.text')=?`, call.Message.Text).Scan(&sent)
							return sent > 0
						}
					}
					return false
				})
			}
			read := func(path string, consume func(int, []byte) bool) {
				t.Helper()
				file, err := os.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				defer file.Close()
				scan := bufio.NewScanner(file)
				for n := 0; scan.Scan(); n++ {
					if !consume(n, scan.Bytes()) {
						break
					}
				}
				if err := scan.Err(); err != nil {
					t.Fatal(err)
				}
			}
			if provider == "claude" {
				codec := new(claudecode.Adapter).NewCodec(agent.Spec{})
				read("../../internal/agent/claudecode/testdata/2.1.335/status-card/claude-todos.jsonl", func(n int, raw []byte) bool {
					envelope := []byte(fmt.Sprintf(`{"hook":"capture-%d","payload":%s}`, n, raw))
					apply(codec.Decode(agent.Hook, envelope))
					if n == 2 {
						shown("- [x] Inspect", "- [~] Implement", "- [ ] Verify", "Now: Bash: go test")
					}
					return true
				})
			} else {
				codec := codex.NewCodec(agent.Spec{}, codex.Options{})
				codec.Open()
				codec.Input(agent.Input{ID: "prompt", Text: "fixture"})
				read("../../internal/agent/codex/testdata/0.163.0/start/wire.jsonl", func(_ int, raw []byte) bool {
					var line struct {
						Dir string
						Msg json.RawMessage
					}
					if err := json.Unmarshal(raw, &line); err != nil {
						t.Fatal(err)
					}
					if line.Dir == "recv" {
						codec.Decode(agent.Output, line.Msg)
					}
					var message struct{ Method string }
					json.Unmarshal(line.Msg, &message)
					return message.Method != "turn/started"
				})
				read("../../internal/agent/codex/testdata/0.163.0/status-card-plan.jsonl", func(n int, raw []byte) bool {
					apply(codec.Decode(agent.Output, raw))
					if n == 0 {
						shown("- [x] Inspect", "- [~] Implement", "- [ ] Verify")
					}
					return true
				})
			}
			eventually(t, "the final plan to reach the reader", 5*time.Second, func() bool {
				var head, cursor uint64
				front.Outbox.Store.DB.QueryRow(`SELECT coalesce(max(pos),0) FROM events`).Scan(&head)
				front.Outbox.Store.DB.QueryRow(`SELECT coalesce(max(pos),0) FROM chat_cursors`).Scan(&cursor)
				return cursor >= head
			})
			clock.add(6 * time.Second)
			shown("- [x] Inspect", "- [x] Implement", "- [x] Verify")
		})
	}
}
