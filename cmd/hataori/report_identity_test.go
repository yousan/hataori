package main

import (
	"context"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yousan/hataori/internal/agent"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/instance"
	"github.com/yousan/hataori/internal/relay"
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
	if err := agent.Register(name, func([]byte) (agent.Adapter, error) {
		return &observedReportAdapter{}, nil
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
	cfg := &instance.Config{ReportOffers: true, Drivers: map[string][]byte{driver: nil}}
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
