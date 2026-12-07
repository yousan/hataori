package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Isolate the density test's navigation transition using the shipped page and
// browser fixture. All API data is synthetic; no daemon or service is started.
func TestDashboardNarrowOverviewToWork(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"en", "ja"} {
		t.Run(lang, func(t *testing.T) {
			for _, scheme := range []string{"light", "dark"} {
				t.Run(scheme, func(t *testing.T) { dashboardNarrowWorkRepro(t, lang, scheme, "") })
			}
		})
	}
}

func dashboardNarrowWorkRepro(t *testing.T, lang, scheme, broken string) string {
	threads := make([]map[string]any, 24)
	for i := range threads {
		threads[i] = map[string]any{
			"id": i + 1, "scope": "synthetic", "state": "idle", "links": []any{},
			"title": fmt.Sprintf("Synthetic work %d", i+1), "last": fmt.Sprintf("Synthetic output for work %d", i+1),
			"repo": "https://example.test/project", "created": "2026-01-01T00:00:00Z", "updated": "2026-01-01T00:00:00Z",
			"requests": []any{}, "events": []any{}, "agent": "fixture-agent", "model": "fixture-model",
			"context": map[string]any{"used": 10, "size": 100}, "tokens": map[string]any{"today": 20},
		}
	}
	files := http.FileServer(http.Dir("../../internal/dashboard/page"))
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			files.ServeHTTP(w, r)
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			t.Error("unexpected fixture mutation")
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
			t.Error("unexpected fixture request")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(s.Close)
	b := newBrowser(t, "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1")
	b.call("Page.enable", map[string]any{})
	// Hold only the application's narrow-query notification. CSS still changes
	// immediately, making the old CSS-only readiness check deterministic.
	b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": `(() => {
		const original=window.matchMedia.bind(window);
		window.matchMedia=query=>{
			const media=original(query);
			if(query!=='(max-width: 720px)')return media;
			const add=media.addEventListener.bind(media);
			media.addEventListener=(type,listener,options)=>add(type,type==='change'?event=>{
				window.releaseNarrowChange=()=>listener(event);
			}:listener,options);
			return media;
		};
	})()`})
	b.call("Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{{"name": "prefers-color-scheme", "value": scheme}}})
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1280, "height": 800, "deviceScaleFactor": 1, "mobile": false})
	b.call("Page.navigate", map[string]any{"url": s.URL + "/?lang=" + lang})
	narrowWorkWait(t, b, "wide Overview entry in selected language and appearance", `document.documentElement.lang===`+js(lang)+` && matchMedia('(prefers-color-scheme: dark)').matches===`+js(scheme == "dark")+` && visible(document.querySelector('[data-app-view=overview]'))`)
	narrowWorkClick(t, b, `[data-app-view=overview]`)
	narrowWorkWait(t, b, "wide Overview with 24 fixture rows", `visible(document.querySelector('[data-app-panel=overview]')) && document.querySelectorAll('.dashboard-overview tr[data-thread]').length===24 && !document.querySelector('.shell.narrow')`)
	// Preserve the density fixture's earlier keyboard-open/expand/return path:
	// thread 1 is already selected when it is reopened after the resize.
	b.eval(`document.querySelector('.dashboard-overview tr[data-thread="1"] .row-open').focus();true`, nil)
	b.key("Enter", "Enter", 13, 0, "\r")
	narrowWorkWait(t, b, "wide keyboard row opens thread 1", `visible(document.querySelector('[data-app-panel=work]')) && visible(document.querySelector('[data-work-summary="1"] .work-last'))`)
	narrowWorkClick(t, b, `[data-work-summary="1"] .work-last summary`)
	narrowWorkWait(t, b, "wide expanded full output", `document.querySelector('[data-work-summary="1"] .work-last[open] p')?.textContent==='Synthetic output for work 1'`)
	narrowWorkClick(t, b, `[data-app-view=overview]`)
	narrowWorkClick(t, b, `[data-overview-technical]`)
	narrowWorkWait(t, b, "wide Detailed columns", `document.querySelector('.dashboard-overview')?.dataset.technical==='true' && !!document.querySelector('.dashboard-overview th[data-col=agent]')`)
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 390, "height": 844, "deviceScaleFactor": 1, "mobile": true})
	narrowWorkWait(t, b, "CSS resized before application notification", `innerWidth===390 && !document.querySelector('.shell.narrow') && typeof window.releaseNarrowChange==='function'`)
	narrowWorkClick(t, b, `[data-overview-technical]`)
	narrowWorkWait(t, b, "narrow default columns and first thread", `document.querySelector('.dashboard-overview')?.dataset.technical==='false' && document.querySelector('.dashboard-overview tbody tr[data-thread]')?.dataset.thread==='1' && visible(document.querySelector('.dashboard-overview tr[data-thread="1"] .row-open'))`)
	if broken != "layout" {
		b.eval(`window.releaseNarrowChange();true`, nil)
		// This is the synchronization added to the density fixture by #1399.
		narrowWorkWait(t, b, "narrow application layout", `!!document.querySelector('.shell.narrow')`)
	}
	if broken == "click" {
		// Test-only negative control: block the row click before React sees it.
		b.eval(`document.addEventListener('click', e => {if(e.target.closest('.dashboard-overview .row-open')) {e.preventDefault();e.stopImmediatePropagation()}}, true); true`, nil)
	}
	checkTransition := func(reporter browserTest) {
		narrowWorkClick(reporter, b, `.dashboard-overview tr[data-thread="1"] .row-open`)
		if broken == "layout" {
			narrowWorkWait(reporter, b, "early row click reaches wide Work", `visible(document.querySelector('[data-app-panel=work]'))`)
			b.eval(`window.releaseNarrowChange();true`, nil)
			narrowWorkWait(reporter, b, "application notification delivered after click", `!!document.querySelector('.shell.narrow')`)
		}
		narrowWorkWait(reporter, b, "narrow first row selects thread 1 and shows Work summary", `history.state?.hataoriThread===1 && document.querySelector('[data-app-panel=work]')?.dataset.active==='true' && visible(document.querySelector('[data-app-panel=work]')) && visible(document.querySelector('[data-narrow-thread="1"]')) && visible(document.querySelector('[data-work-summary="1"]')) && document.querySelector('[data-work-summary="1"] .work-last summary span')?.textContent==='Synthetic output for work 1' && document.querySelector('.dashboard-overview tr[aria-current=true]')?.dataset.thread==='1' && !visible(document.querySelector('[data-app-panel=overview]'))`)
	}
	if broken == "" {
		checkTransition(t)
		return ""
	}
	// Capture only the final action/assertion's Fatalf. The parent testing.T
	// still owns browser/server cleanup, even when the captured goroutine exits.
	recorder := &browserRecorder{message: make(chan string, 1)}
	b.t = recorder
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		checkTransition(recorder)
	}()
	<-finished
	b.t = t
	select {
	case message := <-recorder.message:
		return message
	default:
		t.Fatal("broken navigation did not fail the named assertion")
		return ""
	}
}

// Keep visibility checks and failure facts local: the shared browser until/click
// helpers dump full HTML on failure, which this diagnostic must not retain.
const narrowWorkVisible = `const visible=e=>{
  if(!e || e.closest('[inert]') || getComputedStyle(e).visibility==='hidden')return false;
  const r=e.getBoundingClientRect();
  return r.width>0 && r.height>0 && r.bottom>0 && r.right>0 && r.top<innerHeight && r.left<innerWidth;
};`

func narrowWorkClick(t browserTest, b *browser, selector string) {
	t.Helper()
	narrowWorkWait(t, b, "click target visible", `visible(document.querySelector(`+js(selector)+`))`)
	var clicked bool
	if b.evalException(`(() => {const e=document.querySelector(`+js(selector)+`);if(!e)return false;e.click();return true})()`, &clicked) != "" || !clicked {
		narrowWorkFailure(t, b, "click target remained available")
	}
}

func narrowWorkWait(t browserTest, b *browser, what, expr string) {
	t.Helper()
	for deadline := time.Now().Add(b.timeout); ; time.Sleep(b.poll) {
		var ok bool
		if b.evalNavigating(`(() => {`+narrowWorkVisible+`return !!(`+expr+`)})()`, &ok) == "" && ok {
			return
		}
		if time.Now().After(deadline) {
			narrowWorkFailure(t, b, what)
		}
	}
}

func narrowWorkFailure(t browserTest, b *browser, what string) {
	t.Helper()
	var facts json.RawMessage
	if b.evalException(`(() => {`+narrowWorkVisible+`
      const num=v=>Number.isSafeInteger(Number(v))&&Number(v)>0?Number(v):null;
      const active=document.querySelector('[data-app-panel][data-active=true]')?.dataset.appPanel;
      const lang=document.documentElement.lang;
      const cols=(document.querySelector('.dashboard-overview .all-threads')?.dataset.columns??'').split(' ');
      return {expectedThread:1,historyThread:num(history.state?.hataoriThread),
        narrowThread:num(document.querySelector('[data-narrow-thread]')?.dataset.narrowThread),
        selectedRow:num(document.querySelector('.dashboard-overview tr[aria-current=true]')?.dataset.thread),
        view:['work','overview','settings'].includes(active)?active:'other',
        route:{root:location.pathname==='/',hasHash:location.hash.length>0},
        language:['en','ja'].includes(lang)?lang:'other',
        viewport:{width:innerWidth,height:innerHeight,narrow:!!document.querySelector('.shell.narrow')},
        dark:matchMedia('(prefers-color-scheme: dark)').matches,
        detailed:document.querySelector('.dashboard-overview')?.dataset.technical==='true',
        columns:['state','number','title','agent','age','context','tokens','branch','changes','unpushed','last'].filter(c=>cols.includes(c)),
        overviewVisible:visible(document.querySelector('[data-app-panel=overview]')),
        workVisible:visible(document.querySelector('[data-app-panel=work]')),
        rowVisible:visible(document.querySelector('.dashboard-overview tr[data-thread="1"] .row-open')),
        summaryPresent:!!document.querySelector('[data-work-summary="1"]'),
        summaryVisible:visible(document.querySelector('[data-work-summary="1"]'))};})()`, &facts) != "" {
		t.Fatalf("the page never showed %s; NARROW_WORK_DIAGNOSTICS unavailable", what)
	}
	t.Fatalf("the page never showed %s; NARROW_WORK_DIAGNOSTICS %s", what, facts)
}

func TestDashboardNarrowOverviewToWorkBrokenNavigation(t *testing.T) {
	t.Parallel()
	output := dashboardNarrowWorkRepro(t, "en", "light", "click")
	for _, want := range []string{"the page never showed narrow first row selects thread 1 and shows Work summary", "NARROW_WORK_DIAGNOSTICS", `"expectedThread":1`, `"historyThread":null`, `"view":"overview"`, `"viewport":{"width":390,"height":844,"narrow":true}`, `"overviewVisible":true`, `"workVisible":false`, `"summaryVisible":false`} {
		if !strings.Contains(output, want) {
			t.Errorf("broken-navigation output lacks %s", want)
		}
	}
	for _, forbidden := range []string{"<div", "Synthetic work", "Synthetic output", "synthetic-person", "example.test"} {
		if strings.Contains(output, forbidden) {
			t.Error("broken-navigation diagnostic leaked fixture content or HTML")
		}
	}
}

func TestDashboardNarrowOverviewToWorkBeforeLayout(t *testing.T) {
	t.Parallel()
	output := dashboardNarrowWorkRepro(t, "ja", "light", "layout")
	for _, want := range []string{"the page never showed narrow first row selects thread 1 and shows Work summary", `"historyThread":null`, `"selectedRow":1`, `"view":"work"`, `"narrowThread":null`, `"summaryPresent":false`, `"viewport":{"width":390,"height":844,"narrow":true}`} {
		if !strings.Contains(output, want) {
			t.Errorf("early-click output lacks %s: %s", want, output)
		}
	}
}
