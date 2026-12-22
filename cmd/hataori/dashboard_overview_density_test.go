package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
)

// Only synthetic same-origin responses: no daemon, account, config or provider.
func TestDashboardOverviewDensity(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"en", "ja"} {
		t.Run(lang, func(t *testing.T) {
			t.Run("with-output", func(t *testing.T) { dashboardOverviewDensity(t, lang, true) })
			t.Run("without-output", func(t *testing.T) { dashboardOverviewDensity(t, lang, false) })
		})
	}
}

func dashboardOverviewDensity(t *testing.T, lang string, hasOutput bool) {
	last := strings.Repeat("Synthetic output with a deliberately long explanation. ", 8) + "End of full output."
	if lang == "ja" {
		last = strings.Repeat("合成データの確認結果です。長い出力の全文を保持して表示を確認します。", 8) + "全文の末尾。"
	}
	if !hasOutput {
		last = ""
	}
	threads := make([]map[string]any, 24)
	for i := range threads {
		title := fmt.Sprintf("Synthetic work %d", i+1)
		if lang == "ja" {
			title = fmt.Sprintf("合成作業 %d", i+1)
		}
		if i == 1 || !hasOutput {
			title = strings.Repeat(title+" ", 20)
		}
		threads[i] = map[string]any{"id": i + 1, "scope": "synthetic", "state": "idle", "links": []any{}, "title": title, "last": last, "repo": "https://example.test/project", "created": "2026-01-01T00:00:00Z", "updated": "2026-01-01T00:00:00Z", "requests": []any{}, "agent": "fixture-agent", "model": "fixture-model", "context": map[string]any{"used": 10, "size": 100}, "tokens": map[string]any{"today": 20}}
	}
	pageDir := os.Getenv("HATAORI_OVERVIEW_PAGE")
	if pageDir == "" {
		pageDir = "../../internal/dashboard/page"
	}
	files := http.FileServer(http.Dir(pageDir))
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			files.ServeHTTP(w, r)
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			t.Errorf("unexpected mutation: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		answer := func(v any) { json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/api/me":
			answer(map[string]any{"person": "synthetic-person", "way": "web", "passkey": false})
		case "/api/threads":
			answer(threads)
		case "/api/thread":
			n, _ := strconv.Atoi(r.URL.Query().Get("thread"))
			if n < 1 || n > len(threads) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			answer(threads[n-1])
		case "/api/scopes":
			answer([]any{map[string]any{"key": "synthetic", "name": "#Synthetic"}})
		case "/api/layout", "/api/limits", "/api/clients", "/api/threadevents", "/api/pluginviews":
			answer([]any{})
		case "/api/act/may", "/api/operate/may":
			answer(map[string]any{"may": false})
		case "/api/dashboard-access":
			answer(map[string]any{"may_decide": false})
		case "/api/hostterminals":
			w.WriteHeader(http.StatusForbidden)
		case "/api/workspace":
			answer(map[string]any{"branch": "synthetic-work", "base": "main", "added": 0, "removed": 0, "uncommitted": 0, "unpushed": 0})
		case "/api/events":
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, ": synthetic fixture\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case "/api/terminal":
			w.WriteHeader(http.StatusNotFound)
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(s.Close)
	b := newBrowser(t, "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1")
	b.call("Page.enable", map[string]any{})
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1280, "height": 800, "deviceScaleFactor": 1, "mobile": false})
	b.call("Page.navigate", map[string]any{"url": s.URL + "/?lang=" + lang})
	b.until("Overview entry", `!!document.querySelector('[data-app-view=overview]')`)
	b.click(`[data-app-view=overview]`)
	b.until("24 synthetic current threads", `document.querySelectorAll('.dashboard-overview tr[data-thread]').length===24 && document.querySelector('[data-overview-show=active]').getAttribute('aria-pressed')==='true'`)
	if !hasOutput {
		b.until("empty output column omitted", `document.querySelector('.dashboard-overview .all-threads').dataset.columns==='state number title age'`)
		var widths struct{ Title, Age, Table float64 }
		b.eval(`(() => {const table=document.querySelector('.dashboard-overview .all-threads');return {
			title:table.querySelector('th[data-col=title]').getBoundingClientRect().width,
			age:table.querySelector('th[data-col=age]').getBoundingClientRect().width,
			table:table.getBoundingClientRect().width};})()`, &widths)
		t.Logf("1280x800 without output: %+v", widths)
		// Title must remain wider than age and retain most of the available
		// space. The age comparison alone also passes the former 40% regression.
		if widths.Title <= widths.Age || widths.Title <= widths.Table/2 {
			t.Fatalf("without output, title must dominate the metadata columns: %+v", widths)
		}
		channelScreenshot(t, b, "overview-density-without-output-"+lang)
		return
	}
	channelScreenshot(t, b, "overview-density-"+lang)
	var metrics struct {
		Visible int
		Height  float64
		Title   float64
		Last    float64
		Clamped bool
	}
	b.eval(`(() => {
		const table=document.querySelector('.dashboard-overview .all-threads'), panel=table.closest('main');
		const rows=[...table.querySelectorAll('tr[data-thread]')];
		const bottom=Math.min(innerHeight,panel.getBoundingClientRect().bottom);
		return {visible:rows.filter(e=>e.getBoundingClientRect().bottom<=bottom).length,
			height:Math.max(...rows.map(e=>e.getBoundingClientRect().height)),
			title:table.querySelector('th[data-col=title]').getBoundingClientRect().width,
			last:table.querySelector('th[data-col=last]').getBoundingClientRect().width,
			clamped:rows.every(e=>{const p=e.querySelector('[data-col=last] .cell-preview');return p && p.getBoundingClientRect().height<=parseFloat(getComputedStyle(p).lineHeight)*2+1})};
	})()`, &metrics)
	t.Logf("1280x800 density: %+v", metrics)
	if metrics.Visible < 15 || !metrics.Clamped || metrics.Last < metrics.Title {
		t.Fatalf("Overview needs at least 15 complete rows, two-line output, and balanced text columns: %+v", metrics)
	}
	b.until("full last output retained in the cell and tooltip", `(() => {const e=document.querySelector('.dashboard-overview td[data-col=last]');return e.textContent===`+js(last)+` && e.title===`+js(last)+`})()`)
	// CSS clipping must not remove the complete text from the accessibility tree.
	var ax struct {
		Nodes []struct {
			Ignored bool
			Name    struct{ Value string }
		}
	}
	if err := json.Unmarshal(b.call("Accessibility.getFullAXTree", map[string]any{}), &ax); err != nil {
		t.Fatal(err)
	}
	accessible := false
	for _, n := range ax.Nodes {
		accessible = accessible || !n.Ignored && n.Name.Value == last
	}
	if !accessible {
		t.Fatal("full last output missing from accessibility tree")
	}
	b.eval(`document.querySelector('.dashboard-overview tr[data-thread="1"] .row-open').focus();true`, nil)
	b.key("Enter", "Enter", 13, 0, "\r")
	b.until("keyboard row navigation reaches full output", `document.querySelector('[data-app-panel=work]').dataset.active==='true' && !!document.querySelector('[data-work-summary="1"] .work-last')`)
	b.click(`[data-work-summary="1"] .work-last summary`)
	b.until("expanded full output", `document.querySelector('[data-work-summary="1"] .work-last[open] p')?.textContent===`+js(last))
	b.click(`[data-app-view=overview]`)
	b.click(`[data-overview-technical]`)
	b.until("all detailed columns remain available", `document.querySelector('.dashboard-overview .all-threads').dataset.columns==='state number title agent age context tokens branch changes unpushed last'`)
	channelScreenshot(t, b, "overview-density-detailed-"+lang)
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 390, "height": 844, "deviceScaleFactor": 1, "mobile": true})
	b.until("narrow Detailed columns scroll inside Overview", `document.documentElement.scrollWidth<=390 && document.querySelector('.dashboard-overview').scrollWidth>document.querySelector('.dashboard-overview').clientWidth`)
	b.click(`[data-overview-technical]`)
	b.until("narrow default columns and horizontal headings", `document.documentElement.scrollWidth<=390 && document.querySelector('.dashboard-overview .all-threads').dataset.columns==='state number title last age' && [...document.querySelectorAll('.dashboard-overview th[data-col]')].every(e=>getComputedStyle(e).whiteSpace==='nowrap')`)
	channelScreenshot(t, b, "overview-density-narrow-"+lang)
	// The page's narrow state follows the window through a media-query
	// change event, later than the CSS the checks above read: open the row
	// only once the page has switched to its narrow layout, as the
	// navigation test does.
	b.until("narrow layout", `!!document.querySelector('.shell.narrow')`)
	b.click(`.dashboard-overview tr[data-thread="1"] .row-open`)
	b.until("narrow row still opens Work", `document.querySelector('[data-app-panel=work]').dataset.active==='true' && !!document.querySelector('[data-work-summary="1"]')`)
}
