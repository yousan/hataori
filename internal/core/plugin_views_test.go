package core

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/people"
)

type fixturePluginViews struct {
	granted  bool
	calls    int
	after    func()
	deadline time.Duration
}

func (p *fixturePluginViews) Views() []control.PluginView {
	return []control.PluginView{{Plugin: "metrics", ID: "status", Audience: "owner", Title: control.PluginViewTitle{EN: "Status", JA: "状態"}}}
}
func (p *fixturePluginViews) Granted(plugin, view string) bool {
	return p.granted && plugin == "metrics" && view == "status"
}
func (p *fixturePluginViews) Read(ctx context.Context, r control.PluginViewRequest) (control.PluginViewData, error) {
	p.calls++
	if d, ok := ctx.Deadline(); ok {
		p.deadline = time.Until(d)
	}
	if p.after != nil {
		p.after()
	}
	v := 12.0
	return control.PluginViewData{Metric: r.Query.Metric, Unit: "percent", Status: "ok", Series: []control.PluginViewSeries{{Host: "local", Points: []control.PluginViewPoint{{At: r.Query.From, Value: &v, Status: "ok"}}}}}, nil
}

func TestPluginViewsCentralOwnerAndExactGrant(t *testing.T) {
	f := newFixture(t, fakeOwner{})
	p := &fixturePluginViews{granted: true}
	f.core.PluginDashboard = p
	ctx := context.Background()
	r := control.PluginViewRequest{Plugin: "metrics", View: "status", Query: control.PluginViewQuery{Metric: "cpu_percent", From: 100, To: 100, Step: 60}}
	for _, caller := range []control.Caller{{Principal: "member", May: control.OpRead}, {May: control.OpRead}, {Principal: "owner"}, {Principal: "owner", May: control.OpRead, NoText: true}, {Principal: "owner", May: control.OpRead, Limit: &control.Limit{Operations: []string{"Threads"}}}} {
		a := f.core.As(caller)
		if _, err := a.PluginViews(ctx); !errors.Is(err, control.ErrForbidden) {
			t.Fatal("discovery bypassed central owner/operation/no-text checks")
		}
		if _, err := a.PluginView(ctx, r); !errors.Is(err, control.ErrForbidden) {
			t.Fatal("data bypassed central owner/operation/no-text checks")
		}
	}
	if p.calls != 0 {
		t.Fatal("refused caller reached plugin")
	}
	if !strings.Contains(f.log.String(), "PluginViews") || !strings.Contains(f.log.String(), "PluginView") {
		t.Fatal("refusals were not logged")
	}
	if v, err := f.owner.PluginViews(ctx); err != nil || len(v) != 1 {
		t.Fatalf("owner discovery: %+v %v", v, err)
	}
	if d, err := f.owner.PluginView(ctx, r); err != nil || len(d.Series) != 1 {
		t.Fatalf("owner data: %+v %v", d, err)
	}
	if p.deadline <= 0 || p.deadline > 15*time.Second {
		t.Fatalf("unbounded plugin deadline: %v", p.deadline)
	}
	for _, bad := range []control.PluginViewRequest{{Plugin: "other", View: "status", Query: r.Query}, {Plugin: "metrics", View: "other", Query: r.Query}} {
		if _, err := f.owner.PluginView(ctx, bad); !errors.Is(err, control.ErrForbidden) {
			t.Fatal("view grant confused plugin/view identities")
		}
	}
	p.granted = false
	if v, err := f.owner.PluginViews(ctx); err != nil || len(v) != 0 {
		t.Fatal("revoked view remains discoverable")
	}
	if _, err := f.owner.PluginView(ctx, r); !errors.Is(err, control.ErrForbidden) {
		t.Fatal("revoked grant still served data")
	}
	if f.runner.Calls() != "" {
		t.Fatal("presentation read acted on a worker")
	}
}

func TestPluginViewRechecksOwnerAndGrantAfterRead(t *testing.T) {
	for _, change := range []string{"owner", "grant"} {
		t.Run(change, func(t *testing.T) {
			f := newFixture(t, fakeOwner{})
			p := &fixturePluginViews{granted: true}
			f.core.PluginDashboard = p
			p.after = func() {
				if change == "owner" {
					f.core.People = people.New(nil, "new-owner", nil)
				} else {
					p.granted = false
				}
			}
			d, err := f.owner.PluginView(context.Background(), control.PluginViewRequest{Plugin: "metrics", View: "status", Query: control.PluginViewQuery{Metric: "cpu_percent", From: 100, To: 100, Step: 60}})
			if !errors.Is(err, control.ErrForbidden) || len(d.Series) != 0 {
				t.Fatal("in-flight read retained revoked authority")
			}
		})
	}
}
