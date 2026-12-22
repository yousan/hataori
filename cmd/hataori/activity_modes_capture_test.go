package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/activity"
	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

func modeCapture(t *testing.T, provider string) ([]agent.Event, []string) {
	t.Helper()
	var events []agent.Event
	if provider == "codex" {
		c := codex.NewCodec(agent.Spec{}, codex.Options{})
		c.Open()
		f, err := os.Open("../../internal/agent/codex/testdata/0.163.0/command/wire.jsonl")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		scan := bufio.NewScanner(f)
		for scan.Scan() {
			var line struct {
				Dir string
				Msg json.RawMessage
			}
			if json.Unmarshal(scan.Bytes(), &line) != nil {
				t.Fatal("invalid capture")
			}
			if line.Dir == "recv" {
				events = append(events, c.Decode(agent.Output, line.Msg).Events...)
			}
		}
		if err := scan.Err(); err != nil {
			t.Fatal(err)
		}
		return events, []string{"echo capture-ok", "aggregatedOutput:", "exitCode: 0"}
	}
	c := (&claudecode.Adapter{}).NewCodec(agent.Spec{})
	paths, err := filepath.Glob("../../internal/agent/claudecode/testdata/2.1.322/background/hooks/*.json")
	if err != nil || len(paths) < 5 {
		t.Fatalf("missing captures: %v", err)
	}
	for i, path := range paths[:5] {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		env := []byte(fmt.Sprintf(`{"hook":"modes-%d","wait":false,"payload":%s}`, i, raw))
		events = append(events, c.Decode(agent.Hook, env).Events...)
	}
	return events, []string{"arguments:", "result:", "backgroundTaskId"}
}

// Actual committed provider records, decoded by each real adapter, run through
// the real machine/store and the same publication policy. No provider runs.
func TestCapturedActivityPublicationModes(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{"codex", "claude"} {
		for _, mode := range []activity.Mode{activity.Streaming, activity.FinalOnly, activity.Off} {
			t.Run(provider+"/"+string(mode), func(t *testing.T) {
				m, fe, d, conv := capturedActivityFront(t)
				fe.ProgressLogModes = map[string]activity.Mode{"c1": mode}
				fe.Tick = 2 * time.Millisecond
				now := time.Now().Add(2 * time.Minute)
				fe.Now = func() time.Time { return now }
				events, want := modeCapture(t, provider)
				seq := uint64(0)
				apply := func(e agent.Event) {
					if e.Kind == agent.Unknown {
						return
					}
					seq++
					e.Seq = seq
					if err := m.Apply(context.Background(), 1, session.Input{Kind: session.AgentEvent, Agent: e}); err != nil {
						t.Fatal(err)
					}
				}
				end := -1
				for i, e := range events {
					if e.Kind == agent.TurnEnded {
						end = i
						break
					}
					apply(e)
				}
				if end < 0 {
					t.Fatal("capture lacks terminal boundary")
				}
				ctx, cancel := context.WithCancel(context.Background())
				done := make(chan error, 1)
				go func() { done <- fe.Run(ctx) }()
				t.Cleanup(func() { cancel(); <-done })
				files := func() []surface.File {
					var out []surface.File
					for _, call := range d.Calls(conv) {
						if call.Op == fake.OpPost {
							for _, f := range call.Message.Files {
								if strings.HasPrefix(f.Name, "progress") {
									out = append(out, f)
								}
							}
						}
					}
					return out
				}
				eventually(t, "open captured turn processed", 5*time.Second, func() bool {
					var pos, head uint64
					fe.Outbox.Store.DB.QueryRow(`SELECT coalesce(max(pos),0) FROM chat_cursors`).Scan(&pos)
					fe.Outbox.Store.DB.QueryRow(`SELECT coalesce(max(pos),0) FROM events`).Scan(&head)
					return pos >= head
				})
				if mode == activity.Streaming {
					eventually(t, "pre-terminal captured detail", 5*time.Second, func() bool { return len(files()) == 1 })
					b, err := os.ReadFile(files()[0].Path)
					if err != nil {
						t.Fatal(err)
					}
					for _, w := range want {
						if !strings.Contains(string(b), w) {
							t.Fatalf("missing captured incremental %q: %s", w, b)
						}
					}
				} else {
					time.Sleep(20 * time.Millisecond)
					if len(files()) != 0 {
						t.Fatal("terminal-only/off published early")
					}
				}
				for _, e := range events[end:] {
					apply(e)
				}
				eventually(t, "terminal captured turn processed", 5*time.Second, func() bool {
					var n int
					fe.Outbox.Store.DB.QueryRow(`SELECT count(*) FROM events WHERE kind='turn_ended'`).Scan(&n)
					var cursor, end uint64
					fe.Outbox.Store.DB.QueryRow(`SELECT coalesce(max(pos),0) FROM chat_cursors`).Scan(&cursor)
					fe.Outbox.Store.DB.QueryRow(`SELECT coalesce(max(pos),0) FROM events`).Scan(&end)
					return n > 0 && cursor >= end
				})
				if mode == activity.Off {
					if len(files()) != 0 {
						t.Fatal("off published")
					}
					return
				}
				eventually(t, "final captured copy", 5*time.Second, func() bool { f := files(); return len(f) > 0 && f[len(f)-1].Name == "progress.txt" })
				f := files()
				b, err := os.ReadFile(f[len(f)-1].Path)
				if err != nil {
					t.Fatal(err)
				}
				for _, w := range want {
					if !strings.Contains(string(b), w) {
						t.Fatalf("missing captured final %q: %s", w, b)
					}
				}
			})
		}
	}
}
