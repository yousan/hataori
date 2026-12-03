package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/wire"
)

func TestPluginDashboardOwnerDataUsesExistingTokenConnection(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "state"), 0700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	logbuf := &logBuffer{}
	log := slog.New(slog.NewTextHandler(logbuf, nil))
	view := control.PluginView{Plugin: "metrics", ID: "status", Title: control.PluginViewTitle{EN: "Status", JA: "状態"}, Audience: "owner"}
	g := Grant{ID: "metrics", Scopes: []string{"s"}, Operations: []string{"Threads"}, DashboardViews: []control.PluginView{view}}
	d := NewDispatcher([]Grant{g}, log)
	c := &core.Core{Store: st, People: people.New([]people.Person{{Name: "owner", IDs: []string{"plugin:metrics"}}}, "owner", nil), PluginDashboard: d, Log: log}
	owner := c.As(control.Caller{Principal: "owner", May: control.OpRead})
	srv, err := wire.Listen(root, owner, log)
	if err != nil {
		t.Fatal(err)
	}
	srv.Peered = func(a control.API, p *wire.Peer) { d.Peered(a, p) }
	done := make(chan struct{})
	go func() { srv.Serve(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	token, err := srv.Issue(BindAs(c.As)(g.Caller()))
	if err != nil {
		t.Fatal(err)
	}
	called := make(chan control.PluginViewCall, 4)
	client, err := wire.DialTokenHandler(root, token, func(_ context.Context, op string, raw json.RawMessage) (any, error) {
		if op != control.OpPluginView {
			return nil, nil
		}
		if strings.Contains(string(raw), "principal") || strings.Contains(string(raw), `"text"`) {
			return nil, errors.New("unexpected conversation data")
		}
		var r control.PluginViewCall
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, err
		}
		called <- r
		if r.Query.Metric == "oversized" {
			return map[string]string{"unit": strings.Repeat("x", control.MaxPluginViewBytes*2)}, nil
		}
		v := 0.0
		return control.PluginViewData{Metric: r.Query.Metric, Unit: "percent", Status: "partial", Series: []control.PluginViewSeries{{Host: "local", Points: []control.PluginViewPoint{{At: r.Query.From, Value: &v, Status: "ok"}, {At: r.Query.From + r.Query.Step, Status: "missing", Reason: "sample_missed"}}}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	// plugin_started is the explicit registration barrier, not a timing sleep.
	for end := time.Now().Add(time.Second); d.conn("metrics") == nil; {
		if time.Now().After(end) {
			t.Fatal("plugin did not connect")
		}
		time.Sleep(time.Millisecond)
	}
	api, err := wire.Dial(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { api.Close() })
	views, err := api.PluginViews(ctx)
	if err != nil || len(views) != 1 {
		t.Fatalf("discovery: %+v %v", views, err)
	}
	r := control.PluginViewRequest{Plugin: "metrics", View: "status", Query: control.PluginViewQuery{Metric: "cpu_percent", From: 100, To: 160, Step: 60}}
	data, err := api.PluginView(ctx, r)
	if err != nil || len(data.Series) != 1 || data.Series[0].Points[1].Value != nil {
		t.Fatalf("data: %+v %v", data, err)
	}
	request := <-called
	if request.Left <= 0 || request.Left > 15000 || request.View != "status" {
		t.Fatalf("unbounded/wrong plugin request: %+v", request)
	}
	// Even mapped to the owner, the no-text/limited plugin cannot acquire
	// owner dashboard operations; exposing a view adds no reciprocal grant.
	if _, err := client.PluginViews(ctx); !errors.Is(err, control.ErrForbidden) {
		t.Fatal("plugin caller acquired discovery")
	}
	memberToken, err := srv.Issue(c.As(control.Caller{Principal: "member", May: control.OpRead}))
	if err != nil {
		t.Fatal(err)
	}
	member, err := wire.DialToken(root, memberToken)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { member.Close() })
	if _, err := member.PluginView(ctx, r); !errors.Is(err, control.ErrForbidden) {
		t.Fatal("non-owner acquired view data")
	}
	d.SetDashboardViews(nil)
	if views, err := api.PluginViews(ctx); err != nil || len(views) != 0 {
		t.Fatal("revoked view still discovered")
	}
	if _, err := api.PluginView(ctx, r); !errors.Is(err, control.ErrForbidden) {
		t.Fatal("revoked view still read")
	}
	d.SetDashboardViews([]Grant{g})
	oversized := r
	oversized.Query.Metric = "oversized"
	frameStart := time.Now()
	if _, err := api.PluginView(ctx, oversized); err == nil || time.Since(frameStart) > time.Second {
		t.Fatalf("oversized plugin frame not promptly refused: %v elapsed=%v logs=%s", err, time.Since(frameStart), logbuf.String())
	}
	client.Close()
	start := time.Now()
	if _, err := api.PluginView(ctx, r); err == nil || time.Since(start) > time.Second {
		t.Fatal("stopped plugin was not promptly unavailable")
	}
	if _, err := api.Threads(ctx, control.Filter{}); err != nil {
		t.Fatal("plugin failure broke other dashboard reads")
	}
}
