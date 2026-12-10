package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/chat"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

// Thread summaries ask only for Device; replay launches no process and
// accesses no terminal. Other runner operations are deliberately unavailable.
type capturedActivityRunner struct{ core.Runner }

func (capturedActivityRunner) Device(context.Context, int64) string { return "" }

// This composition-root harness knows the concrete adapters; shared chat
// remains provider-neutral. Only initial thread/session/link rows are seeded:
// every turn and tool event passes through the real machine and store.
func capturedActivityFront(t *testing.T) (*session.Machine, *chat.FrontEnd, *fake.Driver, surface.Conversation) {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, query := range []string{
		`INSERT INTO threads (id, scope, key, started_by, state, created_at, updated_at) VALUES (1, 'c1', 'capture', 'owner', 'idle', 0, 0)`,
		`INSERT INTO sessions (id, thread_id, agent, state, created_at, updated_at) VALUES (1, 1, 'fixture', 'idle', 0, 0)`,
		`INSERT INTO links (thread_id, client, channel, thread, created_at) VALUES (1, 'chat', 'c1', 'linked', 0)`,
	} {
		if _, err := st.DB.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	m := &session.Machine{Store: st}
	if err := m.Apply(ctx, 1, session.Input{Kind: session.Send, Principal: "owner", Text: "captured turn"}); err != nil {
		t.Fatal(err)
	}
	directory := people.New([]people.Person{{Name: "owner", IDs: []string{"chat:owner"}}}, "owner", nil)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	c := &core.Core{Store: st, Machine: m, People: directory, Log: log, Runner: capturedActivityRunner{},
		Scopes: map[string]core.Scope{"c1": {Enabled: true, Owner: "chat"}}}
	driver := fake.New()
	fe := &chat.FrontEnd{Name: "chat", API: c.As, Driver: driver, People: directory, Log: log,
		Scopes: map[string]chat.Scope{"c1": {Enabled: true}}, FileDir: t.TempDir(),
		Outbox: &chat.Outbox{Store: st, Client: "chat", Driver: driver, Log: log, Retry: 5 * time.Millisecond}}
	return m, fe, driver, surface.Conversation{Channel: "c1", Thread: "linked"}
}

// Replay committed provider records through the actual machine, event store,
// front end and outbox, using a fake linked chat service. No provider runs.
func TestCapturedActivityThroughMachineAndOutbox(t *testing.T) {
	t.Parallel()
	for _, provider := range []string{"codex", "claude"} {
		t.Run(provider, func(t *testing.T) {
			m, fe, driver, conv := capturedActivityFront(t)
			seq := uint64(0)
			apply := func(a agent.Actions) {
				for _, e := range a.Events {
					if e.Kind == agent.Unknown {
						continue
					}
					seq++
					e.Seq = seq
					if err := m.Apply(context.Background(), 1, session.Input{Kind: session.AgentEvent, Agent: e}); err != nil {
						t.Fatal(err)
					}
				}
			}
			var want []string
			if provider == "codex" {
				c := codex.NewCodec(agent.Spec{}, codex.Options{})
				c.Open()
				file, err := os.Open("../../internal/agent/codex/testdata/0.163.0/command/wire.jsonl")
				if err != nil {
					t.Fatal(err)
				}
				defer file.Close()
				scan := bufio.NewScanner(file)
				for scan.Scan() {
					var line struct {
						Dir string
						Msg json.RawMessage
					}
					if json.Unmarshal(scan.Bytes(), &line) != nil {
						t.Fatal("invalid capture")
					}
					if line.Dir == "recv" {
						apply(c.Decode(agent.Output, line.Msg))
					}
				}
				if err := scan.Err(); err != nil {
					t.Fatal(err)
				}
				want = []string{`command: "/usr/bin/zsh -lc 'echo capture-ok'"`, `aggregatedOutput: "capture-ok\n"`, "exitCode: 0"}
			} else {
				c := (&claudecode.Adapter{}).NewCodec(agent.Spec{})
				paths, err := filepath.Glob("../../internal/agent/claudecode/testdata/2.1.322/background/hooks/*.json")
				if err != nil || len(paths) < 5 {
					t.Fatalf("missing hook captures: %v", err)
				}
				for i, path := range paths {
					if i >= 5 {
						break
					} // first completed turn, before the background wake
					raw, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					env := []byte(fmt.Sprintf(`{"hook":"capture-%d","wait":false,"payload":%s}`, i, raw))
					apply(c.Decode(agent.Hook, env))
				}
				want = []string{"arguments:", "result:", "backgroundTaskId", "status: PostToolUse"}
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- fe.Run(ctx) }()
			t.Cleanup(func() { cancel(); <-done })
			var files []surface.File
			eventually(t, "the captured detailed activity attachment", 5*time.Second, func() bool {
				files = nil
				for _, call := range driver.Calls(conv) {
					if call.Op == fake.OpPost {
						for _, file := range call.Message.Files {
							if strings.HasPrefix(file.Name, "progress") {
								files = append(files, file)
							}
						}
					}
				}
				return len(files) == 1
			})
			data, err := os.ReadFile(files[0].Path)
			if err != nil {
				t.Fatal(err)
			}
			for _, text := range want {
				if !strings.Contains(string(data), text) {
					t.Fatalf("lost captured tool detail %q: %s", text, data)
				}
			}
		})
	}
}
