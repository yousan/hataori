package main

import (
	"context"
	"database/sql"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/codex"
	"github.com/yousan/hataori/internal/host"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/store"
)

// A summary turn is always confined, so a Codex instance whose configured
// model the confined launch refuses gets the verified confined model, and
// one whose model it accepts keeps it. Both summary paths choose the same.
//
// The turn's runner gets the caller's logger.
//
// Not parallel: it replaces runSummaryTurn and the process environment.
func TestSummaryTurnUsesAConfinedModel(t *testing.T) {
	paths := map[string]func(context.Context, string, *instance.Config, *sql.DB, int64, uint64, func(string) agent.ReportIdentity, *slog.Logger) (report.Draft, error){
		"tracker":   requestedTrackerSummary,
		"requested": requestedReportSummary,
	}
	launchable := confinedCodexFixture(t)
	for path, summarize := range paths {
		for configured, want := range map[string]string{"gpt-6.1-sol": "gpt-6-luna", "gpt-6-astra": "gpt-6-astra"} {
			t.Run(path+"/"+configured, func(t *testing.T) {
				root := summaryModelRoot(t)
				st, err := store.Open(context.Background(), root)
				if err != nil {
					t.Fatal(err)
				}
				defer st.Close()
				var pos uint64
				if err := st.DB.QueryRow(`SELECT pos FROM events WHERE thread_id=1 AND kind='state'`).Scan(&pos); err != nil {
					t.Fatal(err)
				}
				cfg := &instance.Config{Agent: codex.Name, Model: configured, Effort: "high", Adapters: map[string][]byte{codex.Name: launchable.settings}}
				var got struct {
					called        bool
					model, effort string
					launch        agent.Launch
					err           error
					log           *slog.Logger
				}
				saved := runSummaryTurn
				t.Cleanup(func() { runSummaryTurn = saved })
				runSummaryTurn = func(_ context.Context, _ string, _ host.Command, name string, ad agent.Adapter, model, effort, _ string, log *slog.Logger) (string, error) {
					got.called, got.model, got.effort, got.log = true, model, effort, log
					if launchable.ok {
						state := t.TempDir()
						got.launch, got.err = ad.Launch(agent.Spec{Dir: t.TempDir(), StateDir: state, Model: model, Effort: effort, Confine: &agent.Confinement{}})
					}
					return "operation-first", nil
				}
				daemonLog := slog.New(slog.NewTextHandler(io.Discard, nil))
				if _, err := summarize(context.Background(), root, cfg, st.DB, 1, pos, func(string) agent.ReportIdentity { return agent.ReportIdentity{} }, daemonLog); err != nil {
					t.Fatal(err)
				}
				if got.log != daemonLog {
					t.Fatal("summary turn did not get the caller's logger")
				}
				if !got.called || got.model != want || got.effort != "high" {
					t.Fatalf("summary turn got model %q effort %q, want %q high", got.model, got.effort, want)
				}
				if !launchable.ok {
					t.Log("confined launch not exercised: " + launchable.why)
					return
				}
				if got.err != nil || !got.launch.Confined {
					t.Fatalf("confined launch of %s refused: %v", got.model, got.err)
				}
			})
		}
	}
}

// summaryModelRoot is an instance root whose thread 1 failed on Codex.
func summaryModelRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, dir := range []string{"state", "config"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'scope','failure','owner','failed',1,1)`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,1,'codex','failed',1,1)`,
		`INSERT INTO events(scope,thread,thread_id,time,kind,data) VALUES('scope','',1,1,'state','{"session":1,"from":"running","to":"failed","reason":"crashed"}')`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

type confinedCodex struct {
	settings []byte
	ok       bool
	why      string
}

// confinedCodexFixture gives the Codex adapter a CLI that reports the
// verified version and an existing login, and a bubblewrap that is never
// run, so its confined launch reaches and passes its own checks on Linux.
func confinedCodexFixture(t *testing.T) confinedCodex {
	if runtime.GOOS != "linux" {
		return confinedCodex{settings: []byte(`{}`), why: "the confined Codex launch is Linux only"}
	}
	dir := t.TempDir()
	login := filepath.Join(dir, "login")
	if err := os.Mkdir(login, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(login, "auth.json"), []byte("synthetic-auth"), 0600); err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(dir, "codex")
	if err := os.WriteFile(cli, []byte("#!/bin/sh\nif [ \"$1\" = --version ]; then printf 'codex-cli 0.173.0\\n'; else printf 'Logged in using ChatGPT\\n' >&2; fi\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bwrap"), []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", dir)
	t.Setenv("CODEX_HOME", login)
	return confinedCodex{settings: []byte(`{"command":"` + cli + `"}`), ok: true}
}
