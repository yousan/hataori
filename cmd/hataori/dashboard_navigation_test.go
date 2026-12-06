package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// This records an isolated synthetic browser's requests. It starts no daemon,
// worker, terminal, device discovery or external service and reads no config.
func TestDashboardApplicationNavigation(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"en", "ja"} {
		t.Run(lang, func(t *testing.T) { dashboardNavigationBrowser(t, lang) })
	}
}

func dashboardNavigationBrowser(t *testing.T, lang string) {
	var mu sync.Mutex
	var unexpected []string
	var workspaceReads, workspaceRevision int
	threads := make([]map[string]any, 40)
	items := make([]any, len(threads))
	for i := range threads {
		n := i + 1
		state := "idle"
		if n == 1 {
			state = "running"
		}
		threads[i] = map[string]any{"id": n, "scope": "synthetic", "state": state, "links": []any{}, "title": fmt.Sprintf("Synthetic work %d", n), "repo": "https://example.test/project", "created": "2026-01-01T00:00:00Z", "updated": "2026-01-01T00:00:00Z", "requests": []any{}}
		items[i] = map[string]any{"id": fmt.Sprint(n), "thread": n}
	}
	events := make([]any, 40)
	for i := range events {
		events[i] = map[string]any{"pos": i + 1, "thread": 2, "kind": "text", "time": "2026-01-01T00:00:00Z", "data": map[string]any{"text": fmt.Sprintf("Synthetic result %d", i), "final": true}}
	}
	pageDir := os.Getenv("HATAORI_NAVIGATION_PAGE")
	if pageDir == "" {
		pageDir = "../../internal/dashboard/page"
	}
	files := http.FileServer(http.Dir(pageDir))
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			files.ServeHTTP(w, r)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer fixture-navigation" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			unexpected = append(unexpected, r.Method+":"+r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		for key := range r.URL.Query() {
			if key != "thread" && key != "recent" && key != "events" && key != "limit" && key != "before" && key != "after" {
				unexpected = append(unexpected, "query:"+key)
			}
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
		case "/api/threadevents":
			if r.URL.Query().Get("thread") == "2" {
				answer(events)
			} else {
				answer([]any{})
			}
		case "/api/scopes":
			answer([]any{map[string]any{"key": "synthetic", "name": "#Synthetic"}})
		case "/api/layout":
			answer([]any{map[string]any{"client": "fixture", "groups": []any{map[string]any{"id": "work", "name": "Synthetic channels", "channels": []any{map[string]any{"id": "work", "scope": "synthetic", "name": "#Synthetic", "threads": items}}}}}})
		case "/api/act/may":
			answer(map[string]any{"may": true})
		case "/api/operate/may":
			answer(map[string]any{"may": false})
		case "/api/dashboard-access":
			answer(map[string]any{"may_decide": false})
		case "/api/limits", "/api/clients", "/api/pluginviews":
			answer([]any{})
		case "/api/hostterminals":
			w.WriteHeader(http.StatusForbidden)
		case "/api/workspace":
			workspaceReads++
			branch := "synthetic-work"
			if workspaceRevision > 0 {
				branch = "synthetic-updated"
			}
			answer(map[string]any{"branch": branch, "base": "main", "added": 0, "removed": 0, "uncommitted": 0, "unpushed": 0})
		case "/api/events", "/api/terminal":
			if r.Method == "HEAD" {
				if r.URL.Query().Get("thread") != "1" {
					w.WriteHeader(http.StatusNotFound)
				}
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, ": synthetic fixture\n\n")
			w.(http.Flusher).Flush()
			mu.Unlock()
			<-r.Context().Done()
			mu.Lock()
		default:
			unexpected = append(unexpected, r.Method+":"+r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(s.Close)
	b := newBrowser(t, "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1")
	b.call("Page.enable", map[string]any{})
	b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": `localStorage.setItem('hataori-session','fixture-navigation');localStorage.setItem('hataori.show','all');window.__errors=[];addEventListener('error',e=>__errors.push(e.message));
      window.__clockTicks=0;window.__minuteCallbacks=new Map();const startInterval=window.setInterval.bind(window),endInterval=window.clearInterval.bind(window);
      window.setInterval=(f,ms,...args)=>{const callback=ms===1000&&typeof f==='function'?()=>{__clockTicks++;f(...args)}:f;const id=startInterval(callback,ms,...args);if(ms===60000&&typeof f==='function')__minuteCallbacks.set(id,()=>f(...args));return id};
      window.clearInterval=id=>{__minuteCallbacks.delete(id);endInterval(id)};`})
	b.call("Page.navigate", map[string]any{"url": s.URL + "/?lang=" + lang})
	b.until("Work and permitted synthetic channels", `document.querySelector('[data-app-panel=work][data-active=true]') && document.querySelector('.me-name')?.textContent==='synthetic-person' && document.querySelector('[data-tree-item="scope:synthetic"]')`)
	// Use actual keyboard activation for application navigation; inert views
	// must not take keyboard focus even though their state stays mounted.
	navigate := func(view string) {
		t.Helper()
		b.eval(fmt.Sprintf(`document.querySelector('[data-app-view=%s]').focus();true`, view), nil)
		b.until("focused application entry", fmt.Sprintf(`document.activeElement?.dataset.appView===%q`, view))
		for _, kind := range []string{"keyDown", "keyUp"} {
			params := map[string]any{"type": kind, "key": "Enter", "code": "Enter", "windowsVirtualKeyCode": 13}
			if kind == "keyDown" {
				params["text"] = "\r"
			}
			b.call("Input.dispatchKeyEvent", params)
		}
		b.until("application view "+view, fmt.Sprintf(`document.querySelector('[data-app-panel=%s]')?.dataset.active==='true' && document.querySelectorAll('.application-view:not([inert])').length===1`, view))
	}
	b.eval(`(() => {const n=document.querySelector('[data-node="scope:synthetic"]');if(n.dataset.open!=='yes')n.querySelector(':scope > .node-head').click();return true})()`, nil)
	b.until("openable synthetic rows", `!!document.querySelector('.tree .row[data-thread="2"]')`)
	b.click(`.tree .row[data-thread="2"]`)
	b.until("thread draft and real conversation entries", `document.querySelector('[data-input-box="2"] textarea') && document.querySelectorAll('[data-conversation="2"] .conv-entry').length===40`)
	b.eval(`(() => {const e=document.querySelector('[data-input-box="2"] textarea');Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype,'value').set.call(e,'Synthetic unsent draft');e.dispatchEvent(new Event('input',{bubbles:true}));return true})()`, nil)
	b.click(`.tree .row[data-thread="1"]`)
	b.until("terminal view switch", `!!document.querySelector('.pane.active .view-switch [data-view=conversation]')`)
	b.click(`.pane.active .view-switch [data-view=conversation]`)
	b.click(`[data-tool=split]`)
	b.until("two Work panes and preserved thread views", `document.querySelector('.panes')?.dataset.split==='2' && document.querySelector('[data-pane="1"] [data-input-box="2"] textarea') && document.querySelector('.pane.active .thread-pane')?.dataset.view==='conversation'`)
	b.openSidebarFilters()
	b.click(`.channel-filter summary`)
	b.click(`.channel-filter [data-preset=served]`)
	b.until("person-scoped channel choice", `Object.keys(localStorage).filter(k=>k.startsWith('hataori.channels.v1:')).some(k=>JSON.parse(localStorage.getItem(k)).preset==='served')`)
	b.eval(`window.__channelPreference=JSON.stringify(Object.entries(localStorage).filter(([k])=>k.startsWith('hataori.channels.v1:')));true`, nil)
	// Set a draft after intentionally changing panes: navigation itself must
	// retain this exact element, its value, both views and scroll positions.
	b.eval(`(() => {window.__draft=document.querySelector('[data-input-box="2"] textarea');Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype,'value').set.call(__draft,'Synthetic unsent draft');__draft.dispatchEvent(new Event('input',{bubbles:true}));window.__tree=document.querySelector('.tree-body');__tree.scrollTop=130;window.__conversation=document.querySelector('[data-conversation="2"]');__conversation.scrollTop=100;window.__snapshot={tree:__tree.scrollTop,conv:__conversation.scrollTop,tabs:JSON.stringify([...document.querySelectorAll('.tabbar .tab')].map(e=>[e.dataset.tab,e.className])),height:document.querySelector('.tabbar').getBoundingClientRect().height};return true})()`, nil)
	channelScreenshot(t, b, "navigation-work-"+lang)
	navigate("overview")
	b.until("Overview is a separate application view", `document.querySelectorAll('[data-app-panel=overview] .all-threads tr[data-thread]').length===40 && !document.querySelector('.tab[data-tab=all]') && !document.querySelector('[role=tab][aria-label="Overview"]')`)
	b.eval(`document.querySelector('.dashboard-overview').scrollTop=200;window.__overviewScroll=document.querySelector('.dashboard-overview').scrollTop;true`, nil)
	channelScreenshot(t, b, "navigation-overview-"+lang)
	navigate("settings")
	b.until("Settings categories and working personal controls", `!!document.querySelector('.settings-categories [data-settings-category=personal][aria-pressed=true]') && !!document.querySelector('[data-setting=theme]')`)
	b.until("inactive Work controls do not paint through Settings", `[...document.querySelectorAll('.application-view[inert] button')].every(e=>getComputedStyle(e).visibility==='hidden')`)
	b.eval(`(() => {const e=document.querySelector('[data-setting=theme]');e.value='dark';e.dispatchEvent(new Event('change',{bubbles:true}));const d=document.querySelector('[data-setting=density]');d.value='normal';d.dispatchEvent(new Event('change',{bubbles:true}));return true})()`, nil)
	b.until("real existing browser preferences", `localStorage.getItem('hataori.theme')==='dark' && localStorage.getItem('hataori.density')==='normal' && document.documentElement.dataset.theme==='dark'`)
	b.click(`[data-settings-category=layout]`)
	b.until("distinct layout form", `!!document.querySelector('[data-setting=tree]:checked') && !!document.querySelector('[data-setting=details]:checked')`)
	channelScreenshot(t, b, "navigation-settings-"+lang)
	navigate("overview")
	b.until("Overview scroll retained", `document.querySelector('.dashboard-overview').scrollTop===__overviewScroll && __overviewScroll>0`)
	navigate("work")
	retentionChecked := false
	defer func() {
		if retentionChecked || !t.Failed() {
			return
		}
		// Observe only this failed assertion, before the browser's cleanup.
		// Keep every action, predicate and polling deadline unchanged.
		var diagnostic json.RawMessage
		exception := b.evalException(`(() => {
          const s=window.__snapshot??{},draft=document.querySelector('[data-input-box="2"] textarea');
          const tree=window.__tree,conversation=window.__conversation;
          const tabs=[...document.querySelectorAll('.tabbar .tab')].map(e=>[e.dataset.tab,e.className]);
          const bar=document.querySelector('.tabbar'),split=document.querySelector('.panes')?.dataset.split,view=document.querySelector('.pane.active .thread-pane')?.dataset.view;
          const text=x=>typeof x==='string'?x.slice(0,256):null;
          return {
            draft:{same:draft===window.__draft,expectedSame:true,present:!!draft,retainedPresent:!!window.__draft,actualValue:text(draft?.value),retainedValue:text(window.__draft?.value),expectedValue:'Synthetic unsent draft'},
            tree:{actual:tree?.scrollTop??null,expected:s.tree??null,present:!!tree,matches:!!tree&&tree.scrollTop===s.tree,savedPositive:s.tree>0,expectedPositive:true},
            conversation:{actual:conversation?.scrollTop??null,expected:s.conv??null,present:!!conversation,matches:!!conversation&&conversation.scrollTop===s.conv,savedPositive:s.conv>0,expectedPositive:true},
            tabs:{actual:tabs.slice(0,8).map(row=>row.map(value=>typeof value==='string'?value.slice(0,128):null)),actualCount:tabs.length,expected:typeof s.tabs==='string'?s.tabs.slice(0,2048):null,matches:JSON.stringify(tabs)===s.tabs,truncated:tabs.length>8||tabs.some(row=>row.some(value=>typeof value==='string'&&value.length>128))||(typeof s.tabs==='string'&&s.tabs.length>2048)},
            tabbar:{actual:bar?.getBoundingClientRect().height??null,expected:s.height??null,present:!!bar,matches:!!bar&&bar.getBoundingClientRect().height===s.height,savedBelowLimit:s.height<50,exclusiveLimit:50},
            split:{actual:split??null,expected:'2'},view:{actual:view??null,expected:'conversation'}
          };
        })()`, &diagnostic)
		if exception != "" {
			t.Logf("NAVIGATION_RETENTION_DIAGNOSTICS unavailable: %.512s", exception)
			return
		}
		t.Logf("NAVIGATION_RETENTION_DIAGNOSTICS %.8192s", diagnostic)
	}()
	b.until("Work draft, views, panes, tabs and scroll retained", `document.querySelector('[data-input-box="2"] textarea')===__draft && __draft.value==='Synthetic unsent draft' && __tree.scrollTop===__snapshot.tree && __conversation.scrollTop===__snapshot.conv && __snapshot.tree>0 && __snapshot.conv>0 && JSON.stringify([...document.querySelectorAll('.tabbar .tab')].map(e=>[e.dataset.tab,e.className]))===__snapshot.tabs && document.querySelector('.tabbar').getBoundingClientRect().height===__snapshot.height && __snapshot.height<50 && document.querySelector('.panes').dataset.split==='2' && document.querySelector('.pane.active .thread-pane').dataset.view==='conversation'`)
	retentionChecked = true
	b.until("channel choice unchanged across views", `JSON.stringify(Object.entries(localStorage).filter(([k])=>k.startsWith('hataori.channels.v1:')))===__channelPreference && document.querySelector('[data-preset=served]').getAttribute('aria-pressed')==='true'`)
	b.until("inactive settings cannot receive focus", `(() => {const e=document.querySelector('[data-setting=tree]');e.focus();return document.activeElement!==e})()`)
	navigate("overview")
	b.eval(`document.querySelector('.all-threads tr[data-thread="3"] .row-open').focus();true`, nil)
	b.key("Enter", "Enter", 13, 0, "\r")
	b.until("Overview row opens Work without losing other tabs", `document.querySelector('[data-app-panel=work]').dataset.active==='true' && document.querySelector('.pane.active').dataset.tab==='thread:3' && document.querySelector('.tab[data-tab="thread:1"]') && document.querySelector('.tab[data-tab="thread:2"]')`)
	navigate("settings")
	b.click(`[data-setting=details]`)
	b.until("Details preference hidden", `JSON.parse(localStorage.getItem('hataori.layout')).details===false`)
	b.click(`[data-setting=tree]`)
	b.until("existing pane preference changed", `JSON.parse(localStorage.getItem('hataori.layout')).tree===false && !document.querySelector('.tree')`)
	navigate("work")
	b.until("Work uses the chosen pane layout", `!document.querySelector('.tree') && document.querySelector('.pane.active').dataset.tab==='thread:3'`)
	navigate("settings")
	b.click(`[data-setting=tree]`)
	b.until("pane preference restored", `JSON.parse(localStorage.getItem('hataori.layout')).tree===true && !!document.querySelector('.tree')`)
	navigate("work")
	// Advance registered minute callbacks, not wall-clock time. Overview
	// must keep the existing workspace reader refreshing even when Work has
	// only thread panes and its Details panel is hidden.
	mu.Lock()
	beforeRefresh := workspaceReads
	workspaceRevision++
	mu.Unlock()
	navigate("overview")
	b.eval(`new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>{__minuteCallbacks.forEach(f=>f());resolve(true)})))`, nil)
	eventually(t, "Overview workspace refresh with Details hidden", 10*time.Second, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return workspaceReads >= beforeRefresh+len(threads)
	})
	b.click(`[data-overview-technical]`)
	b.until("Overview displays refreshed workspace values", `[...document.querySelectorAll('.all-threads td[data-col=branch]')].length===40 && [...document.querySelectorAll('.all-threads td[data-col=branch]')].every(e=>e.textContent==='synthetic-updated')`)
	navigate("settings")
	b.click(`[data-setting=details]`)
	b.until("Details preference restored", `JSON.parse(localStorage.getItem('hataori.layout')).details===true`)
	navigate("work")
	// Narrow layouts retain the same navigation and a selected thread, not a
	// second app or taller thread bar. Opening an Overview row uses Work.
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 390, "height": 844, "deviceScaleFactor": 1, "mobile": true})
	b.until("narrow Work", `!!document.querySelector('.shell.narrow')`)
	navigate("overview")
	b.click(`.all-threads tr[data-thread="2"] .row-open`)
	b.until("narrow row opens thread in Work", `document.querySelector('[data-app-panel=work]').dataset.active==='true' && !!document.querySelector('[data-input-box="2"] textarea')`)
	b.eval(`window.__narrowDraft=document.querySelector('[data-input-box="2"] textarea');true`, nil)
	navigate("settings")
	b.until("narrow Settings fits", `document.documentElement.scrollWidth<=390 && document.querySelector('.settings-categories').getBoundingClientRect().width<=390`)
	channelScreenshot(t, b, "navigation-narrow-"+lang)
	navigate("work")
	b.until("narrow Work remains mounted", `document.querySelector('[data-input-box="2"] textarea')===__narrowDraft`)
	// Overflow scrolling is a person's choice, not a request to reselect the
	// active tab on every unrelated App clock render. Exercise real clock
	// ticks, then explicit selection and keyboard changes that must reveal it.
	b.call("Emulation.clearDeviceMetricsOverride", map[string]any{})
	b.until("wide Work for overflow scrolling", `!!document.querySelector('.shell:not(.narrow) .tabbar')`)
	for n := 4; n <= 18; n++ {
		b.click(fmt.Sprintf(`.tree .row[data-thread="%d"]`, n))
		b.until("opened overflow tab", fmt.Sprintf(`document.querySelector('.tab.active')?.dataset.tab==='thread:%d'`, n))
	}
	b.until("overflowing thread bar", `document.querySelector('.tabs').scrollWidth>document.querySelector('.tabs').clientWidth+100`)
	b.eval(`new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>resolve(true))))`, nil)
	var outside bool
	b.eval(`(() => {window.__overflow=document.querySelector('.tabs');__overflow.scrollLeft=0;__overflow.dispatchEvent(new Event('scroll'));window.__manualScroll=__overflow.scrollLeft;window.__clockBefore=__clockTicks;return document.querySelector('.tab.active').getBoundingClientRect().left>__overflow.getBoundingClientRect().right})()`, &outside)
	if !outside {
		t.Fatal("overflow fixture did not scroll its active tab out of view")
	}
	b.until("two unrelated clock renders", `__clockTicks>=__clockBefore+2`)
	b.eval(`new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>resolve(true))))`, nil)
	var retained bool
	b.eval(`__clockTicks>=__clockBefore+2 && __overflow.scrollLeft===__manualScroll && document.querySelector('.tab.active').dataset.tab==='thread:18'`, &retained)
	if !retained {
		t.Fatal("manual overflow scroll lost across unrelated clock renders")
	}
	b.click(`.tab[data-tab="thread:17"] .tab-main`)
	visibleTab := `(() => {const tab=document.querySelector('.tab.active'),bar=document.querySelector('.tabs');const r=tab.getBoundingClientRect(),b=bar.getBoundingClientRect();return r.left>=b.left-1&&r.right<=b.right+1})()`
	b.until("explicit active change reveals its tab", `document.querySelector('.tab.active').dataset.tab==='thread:17' && `+visibleTab)
	b.eval(`document.querySelector('.tab.active .tab-main').focus();true`, nil)
	b.key("Home", "Home", 36, 0, "")
	b.until("keyboard first tab remains visible", `document.querySelector('.tab.active').dataset.tab==='thread:2' && `+visibleTab)
	b.key("End", "End", 35, 0, "")
	b.until("keyboard last tab remains visible", `document.querySelector('.tab.active').dataset.tab==='thread:18' && `+visibleTab)
	var errs []string
	b.eval(`__errors`, &errs)
	if len(errs) > 0 {
		t.Fatalf("browser errors: %v", errs)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(unexpected) > 0 {
		t.Fatalf("navigation changed transport/actions: %v", unexpected)
	}
}
