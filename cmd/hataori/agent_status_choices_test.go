package main

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/relay"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
	"github.com/yousan/hataori/internal/surface/fake"
)

type agentChoicesReadRunner struct{ core.Runner }

func (agentChoicesReadRunner) Device(context.Context, int64) string { return "" }

const agentChoicesDriver = "agent-status-choices-test"

var registerAgentChoicesDriver = sync.OnceValue(func() error {
	return surface.Register(agentChoicesDriver, func(*os.Root, []byte) (surface.Driver, error) {
		return fake.New(), nil
	})
})

// Snapshot all non-chat tables, including pending work and approvals. Only the
// reply's outbox bookkeeping is allowed to change during a status command.
func agentChoicesRows(t *testing.T, db *sql.DB) string {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT GLOB 'chat_*' AND name NOT GLOB 'sqlite_*' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	var out strings.Builder
	for _, table := range tables {
		rows, err := db.Query(`SELECT * FROM "` + strings.ReplaceAll(table, `"`, `""`) + `" ORDER BY rowid`)
		if err != nil {
			t.Fatal(err)
		}
		cols, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(&out, table)
		for rows.Next() {
			values := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range values {
				ptrs[i] = &values[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			fmt.Fprintf(&out, "%#v\n", values)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
	return out.String()
}

func TestFrontEndsAgentStatusChoicesQueriesCoreForCurrentThread(t *testing.T) {
	if err := registerAgentChoicesDriver(); err != nil {
		t.Fatal(err)
	}
	for _, language := range []string{"en", "ja"} {
		for _, mode := range []string{"local", "remote", "empty", "error"} {
			t.Run(language+"/"+mode, func(t *testing.T) {
				ctx := context.Background()
				root := t.TempDir()
				if err := os.Mkdir(filepath.Join(root, "state"), 0700); err != nil {
					t.Fatal(err)
				}
				st, err := store.Open(ctx, root)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { st.Close() })
				confDir, err := os.OpenRoot(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				defer confDir.Close()
				log := slog.New(slog.NewTextHandler(io.Discard, nil))
				p := people.New([]people.Person{{Name: "owner", IDs: []string{agentChoicesDriver + ":owner-id"}}}, "owner", nil)
				c := &core.Core{Store: st, People: p, Log: log, Runner: agentChoicesReadRunner{}, Owners: map[string]control.ScopeOwner{},
					Agent: "current", Agents: map[string]core.AgentDefaults{"current": {}, "local-only": {}, "remote-only": {}, "hidden": {}},
					Scopes:      map[string]core.Scope{"scope": {Enabled: true, Owner: agentChoicesDriver}},
					LocalAgents: []string{"current", "local-only", "unregistered"}}
				machine := "local"
				wantNames := []string{"local-only"}
				switch mode {
				case "remote":
					machine, wantNames = "remote", []string{"remote-only"}
					c.Placement = &core.MachinePlacement{Machines: map[string]core.PlacementMachine{
						"local": {Agents: []string{"local-only"}}, "remote": {Agents: []string{"current", "remote-only", "unregistered"}},
					}}
					scope := c.Scopes["scope"]
					scope.Machines = []string{"remote"}
					c.Scopes["scope"] = scope
				case "empty":
					c.LocalAgents, wantNames = []string{"current"}, nil
				case "error":
					machine = "unconfigured"
				}
				exec := func(query string, args ...any) {
					t.Helper()
					if _, err := st.DB.Exec(query, args...); err != nil {
						t.Fatal(err)
					}
				}
				exec(`INSERT INTO machines(key,configured) VALUES('remote',1),('unconfigured',1)`)
				// Thread 1 is a decoy: the linked current thread is 2 and has a
				// different current agent. Hard-coding a thread cannot pass.
				exec(`INSERT INTO threads(id,scope,key,started_by,state,workspace,machine,created_at,updated_at) VALUES(1,'scope','decoy','owner','idle','decoy-workspace','local',1,1),(2,'scope','worker','owner','running','workspace',?,1,1)`, machine)
				exec(`INSERT INTO sessions(id,thread_id,agent,state,model,effort,created_at,updated_at) VALUES(1,1,'local-only','idle','','',1,1),(2,2,'current','running','model-x','high',1,1)`)
				exec(`INSERT INTO turns(session_id,started_by,started_at) VALUES(2,'owner',1)`)
				exec(`INSERT INTO links(thread_id,client,channel,thread,created_at) VALUES(2,?,'scope','worker',1)`, agentChoicesDriver)
				cfg := &instance.Config{People: p, Language: "en", Drivers: map[string][]byte{agentChoicesDriver: nil},
					Scopes: []instance.Scope{{Key: "scope", Client: agentChoicesDriver, Enabled: true, Language: language}}}
				fronts, err := frontEnds(root, confDir, cfg, st, c, &relay.Relay{}, log)
				if err != nil || len(fronts) != 1 {
					t.Fatalf("frontEnds: %d, %v", len(fronts), err)
				}
				fe := fronts[0]
				if fe.AgentStatusChoices == nil {
					t.Fatal("frontEnds did not wire AgentStatusChoices")
				}
				d := fe.Driver.(*fake.Driver)
				conv := surface.Conversation{Channel: "scope", Thread: "worker"}
				runCtx, cancel := context.WithCancel(ctx)
				done := make(chan struct{})
				go func() { defer close(done); fe.Outbox.Run(runCtx) }()
				defer func() { cancel(); <-done }()
				before := agentChoicesRows(t, st.DB)
				fe.Command(surface.Command{Conv: conv, Author: fake.Person("owner-id"), Name: "agent", ID: "status",
					Reply: &surface.MessageRef{Conv: conv, ID: "status"}})
				var texts []string
				deadline := time.Now().Add(5 * time.Second)
				for time.Now().Before(deadline) {
					texts = nil
					for _, call := range d.Calls(conv) {
						if call.Op == fake.OpPost {
							texts = append(texts, call.Message.Text)
						}
					}
					if len(texts) > 0 {
						break
					}
					time.Sleep(time.Millisecond)
				}
				status := "Thread #2\nAgent: current\nModel: model-x\nEffort: high"
				choices := "Agents this thread can switch to:\n- " + strings.Join(wantNames, "\n- ")
				if language == "ja" {
					status = "スレッド #2\nエージェント: current\nモデル: model-x\n推論の強度: high"
					choices = "このスレッドで切り替えられるエージェント:\n・" + strings.Join(wantNames, "\n・")
				}
				if mode == "empty" {
					choices = map[string]string{"en": "There is no agent this thread can switch to.", "ja": "このスレッドで切り替えられるエージェントはありません。"}[language]
				} else if mode == "error" {
					choices = map[string]string{"en": "The list of agents this thread can switch to is unavailable.", "ja": "切り替え先のエージェント一覧は取得できません。"}[language]
				}
				if len(texts) != 1 || texts[0] != status+"\n\n"+choices {
					t.Fatalf("answer %q, want %q", texts, status+"\n\n"+choices)
				}
				if after := agentChoicesRows(t, st.DB); after != before {
					t.Fatal("status choices changed non-chat state")
				}
			})
		}
	}
}
