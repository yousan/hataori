package runner

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/session"
	"github.com/yousan/hataori/internal/store"
)

// A confined supervisor launch whose expired login cannot be refreshed
// starts nothing, and opens the login's outage as a turn that fails with
// reason login does (#2197). The CLI is ../agent/codex/testdata/renew_cli.py,
// replaying real captures.
func TestConfinedSupervisorLaunchWithUnrenewableLogin(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux launch only")
	}
	ctx := context.Background()
	root := t.TempDir()
	login := filepath.Join(root, "login")
	bin := filepath.Join(root, "bin")
	for _, d := range []string{login, bin, filepath.Join(root, "state")} {
		if err := os.Mkdir(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	auth := filepath.Join(login, "auth.json")
	os.WriteFile(auth, []byte("synthetic-auth"), 0600)
	expired := time.Now().Add(-9 * 24 * time.Hour)
	os.Chtimes(auth, expired, expired)
	os.WriteFile(filepath.Join(root, "fixture-mode"), []byte("fail"), 0600)
	os.WriteFile(filepath.Join(bin, "bwrap"), []byte("#!/bin/sh\nexit 99\n"), 0700)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("CODEX_HOME", login)
	cli, err := filepath.Abs("../agent/codex/testdata/renew_cli.py")
	if err != nil {
		t.Fatal(err)
	}
	ad, err := codex.New([]byte(`{"command":"` + cli + `"}`))
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	work := filepath.Join(root, "work")
	os.Mkdir(work, 0700)
	for _, q := range []string{
		`INSERT INTO threads (id,scope,key,started_by,state,kind,confined,created_at,updated_at) VALUES (1,'s','supervisor','owner','creating','supervisor',1,0,0)`,
		`INSERT INTO sessions (id,thread_id,agent,state,created_at,updated_at) VALUES (1,1,'codex','creating',0,0)`,
	} {
		if _, err := st.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	confined := 0
	r := &Runner{Root: root, Store: st, Machine: &session.Machine{Store: st}, Log: slog.Default(), Adapters: map[string]agent.Adapter{codex.Name: ad},
		Host: host.Command{Path: os.Args[0], Args: []string{"role", "host"}},
		// As the supervisor's Confine gives it: hataori's MCP server for the scope.
		Confine: func(_ context.Context, l ConfinedLaunch) (Confined, error) {
			confined++
			return Confined{MCP: []agent.MCPServer{{Name: "hataori", Argv: []string{cli, "mcp", "--scope", l.Scope}, Env: []string{"HATAORI_TOKEN=fixture"}, Reports: true}}}, nil
		}}
	defer r.Close()
	err = r.Start(ctx, core.Launch{Session: 1, Thread: 1, Agent: codex.Name, Dir: work, Model: "gpt-6-luna", Principal: "owner", Key: "k", Confined: true})
	var lost *agent.LoginError
	if !errors.As(err, &lost) {
		t.Fatalf("want a login error, got %v", err)
	}
	if confined != 1 {
		t.Fatal("not launched as a confined supervisor")
	}
	if b, _ := os.ReadFile(filepath.Join(root, "fixture-refreshes")); len(b) == 0 {
		t.Fatal("the launch did not try to renew the login")
	}
	if _, exists, _ := host.ReadSpec(StateDir(root, 1)); exists {
		t.Fatal("a session host was started")
	}
	var outages, stopped, lostEvents int
	st.DB.QueryRow(`SELECT count(*) FROM login_outages WHERE agent='codex' AND config_dir='' AND closed_at IS NULL`).Scan(&outages)
	st.DB.QueryRow(`SELECT count(*) FROM login_outage_threads WHERE thread_id=1`).Scan(&stopped)
	st.DB.QueryRow(`SELECT count(*) FROM events WHERE thread_id=1 AND kind=?`, string(session.KindLoginLost)).Scan(&lostEvents)
	if outages != 1 || stopped != 1 || lostEvents != 1 {
		t.Fatalf("login outage not recorded: outages %d, threads %d, login_lost %d", outages, stopped, lostEvents)
	}
}
