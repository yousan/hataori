package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/core"
	"github.com/yousan/hataori/internal/people"
	"github.com/yousan/hataori/internal/plugin"
	"github.com/yousan/hataori/internal/store"
	"github.com/yousan/hataori/internal/wire"
)

// Disposable browser + core + token-bound synthetic plugin. No daemon,
// real plugin executable, provider, host discovery or real configuration.
func TestDashboardPluginViews(t *testing.T) {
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
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	view := control.PluginView{Plugin: "synthetic", ID: "status", Audience: "owner", Title: control.PluginViewTitle{EN: "Status", JA: "状態"}, Metrics: []control.PluginViewMetric{{ID: "cpu_percent", Title: control.PluginViewTitle{EN: "CPU", JA: "CPU"}}}}
	g := plugin.Grant{ID: "synthetic", Scopes: []string{"synthetic"}, Operations: []string{"Threads"}, DashboardViews: []control.PluginView{view}}
	d := plugin.NewDispatcher([]plugin.Grant{g}, log)
	d.SetDashboardViews(nil)
	c := &core.Core{Store: st, People: people.New(nil, "owner", nil), PluginDashboard: d, Log: log}
	owner := c.As(control.Caller{Principal: "owner", May: control.OpRead})
	w, err := wire.Listen(root, owner, log)
	if err != nil {
		t.Fatal(err)
	}
	w.Peered = func(a control.API, p *wire.Peer) { d.Peered(a, p) }
	done := make(chan struct{})
	go func() { w.Serve(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	token, err := w.Issue(plugin.BindAs(c.As)(g.Caller()))
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int64
	var slow atomic.Bool
	var invalid atomic.Bool
	connect := func() *wire.Client {
		t.Helper()
		client, e := wire.DialTokenHandler(root, token, func(ctx context.Context, op string, raw json.RawMessage) (any, error) {
			if op != control.OpPluginView {
				return nil, nil
			}
			var call control.PluginViewCall
			if err := json.Unmarshal(raw, &call); err != nil {
				return nil, err
			}
			calls.Add(1)
			if invalid.Load() {
				return control.PluginViewData{Metric: call.Query.Metric, Unit: "percent", Status: "unavailable", Series: nil}, nil
			}
			if slow.Load() {
				select {
				case <-ctx.Done():
				case <-time.After(time.Duration(call.Left) * time.Millisecond):
				}
				return nil, errors.New("synthetic_unavailable")
			}
			points := []control.PluginViewPoint{}
			count := (call.Query.To-call.Query.From)/call.Query.Step + 1
			for i := int64(0); i < count; i++ {
				v := float64((i % 12) * 4)
				point := control.PluginViewPoint{At: call.Query.From + i*call.Query.Step, Value: &v, Status: "ok"}
				if i == count/2 {
					point.Value = nil
					point.Status = "missing"
				}
				points = append(points, point)
			}
			return control.PluginViewData{Metric: call.Query.Metric, Unit: "percent", Status: "partial", Series: []control.PluginViewSeries{{Host: "local", Points: points}}}, nil
		})
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { client.Close() })
		return client
	}
	client := connect()
	var signedOut, nonOwner atomic.Bool
	var memberDiscoveryRefusals atomic.Int64
	var mutations atomic.Int64
	files := http.FileServer(http.Dir("../../internal/dashboard/page"))
	s := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			files.ServeHTTP(out, r)
			return
		}
		if r.Method != "GET" {
			mutations.Add(1)
			out.WriteHeader(403)
			return
		}
		if signedOut.Load() || r.Header.Get("Authorization") != "Bearer synthetic-plugin-owner" {
			out.WriteHeader(401)
			return
		}
		api := owner
		if nonOwner.Load() {
			api = c.As(control.Caller{Principal: "member", May: control.OpRead})
		}
		answer := func(v any, err error) {
			if errors.Is(err, control.ErrForbidden) {
				out.WriteHeader(403)
			} else if err != nil {
				out.WriteHeader(503)
			} else {
				out.Header().Set("Content-Type", "application/json")
				json.NewEncoder(out).Encode(v)
			}
		}
		switch r.URL.Path {
		case "/api/pluginviews":
			v, e := api.PluginViews(r.Context())
			if nonOwner.Load() && errors.Is(e, control.ErrForbidden) {
				memberDiscoveryRefusals.Add(1)
			}
			answer(v, e)
		case "/api/pluginview":
			q := r.URL.Query()
			integer := func(k string) int64 { v, _ := strconv.ParseInt(q.Get(k), 10, 64); return v }
			v, e := api.PluginView(r.Context(), control.PluginViewRequest{Plugin: q.Get("plugin"), View: q.Get("view"), Query: control.PluginViewQuery{Metric: q.Get("metric"), From: integer("from"), To: integer("to"), Step: integer("step"), Host: q.Get("host")}})
			answer(v, e)
		case "/api/me":
			answer(map[string]any{"person": "synthetic-owner", "way": "local"}, nil)
		case "/api/act/may", "/api/operate/may", "/api/dashboard-access":
			answer(map[string]bool{"may": false}, nil)
		case "/api/events":
			out.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(out, ": synthetic\n\n")
			out.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/api/hostterminals":
			out.WriteHeader(403)
		default:
			answer([]any{}, nil)
		}
	}))
	t.Cleanup(s.Close)
	b := newBrowser(t, "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1")
	b.timeout = 20 * time.Second
	b.call("Page.enable", map[string]any{})
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1280, "height": 800, "deviceScaleFactor": 1, "mobile": false})
	b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": `localStorage.setItem('hataori-session','synthetic-plugin-owner');localStorage.setItem('hataori.theme','light');window.__errors=[];addEventListener('error',e=>__errors.push(e.message));`})
	b.call("Page.navigate", map[string]any{"url": s.URL + "/?lang=ja"})
	capture := func(name string) {
		t.Helper()
		b.eval(`document.activeElement?.blur();document.fonts.ready.then(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>resolve(true)))))`, nil)
		channelScreenshot(t, b, name)
	}
	b.until("unchanged absent-view navigation", `document.querySelectorAll('.application-nav button').length===3 && !document.querySelector('[data-plugin-tab]') && document.querySelector('.me-name')?.textContent==='synthetic-owner' && document.querySelector('[data-live=on]')`)
	capture("plugin-absent-ja-light-1280x800")
	d.SetDashboardViews([]plugin.Grant{g})
	b.until("Status immediately after Overview", `[...document.querySelectorAll('.application-nav button')].map(e=>e.dataset.appView).join(',')==='work,overview,plugin:synthetic:status,settings' && document.querySelector('[data-plugin-tab]').textContent.trim()==='状態'`)
	b.eval(`document.querySelector('[data-plugin-tab]').focus();true`, nil)
	b.key("Enter", "Enter", 13, 0, "\r")
	b.until("real control-connection series and truthful gaps", `document.querySelector('.plugin-dashboard')?.dataset.pluginState==='ready' && document.querySelectorAll('.plugin-chart circle').length===60 && document.querySelectorAll('.plugin-chart polyline').length===2 && document.querySelector('.plugin-chart tbody tr:first-child td:nth-child(2)')?.textContent==='0'`)
	if calls.Load() == 0 {
		t.Fatal("screen did not read existing plugin control connection")
	}
	capture("plugin-status-ja-light-1280x800")
	b.eval(`document.documentElement.dataset.theme='dark';true`, nil)
	capture("plugin-status-ja-dark-1280x800")
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 375, "height": 812, "deviceScaleFactor": 1, "mobile": false})
	b.eval(`document.querySelector('[data-app-view=settings]').focus();true`, nil)
	b.key("Tab", "Tab", 9, 8, "")
	b.until("narrow keyboard reaches Status", `document.activeElement===document.querySelector('[data-plugin-tab]')`)
	b.key("Enter", "Enter", 13, 0, "\r")
	b.until("narrow chart fits", `document.querySelector('.plugin-chart svg').getBoundingClientRect().width<=375 && document.documentElement.scrollWidth<=375`)
	capture("plugin-status-ja-dark-narrow")
	invalid.Store(true)
	b.until("malformed plugin arrays unavailable without render crash", `document.querySelector('.plugin-dashboard')?.dataset.pluginState==='unavailable' && !document.querySelector('.plugin-chart') && !!document.querySelector('[data-app-view=overview]')`)
	invalid.Store(false)
	b.until("valid series recovers after malformed response", `document.querySelector('.plugin-dashboard')?.dataset.pluginState==='ready'`)
	d.SetDashboardViews(nil)
	b.until("revocation clears data and removes tab", `!document.querySelector('[data-plugin-tab]') && !document.querySelector('.plugin-chart')`)
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1280, "height": 800, "deviceScaleFactor": 1, "mobile": false})
	b.eval(`document.documentElement.dataset.theme='light';true`, nil)
	b.until("absent navigation remains unchanged", `[...document.querySelectorAll('.application-nav button')].map(e=>e.dataset.appView).join(',')==='work,overview,settings' && document.querySelector('.shell').dataset.layout==='wide'`)
	capture("plugin-removed-ja-light-1280x800")
	if dir := os.Getenv("HATAORI_CHANNEL_SCREENSHOTS"); dir != "" {
		load := func(name string) interface{ At(int, int) color.Color } {
			f, e := os.Open(filepath.Join(dir, name+".png"))
			if e != nil {
				t.Fatal(e)
			}
			defer f.Close()
			image, e := png.Decode(f)
			if e != nil {
				t.Fatal(e)
			}
			return image
		}
		before, after := load("plugin-absent-ja-light-1280x800"), load("plugin-removed-ja-light-1280x800")
		for y := 0; y < 32; y++ {
			for x := 0; x < 1280; x++ {
				r, g, b, a := before.At(x, y).RGBA()
				rr, gg, bb, aa := after.At(x, y).RGBA()
				if r != rr || g != gg || b != bb || a != aa {
					t.Fatalf("absent-view topbar changed pixel at %d,%d", x, y)
				}
			}
		}
	}
	d.SetDashboardViews([]plugin.Grant{g})
	b.until("regranted tab", `!!document.querySelector('[data-plugin-tab]')`)
	b.click(`[data-plugin-tab]`)
	b.until("regranted data", `document.querySelector('.plugin-dashboard')?.dataset.pluginState==='ready'`)
	client.Close()
	b.until("stopped plugin unavailable with no old series", `document.querySelector('.plugin-dashboard')?.dataset.pluginState==='unavailable' && !document.querySelector('.plugin-chart')`)
	b.click(`[data-app-view=overview]`)
	b.until("Overview still works", `document.querySelector('[data-app-panel=overview]')?.dataset.active==='true'`)
	client = connect()
	b.click(`[data-plugin-tab]`)
	b.until("reconnected data", `document.querySelector('.plugin-dashboard')?.dataset.pluginState==='ready'`)
	slow.Store(true)
	start := time.Now()
	b.until("slow plugin loses its lease within 15 seconds", `document.querySelector('.plugin-dashboard')?.dataset.pluginState==='unavailable' && !document.querySelector('.plugin-chart')`)
	if time.Since(start) > 16*time.Second {
		t.Fatal("unavailable exceeded 15-second lease plus browser observation margin")
	}
	slow.Store(false)
	nonOwner.Store(true)
	b.until("non-owner has no view or data", `!document.querySelector('[data-plugin-tab]') && !document.querySelector('.plugin-chart')`)
	// Observe more than two discovery intervals after refusal. At most one old
	// request and one revision-triggered recheck may reach the central guard.
	b.eval(`new Promise(resolve=>setTimeout(()=>resolve(true),11000))`, nil)
	if n := memberDiscoveryRefusals.Load(); n < 1 || n > 2 {
		t.Fatalf("member discovery must stop after refusal, got %d refused reads", n)
	}
	nonOwner.Store(false)
	b.call("Page.navigate", map[string]any{"url": s.URL + "/?lang=ja"})
	b.until("owner metadata restored", `!!document.querySelector('[data-plugin-tab]')`)
	b.click(`[data-plugin-tab]`)
	b.until("owner data restored", `document.querySelector('.plugin-dashboard')?.dataset.pluginState==='ready'`)
	signedOut.Store(true)
	b.until("sign-out clears plugin data", `!document.querySelector('[data-plugin-tab]') && !document.querySelector('.plugin-chart')`)
	signedOut.Store(false)
	b.call("Page.navigate", map[string]any{"url": s.URL + "/?lang=en"})
	b.until("English Status tab", `document.querySelector('[data-plugin-tab]')?.textContent.trim()==='Status'`)
	b.click(`[data-plugin-tab]`)
	b.until("English data controls", `document.querySelector('.plugin-dashboard')?.dataset.pluginState==='ready' && document.querySelector('.plugin-controls').textContent.includes('Time range')`)
	if mutations.Load() != 0 {
		t.Fatal("view attempted worker/settings mutations")
	}
	b.until("no page script errors", `__errors.length===0`)
}
