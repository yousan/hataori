package dashboard

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
)

type dashboardViewFixture struct {
	granted bool
	calls   int
}

func (p *dashboardViewFixture) Views() []control.PluginView {
	return []control.PluginView{{Plugin: "metrics", ID: "status", Audience: "owner", Title: control.PluginViewTitle{EN: "Status", JA: "状態"}}}
}
func (p *dashboardViewFixture) Granted(plugin, view string) bool {
	return p.granted && plugin == "metrics" && view == "status"
}
func (p *dashboardViewFixture) Read(_ context.Context, q control.PluginViewRequest) (control.PluginViewData, error) {
	p.calls++
	v := 0.0
	return control.PluginViewData{Metric: q.Query.Metric, Unit: "percent", Status: "ok", Series: []control.PluginViewSeries{{Host: "local", Points: []control.PluginViewPoint{{At: q.Query.From, Value: &v, Status: "ok"}}}}}, nil
}

func TestPluginViewHTTPUsesCentralOwnerAndExactGrant(t *testing.T) {
	f := newMemberBrowserFixture(t)
	p := &dashboardViewFixture{granted: true}
	f.c.PluginDashboard = p
	var logs bytes.Buffer
	f.c.Log = slog.New(slog.NewTextHandler(&logs, nil))
	owner, err := f.s.newSession(f.now.Add(time.Hour), "ada", control.WayLocal, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	path := PluginViewPath + "?plugin=metrics&view=status&metric=cpu_percent&from=100&to=100&step=60"
	for _, route := range []string{PluginViewsPath, path} {
		w := f.request(route, "GET", "Bearer", owner, "", f.s.local)
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("owner %s: %d %s", route, w.Code, w.Body.String())
		}
		if f.request(route, "GET", "", "", "", f.s.local).Code != 401 {
			t.Fatal("signed-out data accessible")
		}
	}
	f.decide(t, "approve")
	member := f.exchange(t, f.mint(t))
	for _, route := range []string{PluginViewsPath, path, PluginViewPath + "?plugin=metrics&view=status"} {
		if w := f.request(route, "GET", "Bearer", member, "", f.s.local); w.Code != 403 || strings.Contains(w.Body.String(), "cpu_percent") {
			t.Fatalf("member bypass or route did not reach central check: %d", w.Code)
		}
	}
	if !strings.Contains(logs.String(), "plugin views require the current owner") {
		t.Fatal("member refusal not centrally logged")
	}
	if p.calls != 1 {
		t.Fatal("refused browser reached plugin")
	}
	// Exercise the existing native HTTP handler without opening a listener.
	base, _ := url.Parse(NativeOrigin)
	a, _ := f.s.For("ada")
	native := &listener{way: NativeWay, base: base, native: &Native{Person: "ada", API: a}}
	for _, route := range []string{PluginViewsPath, path} {
		r := httptest.NewRequest("GET", route, nil)
		r.Host = base.Host
		r.Header.Set("Origin", NativeOrigin)
		w := httptest.NewRecorder()
		f.s.handler(native).ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("native owner refused: %d %s", w.Code, w.Body.String())
		}
	}
	p.granted = false
	if w := f.request(PluginViewsPath, "GET", "Bearer", owner, "", f.s.local); w.Code != 200 || strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatal("revoked view still discovered")
	}
	if w := f.request(path, "GET", "Bearer", owner, "", f.s.local); w.Code != 403 || strings.Contains(w.Body.String(), "series") {
		t.Fatal("revoked data still served")
	}
	if !nativeRoute("HEAD", PluginViewPath) || nativeRoute("POST", PluginViewPath) || memberReadRoute("/api/pluginview/other") {
		t.Fatal("read admission widened beyond exact view paths")
	}
}
