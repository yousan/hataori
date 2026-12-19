package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/relay"
	"github.com/yousan/hataori/internal/report"
	"github.com/yousan/hataori/internal/runner"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/surface"
)

type observedReportAdapter struct {
	agent.Adapter // Any accidental probe or launch fails instead of starting a CLI.
	version       agent.ObservedCLIVersion
}

func (a *observedReportAdapter) ReportIdentity() agent.ReportIdentity {
	return agent.ReportIdentity{Name: "observed-report-agent", Version: a.version.Load()}
}

func TestLiveReportDraftUsesObservedIdentity(t *testing.T) {
	const name = "observed-report-agent"
	if err := agent.Register(name, func(raw []byte) (agent.Adapter, error) {
		if len(raw) == 0 {
			return &observedReportAdapter{}, nil
		}
		a, err := fake.New(raw)
		return &observedReportAdapter{Adapter: a}, err
	}); err != nil {
		t.Fatal(err)
	}
	const driver = "observed-report-driver"
	if err := surface.Register(driver, func(*os.Root, []byte) (surface.Driver, error) {
		return nil, nil // No driver operation is needed to build a draft.
	}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, q := range []string{
		`INSERT INTO threads(id,scope,key,started_by,state,created_at,updated_at) VALUES(1,'scope','failure','owner','failed',1,1)`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(1,1,'observed-report-agent','failed',1,1)`,
		`INSERT INTO events(scope,thread,thread_id,time,kind,data) VALUES('scope','',1,1,'state','{"session":1,"from":"creating","to":"failed","reason":"private-reason /private/file"}')`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	confDir, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer confDir.Close()
	a := &observedReportAdapter{}
	c := &core.Core{Owners: map[string]control.ScopeOwner{}, Runner: &runner.Runner{Adapters: map[string]agent.Adapter{name: a}}}
	summaryConfig, err := json.Marshal(fake.Config{Command: []string{os.Args[0], "fake"}, Confines: true, Env: []string{"PATH=" + os.Getenv("PATH")}})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &instance.Config{ReportOffers: true, Drivers: map[string][]byte{driver: nil}, Adapters: map[string][]byte{name: summaryConfig}}
	fronts, err := frontEnds(root, confDir, cfg, st, c, &relay.Relay{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil || len(fronts) != 1 {
		t.Fatalf("front ends = %d, %v", len(fronts), err)
	}
	for _, version := range []string{"", "2.1.322", "0.163.0", "private-version"} {
		a.version.Store(version)
		draft, _, err := fronts[0].ReportDraft(context.Background(), 1, 1)
		if err != nil {
			t.Fatal(err)
		}
		want := version
		if want == "" || want == "private-version" {
			want = "unknown"
		}
		if !strings.Contains(draft.Markdown, "CLI version: "+want+"\n") {
			t.Fatalf("live draft lost observed identity: %s", draft.Markdown)
		}
		u, err := url.Parse(draft.URL)
		if err != nil || u.Query().Get("body") != draft.Markdown || strings.Contains(draft.Markdown, "private-") || strings.Contains(draft.Markdown, "/private/") {
			t.Fatal("draft identity wiring changed report filtering or URL body")
		}
	}
	for _, q := range []string{
		`INSERT INTO machines(key) VALUES('fixture-worker')`,
		`INSERT INTO threads(id,scope,key,started_by,state,machine,created_at,updated_at) VALUES(2,'scope','worker-fallback','owner','failed','fixture-worker',1,1),(3,'scope','worker-run','owner','failed','local',1,1),(4,'scope','local-run','owner','failed','fixture-worker',1,1),(5,'scope','unplaced','owner','failed',NULL,1,1)`,
		`INSERT INTO sessions(id,thread_id,agent,state,created_at,updated_at) VALUES(2,2,'observed-report-agent','failed',1,1),(3,3,'observed-report-agent','failed',1,1),(4,4,'observed-report-agent','failed',1,1),(5,5,'observed-report-agent','failed',1,1)`,
		`INSERT INTO events(pos,scope,thread,thread_id,time,kind,data) VALUES(2,'scope','',2,1,'state','{"session":2,"from":"creating","to":"failed","reason":"crashed"}'),(3,'scope','',3,1,'state','{"session":3,"from":"creating","to":"failed","reason":"crashed"}'),(4,'scope','',4,1,'state','{"session":4,"from":"creating","to":"failed","reason":"crashed"}'),(5,'scope','',5,1,'state','{"session":5,"from":"creating","to":"failed","reason":"crashed"}')`,
		`INSERT INTO session_machine_runs(session_id,machine,run,workspace,agent_config,phase) VALUES(3,'fixture-worker','run','','','done'),(4,'local','run','','','done')`,
	} {
		if _, err := st.DB.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	a.version.Store("2.1.322")
	for _, tc := range []struct {
		id      int64
		version string
	}{{1, "2.1.322"}, {2, "unknown"}, {3, "unknown"}, {4, "2.1.322"}, {5, "unknown"}} {
		draft, _, err := fronts[0].ReportDraft(context.Background(), tc.id, uint64(tc.id))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(draft.Markdown, "CLI version: "+tc.version+"\n") {
			t.Errorf("thread %d draft misattributes CLI version: %s", tc.id, draft.Markdown)
		}
		current, _, err := report.Load(context.Background(), st.DB, tc.id, liveReportIdentity(c.Runner), reportIssueURL)
		if err != nil || !strings.Contains(current.Markdown, "CLI version: "+tc.version+"\n") {
			t.Errorf("thread %d current draft misattributes CLI version: %s (%v)", tc.id, current.Markdown, err)
		}
		if tc.id == 1 || tc.id == 3 {
			summary, err := fronts[0].ReportSummary(context.Background(), tc.id, uint64(tc.id))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(summary.Markdown, "CLI version: "+tc.version+"\n") || !strings.Contains(summary.Markdown, "Optional agent summary") {
				t.Errorf("thread %d summary lost CLI provenance: %s", tc.id, summary.Markdown)
			}
		}
	}

	if got := reportIdentity(name); got.Name != name || got.Version != "" {
		t.Fatalf("offline identity inherited live information: %+v", got)
	}
	if got := liveReportIdentity(nil)(name); got.Version != "" {
		t.Fatalf("missing live runner invented version: %+v", got)
	}
	cfg.ReportOffers = false
	fronts, err = frontEnds(root, confDir, cfg, st, c, &relay.Relay{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil || fronts[0].ReportDraft != nil || fronts[0].ReportSummary != nil {
		t.Fatal("report off switch changed")
	}
}
