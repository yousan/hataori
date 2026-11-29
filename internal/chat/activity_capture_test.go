package chat

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/claudecode"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/session"
)

// Replay committed provider records through the actual machine, event store,
// front end and outbox, using a fake linked chat service. No provider runs.
func TestCapturedActivityThroughMachineAndOutbox(t *testing.T) {
	for _, provider := range []string{"codex", "claude"} {
		t.Run(provider, func(t *testing.T) {
			f := newFront(t, workspaces{}, func(fe *FrontEnd) { fe.FileDir = t.TempDir() })
			id, _ := f.started(t)
			sid := f.runner.all()[0].Session
			seq := uint64(0)
			apply := func(a agent.Actions) {
				for _, e := range a.Events {
					if e.Kind == agent.Unknown {
						continue
					}
					seq++
					e.Seq = seq
					if err := f.core.Machine.Apply(context.Background(), sid, session.Input{Kind: session.AgentEvent, Agent: e}); err != nil {
						t.Fatal(err)
					}
				}
			}
			want := ""
			if provider == "codex" {
				c := codex.NewCodec(agent.Spec{}, codex.Options{})
				c.Open()
				file, err := os.Open("../agent/codex/testdata/0.163.0/command/wire.jsonl")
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
				want = "capture-ok"
			} else {
				c := (&claudecode.Adapter{}).NewCodec(agent.Spec{})
				paths, _ := filepath.Glob("../agent/claudecode/testdata/2.1.322/background/hooks/*.json")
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
				want = "backgroundTaskId"
			}
			f.showing(t)
			waitFor(t, "the captured detailed activity attachment", func() bool { return len(progressFiles(f, id)) == 1 })
			data, err := os.ReadFile(progressFiles(f, id)[0].Path)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(data), want) {
				t.Fatalf("lost provider result: %s", data)
			}
		})
	}
}
