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
)

// This is a disposable same-origin synthetic UI fixture, not a running daemon,
// real account, provider transcript, host discovery or authority substitute.
func TestDashboardSettingsOverview(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"en", "ja"} {
		t.Run(lang, func(t *testing.T) { dashboardSettingsOverview(t, lang) })
	}
}

func dashboardSettingsOverview(t *testing.T, lang string) {
	var mu sync.Mutex
	var unexpected, mutations []string
	var removed, refuseRemove, refuseTrusts, refusePasskeyList bool
	historyRead, historyRelease := make(chan struct{}), make(chan struct{})
	var historySeen, historyDone sync.Once
	defer historyDone.Do(func() { close(historyRelease) })
	var refuseThird bool
	thirdRead, thirdRelease := make(chan struct{}), make(chan struct{})
	var thirdSeen, thirdDone sync.Once
	defer thirdDone.Do(func() { close(thirdRelease) })
	refuseRemove = true
	threads := make([]map[string]any, 6)
	for i, state := range []string{"running", "waiting", "asleep", "closed", "failed", "idle"} {
		threads[i] = map[string]any{"id": i + 1, "scope": "synthetic", "state": state, "links": []any{}, "repo": "https://example.test/project", "title": fmt.Sprintf("Synthetic work %d", i+1), "created": "2026-01-01T00:00:00Z", "updated": fmt.Sprintf("2026-01-%02dT00:00:00Z", i+1), "requests": []any{}, "agent": "fixture-agent", "model": "fixture-model", "last": fmt.Sprintf("Recorded synthetic output %d", i+1)}
	}
	threads[0]["last"] = strings.Repeat("the last line of the agent goes on ", 8)
	threads[0]["title"] = namesTitle
	threads[0]["agent"] = "fake"
	threads[0]["model"] = namesModel
	threads[0]["context"] = map[string]any{"used": 45000, "size": 200000}
	threads[0]["tokens"] = map[string]any{"turn": 5000, "today": 40000}
	threads[1]["requests"] = []any{map[string]any{"id": "synthetic-question", "kind": 0, "text": "Synthetic decision requested", "choices": []any{}}}
	events := []any{map[string]any{"pos": 1, "thread": 2, "kind": "text", "time": "2026-01-01T00:00:00Z", "data": map[string]any{"text": "Synthetic useful result before tools", "final": true}}}
	for i := 2; i <= 21; i++ {
		events = append(events, map[string]any{"pos": i, "thread": 2, "kind": "tool_started", "time": "2026-01-01T00:00:00Z", "data": map[string]any{"id": fmt.Sprint(i), "tool": "opaque-synthetic-tool"}})
	}
	events = append(events, map[string]any{"pos": 22, "thread": 2, "kind": "text", "time": "2026-01-01T00:00:00Z", "data": map[string]any{"text": "Synthetic useful result after tools", "final": true}})
	history := []any{map[string]any{"pos": 1, "thread": 4, "kind": "text", "time": "2026-01-01T00:00:00Z", "data": map[string]any{"text": "Synthetic historical result", "final": true}}}
	for i := 2; i <= 121; i++ {
		history = append(history, map[string]any{"pos": i, "thread": 4, "kind": "tool_started", "time": "2026-01-01T00:00:00Z", "data": map[string]any{"id": fmt.Sprint(i), "tool": "opaque-historical-tool"}})
	}
	pageDir := os.Getenv("HATAORI_SETTINGS_PAGE")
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
		if r.Header.Get("Authorization") != "Bearer fixture-settings" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		for key := range r.URL.Query() {
			if key != "thread" && key != "recent" && key != "events" && key != "limit" && key != "before" && key != "after" {
				unexpected = append(unexpected, "query:"+key)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		answer := func(v any) { json.NewEncoder(w).Encode(v) }
		if r.Method != "GET" && r.Method != "HEAD" {
			mutations = append(mutations, r.Method+":"+r.URL.Path)
			if r.Method == "DELETE" && r.URL.Path == "/api/passkeys/synthetic-key" {
				if refuseRemove {
					w.WriteHeader(http.StatusUnauthorized)
				} else {
					removed = true
					w.WriteHeader(http.StatusNoContent)
				}
				return
			}
			unexpected = append(unexpected, r.Method+":"+r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/api/me":
			answer(map[string]any{"person": "synthetic-account", "way": "local", "passkey": false})
		case "/api/threads":
			answer(threads)
		case "/api/thread":
			n, _ := strconv.Atoi(r.URL.Query().Get("thread"))
			if n < 1 || n > len(threads) {
				w.WriteHeader(404)
				return
			}
			if n == 3 && refuseThird && r.URL.Query().Get("events") == "40" {
				thirdSeen.Do(func() { close(thirdRead) })
				mu.Unlock()
				select {
				case <-thirdRelease:
				case <-r.Context().Done():
				}
				mu.Lock()
				w.WriteHeader(http.StatusForbidden)
				return
			}
			answer(threads[n-1])
		case "/api/threadevents":
			if r.URL.Query().Get("thread") == "4" {
				before, _ := strconv.Atoi(r.URL.Query().Get("before"))
				end := len(history)
				if before > 0 {
					historySeen.Do(func() { close(historyRead) })
					mu.Unlock()
					select {
					case <-historyRelease:
					case <-r.Context().Done():
					}
					mu.Lock()
					end = before - 1
				}
				start := end - 100
				if start < 0 {
					start = 0
				}
				answer(history[start:end])
				return
			}
			if r.URL.Query().Get("thread") == "2" {
				answer(events)
			} else {
				answer([]any{})
			}
		case "/api/scopes":
			answer([]any{map[string]any{"key": "synthetic", "name": "#Synthetic channel"}})
		case "/api/layout":
			answer([]any{})
		case "/api/act/may", "/api/operate/may", "/api/dashboard-access":
			answer(map[string]any{"may": false})
		case "/api/clients":
			answer([]any{map[string]any{"client": "synthetic-chat", "connected": true, "since": "2026-01-01T00:00:00Z"}})
		case "/api/limits":
			answer([]any{map[string]any{"agent": "fixture-agent", "at": "2026-01-01T00:00:00Z", "every": 60, "windows": []any{map[string]any{"name": "synthetic-window", "used": 37}}}})
		case "/api/passkeys":
			if refusePasskeyList {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if removed {
				answer([]any{})
			} else {
				answer([]any{map[string]any{"id": "synthetic-key", "made": "2026-01-01T00:00:00Z"}})
			}
		case "/api/trusts":
			if refuseTrusts {
				w.WriteHeader(http.StatusForbidden)
			} else {
				answer([]any{map[string]any{"id": 1, "scope": "synthetic", "repo": "https://example.test/project", "file": "synthetic.md", "by": "synthetic-owner", "at": "2026-01-01T00:00:00Z"}})
			}
		case "/api/pluginviews":
			answer([]any{})
		case "/api/hostterminals":
			w.WriteHeader(http.StatusForbidden)
		case "/api/workspace":
			branch := "synthetic-branch"
			if r.URL.Query().Get("thread") == "1" {
				branch = namesBranch
			}
			answer(map[string]any{"branch": branch, "base": "main", "added": 1, "removed": 0, "uncommitted": 1, "unpushed": 0})
		case "/api/terminal":
			w.WriteHeader(http.StatusNotFound)
		case "/api/events":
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
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1600, "height": 900, "deviceScaleFactor": 1, "mobile": false})
	b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": `localStorage.setItem('hataori-session','fixture-settings');localStorage.setItem('hataori.theme','light');window.__thirdRefused=false;const originalFetch=window.fetch;window.fetch=async(...a)=>{const r=await originalFetch(...a);if(String(a[0]).includes('/api/thread?')&&new URL(String(a[0]),location.href).searchParams.get('thread')==='3'&&r.status===403)window.__thirdRefused=true;return r};window.__errors=[];addEventListener('error',e=>__errors.push(e.message));const report=console.error.bind(console);console.error=(...args)=>{__errors.push(args.join(' '));report(...args)};`})
	b.call("Page.navigate", map[string]any{"url": s.URL + "/?lang=" + lang})
	b.until("synthetic dashboard", `document.querySelector('.me-name')?.textContent==='synthetic-account' && !!document.querySelector('.row[data-thread="2"]')`)
	nav := func(view string) {
		t.Helper()
		b.eval(fmt.Sprintf(`document.querySelector('[data-app-view=%s]').focus();true`, view), nil)
		b.key("Enter", "Enter", 13, 0, "\r")
		b.until("view "+view, fmt.Sprintf(`document.querySelector('[data-app-panel=%s]')?.dataset.active==='true'`, view))
	}
	nav("overview")
	b.until("current work and core readable columns", `document.querySelectorAll('.all-threads tr[data-thread]').length===4 && document.querySelector('.all-threads').dataset.columns==='state number title last age' && [...document.querySelector('.all-threads tr[data-thread]').children].map(e=>e.dataset.col).join(' ')==='state number title last age' && !document.querySelector('.all-threads td[data-col=agent]')`)
	b.until("counts reflect the same effective rows", `document.querySelector('[data-overview-filter=any] span').textContent==='4' && document.querySelector('[data-overview-filter=attention] span').textContent==='2'`)
	channelScreenshot(t, b, "settings-overview-"+lang)
	b.click(`[data-overview-filter=attention]`)
	b.until("attention filter", `[...document.querySelectorAll('.all-threads tr[data-thread]')].map(e=>e.dataset.thread).join(',')==='5,2' && document.querySelector('[data-overview-count]').textContent.includes('2')`)
	b.click(`[data-overview-filter=asleep]`)
	b.until("truthful empty state", `!document.querySelector('.all-threads') && !!document.querySelector('[data-overview-reset]')`)
	b.click(`[data-overview-show=all]`)
	b.until("history remains accessible under a state filter", `document.querySelectorAll('.all-threads tr[data-thread]').length===1 && document.querySelector('.all-threads tr[data-thread="3"]') && document.querySelector('[data-overview-filter=asleep] span').textContent==='1'`)
	b.click(`[data-overview-filter=any]`)
	b.until("all six historical/current rows", `document.querySelectorAll('.all-threads tr[data-thread]').length===6`)
	b.click(`[data-overview-technical]`)
	b.until("real optional technical values", `document.querySelector('.all-threads td[data-col=agent]').textContent.includes('fixture-model') && document.querySelectorAll('.all-threads td[data-col=branch]').length===6`)
	b.until("technical last output remains clipped with its full tooltip", `(()=>{const td=document.querySelector('.all-threads tr[data-thread="1"] td[data-col=last]');return td.title.length>200 && td.scrollWidth>td.clientWidth && getComputedStyle(td).whiteSpace==='nowrap' && td.getBoundingClientRect().width<200})()`)
	if lang == "en" {
		// Match the existing hosted width contract with synthetic API data only.
		// Measure actual glyphs before the painted ellipsis, not a CSS property.
		var widths map[string]struct {
			Fits  int
			Width float64
			Text  string
		}
		b.eval(`new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>{const row=document.querySelector('.all-threads tr[data-thread="1"]');const out={};for(const col of ['title','agent','branch','last']){const td=row.querySelector('[data-col='+col+']');const text=td.firstChild;const range=document.createRange();const right=td.getBoundingClientRect().right-parseFloat(getComputedStyle(td).paddingRight);const count=edge=>{let n=0;for(let i=1;i<=text.length;i++){range.setStart(text,0);range.setEnd(text,i);if(range.getBoundingClientRect().right>edge+0.5)break;n=i}return n};let fits=count(right);if(fits<text.length){const span=document.createElement('span');span.textContent='…';td.append(span);const ellipsis=span.getBoundingClientRect().width;span.remove();fits=count(right-ellipsis)}out[col]={fits,width:td.getBoundingClientRect().width,text:td.textContent}}resolve(out)})))`, &widths)
		t.Logf("technical column glyphs at 1600px: %+v", widths)
		if widths["title"].Text != namesShort || widths["agent"].Text != "fake · "+namesModel || widths["branch"].Text != namesBranch {
			t.Fatalf("width fixture is incomplete: %+v", widths)
		}
		for _, col := range []string{"agent", "branch", "last"} {
			if v := widths[col]; v.Fits < 12 || v.Fits > 16 || v.Width > widths["title"].Width {
				t.Fatalf("technical %s must keep about 12 characters and leave the title room: %+v", col, widths)
			}
		}
		if widths["title"].Fits < 30 {
			t.Fatalf("technical title must keep 30 readable characters: %+v", widths)
		}
	}
	b.until("headings stay horizontal", `[...document.querySelectorAll('.all-threads th[data-col]')].every(e=>(document.documentElement.lang!=='ja' || getComputedStyle(e).whiteSpace==='nowrap') && getComputedStyle(e).wordBreak==='normal' && e.getBoundingClientRect().height<80)`)
	b.eval(`document.querySelector('.all-threads tr[data-thread="2"] .row-open').focus();true`, nil)
	b.key("Enter", "Enter", 13, 0, "\r")
	b.until("row opens Work with recorded summary and visible useful output", `document.querySelector('[data-app-panel=work]').dataset.active==='true' && document.querySelector('[data-work-summary="2"]')?.textContent.includes('Recorded synthetic output 2') && document.querySelector('[data-summary-request=synthetic-question]')?.textContent.includes('Synthetic decision requested') && document.querySelectorAll('[data-conversation="2"] .conv-agent').length===2 && document.querySelector('.execution-group > details:not([open])')`)
	b.until("all tools grouped without task inference", `document.querySelectorAll('.execution-group').length===1 && document.querySelectorAll('.execution-group .conv-tool').length===20 && !document.querySelector('.work-summary')?.textContent.includes('opaque-synthetic-tool') && document.querySelector('.work-summary time')?.dateTime==='2026-01-02T00:00:00Z'`)
	channelScreenshot(t, b, "settings-work-"+lang)
	b.eval(`document.querySelector('.execution-group > details > summary').focus();true`, nil)
	b.key("Enter", "Enter", 13, 0, "\r")
	b.until("execution details keyboard expansion", `!!document.querySelector('.execution-group > details[open]') && [...document.querySelectorAll('.execution-group .conv-tool')].every(e=>e.getBoundingClientRect().height>0)`)
	b.click(`.execution-group .conv-tool summary`)
	b.until("original execution details inspectable", `!!document.querySelector('.execution-group .conv-tool details[open] .conv-tool-detail')`)
	nav("settings")
	b.until("real personal controls", `!!document.querySelector('[data-setting=theme]')`)
	channelScreenshot(t, b, "settings-personal-"+lang)
	dashboardSettingsAppearance(t, b, lang)
	b.eval(`(()=>{const e=document.querySelector('[data-setting=theme]');e.value='dark';e.dispatchEvent(new Event('change',{bubbles:true}));return true})()`, nil)
	b.until("actual theme persisted with honest feedback", `document.documentElement.dataset.theme==='dark' && localStorage.getItem('hataori.theme')==='dark' && !!document.querySelector('[data-preference-result=kept]')`)
	b.eval(`window.__store=Storage.prototype.setItem;Storage.prototype.setItem=function(){throw new Error('synthetic denied store')};const e=document.querySelector('[data-setting=density]');e.value='normal';e.dispatchEvent(new Event('change',{bubbles:true}));true`, nil)
	b.until("storage refusal reports page-only application", `document.querySelector('[data-setting=density]').value==='normal' && localStorage.getItem('hataori.density')!=='normal' && !!document.querySelector('[data-preference-result=pageOnly]')`)
	b.eval(`Storage.prototype.setItem=__store;true`, nil)
	b.click(`[data-settings-category=account]`)
	b.until("actual signed-in account and one passkey entry", `document.querySelector('[data-settings-account]')?.textContent.includes('synthetic-account') && document.querySelectorAll('[data-tool=passkeys]').length===1 && !document.querySelector('[data-preference-result]')`)
	settingsRowsAligned(t, b)
	b.click(`[data-tool=passkeys]`)
	b.until("actual supported passkey list", `!!document.querySelector('dialog.passkeys[open] [data-passkey-id=synthetic-key]') && !document.querySelector('[data-passkey=add]')`)
	b.click(`[data-passkey=remove]`)
	b.until("refusal never masquerades as removal", `!!document.querySelector('[data-passkey-error=refused]') && !!document.querySelector('[data-passkey-id=synthetic-key]')`)
	mu.Lock()
	refuseRemove = false
	mu.Unlock()
	b.click(`[data-passkey=remove]`)
	b.until("real own-passkey removal read back", `!!document.querySelector('[data-passkeys=none]') && !document.querySelector('[data-passkey-id=synthetic-key]')`)
	b.click(`[data-passkey=close]`)
	mu.Lock()
	refusePasskeyList = true
	mu.Unlock()
	b.click(`[data-settings-category=personal]`)
	b.click(`[data-settings-category=account]`)
	b.until("unavailable passkey operation is not offered", `!!document.querySelector('[data-settings-account] [data-settings-action-unavailable]') && !document.querySelector('[data-tool=passkeys]')`)
	mu.Lock()
	refusePasskeyList = false
	mu.Unlock()
	b.click(`[data-settings-action-retry]`)
	b.until("availability retry uses the actual supported read", `!!document.querySelector('[data-tool=passkeys]') && !document.querySelector('[data-settings-action-unavailable]')`)

	for _, category := range []string{"connections", "agents", "limits", "permissions"} {
		b.click(fmt.Sprintf(`[data-settings-category=%s]`, category))
		b.until("supported observation "+category, fmt.Sprintf(`!!document.querySelector('[data-settings-admin=%s]') && !document.querySelector('[data-settings-admin] :is(input,textarea,form)') && [...document.querySelectorAll('[data-settings-admin] select')].every(e=>e.closest('[data-conversation-limit-settings],[data-channel-name-settings],[data-worker-effort-settings]'))`, category))
		settingsRowsAligned(t, b)
		if category == "connections" {
			label := "Chat clients"
			if lang == "ja" {
				label = "チャットクライアント"
			}
			b.until("neutral client heading includes connected observations", fmt.Sprintf(`(()=>{const row=document.querySelector('[data-settings-admin=connections] .settings-row');return row.querySelector('.settings-label').textContent===%q && row.querySelector('.settings-value').textContent.includes('synthetic-chat')})()`, label))
		}
	}
	b.until("trust-list read permits the existing action", `!!document.querySelector('[data-tool=trusts]')`)
	b.click(`[data-tool=trusts]`)
	b.until("existing scoped trust read", `!!document.querySelector('[data-trust-id="1"]') && document.querySelectorAll('[data-tool=trusts]').length===1 && !document.querySelector('[data-trusts=remove]')`)
	b.click(`[data-trusts=close]`)
	mu.Lock()
	refuseTrusts = true
	mu.Unlock()
	b.click(`[data-tool=trusts]`)
	b.until("scoped trust refusal displayed", `!!document.querySelector('dialog.trusts[open] .passkey-error') && !document.querySelector('[data-trust-id]')`)
	b.click(`[data-trusts=close]`)
	b.click(`[data-settings-category=agents]`)
	b.click(`[data-settings-category=permissions]`)
	b.until("revoked trust read hides unavailable action", `!!document.querySelector('[data-settings-admin=permissions] [data-settings-action-unavailable]') && !document.querySelector('[data-tool=trusts]')`)
	b.click(`[data-settings-category=limits]`)
	b.until("stale usage labelled with observation time", `!!document.querySelector('[data-settings-limit=fixture-agent] [data-stale=true]')`)
	channelScreenshot(t, b, "settings-admin-"+lang)
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 390, "height": 844, "deviceScaleFactor": 1, "mobile": true})
	b.until("narrow Settings fits", `document.querySelector('.shell').dataset.layout==='narrow' && document.documentElement.scrollWidth<=390 && document.querySelector('.settings-categories').getBoundingClientRect().width<=390`)
	b.until("narrow rows stack label above value", `[...document.querySelectorAll('.settings-row')].every(e=>{const [label,value]=e.children;return value.getBoundingClientRect().top>=label.getBoundingClientRect().bottom && Math.abs(value.getBoundingClientRect().left-label.getBoundingClientRect().left)<1})`)
	channelScreenshot(t, b, "settings-narrow-"+lang)
	nav("overview")
	b.click(`[data-overview-technical]`)
	b.until("narrow Overview has readable horizontal headings", `document.documentElement.scrollWidth<=390 && [...document.querySelectorAll('.all-threads th[data-col]')].every(e=>getComputedStyle(e).whiteSpace==='nowrap')`)
	channelScreenshot(t, b, "settings-overview-narrow-"+lang)
	// Narrow Work reuses the pane. A refused read for B must never display A's requests.
	b.click(`.all-threads tr[data-thread="2"] .row-open`)
	b.until("request belongs to narrow thread A", `!!document.querySelector('[data-work-summary="2"] [data-summary-request=synthetic-question]')`)
	b.eval(`window.__requestPane=document.querySelector('[data-work-summary="2"]').closest('.narrow-thread');true`, nil)
	mu.Lock()
	refuseThird = true
	mu.Unlock()
	nav("overview")
	b.eval(`document.querySelector('.all-threads tr[data-thread="3"] .row-open').focus();true`, nil)
	b.until("historical row has keyboard focus in the settled narrow layout", `document.querySelector('.shell').dataset.layout==='narrow' && document.activeElement===document.querySelector('.all-threads tr[data-thread="3"] .row-open')`)
	b.key("Enter", "Enter", 13, 0, "\r")
	b.until("historical narrow row opens real Work", `document.querySelector('[data-app-panel=work]').dataset.active==='true' && !!document.querySelector('[data-work-summary="3"]')`)
	waitSettingsFixture(t, "thread B requests", thirdRead)
	b.until("reused pane never attributes A requests to refused B", `document.querySelector('[data-work-summary="3"]').closest('.narrow-thread')===__requestPane && !document.querySelector('[data-work-summary="3"] [data-summary-request]') && !document.querySelector('[data-work-summary="3"]').textContent.includes('Synthetic decision requested')`)
	thirdDone.Do(func() { close(thirdRelease) })
	b.until("refused B read leaves no A request", `__thirdRefused && !document.querySelector('[data-work-summary="3"] [data-summary-request]')`)
	// A folded page of tools must not drain all history just to fill pixels.
	// Expanded entries keep their scroll anchor when an older page extends the group.
	nav("overview")
	b.click(`.all-threads tr[data-thread="4"] .row-open`)
	b.until("bounded folded tool history with explicit older action", `document.querySelector('[data-conversation="4"]')?.dataset.start==='no' && document.querySelectorAll('[data-conversation="4"] .conv-tool').length===100 && !!document.querySelector('[data-conversation="4"] [data-conversation-older]')`)
	b.click(`[data-conversation="4"] .execution-group > details > summary`)
	b.until("history group expanded", `!!document.querySelector('[data-conversation="4"] .execution-group > details[open]')`)
	b.click(`[data-conversation="4"] [data-conversation-older]`)
	waitSettingsFixture(t, "older history", historyRead)
	// Open and focus an original inner detail while the older response is held.
	b.eval(`document.querySelector('[data-conversation="4"] li[data-kind=tool][data-pos="22"] > details > summary').focus();true`, nil)
	b.key("Enter", "Enter", 13, 0, "\r")
	b.until("inner historical detail expanded and focused", `document.querySelector('[data-conversation="4"] li[data-kind=tool][data-pos="22"] > details').open && document.activeElement===document.querySelector('[data-conversation="4"] li[data-kind=tool][data-pos="22"] > details > summary')`)
	b.eval(`new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>{const c=document.querySelector('[data-conversation="4"]');window.__historyInner=c.querySelector('li[data-kind=tool][data-pos="22"] > details');window.__historyGroup=__historyInner.closest('.execution-group');window.__historyFocus=document.activeElement;window.__historyOffset=__historyInner.parentElement.getBoundingClientRect().top-c.getBoundingClientRect().top;resolve(true)})))`, nil)
	historyDone.Do(func() { close(historyRelease) })
	b.until("complete expanded historical page", `document.querySelector('[data-conversation="4"]')?.dataset.start==='yes' && document.querySelectorAll('[data-conversation="4"] .conv-tool').length===120`)
	b.until("history retains actual inner DOM, expansion, keyboard focus and semantic anchor", `(()=>{const c=document.querySelector('[data-conversation="4"]');const entry=c.querySelector('li[data-kind=tool][data-pos="22"]');return entry.querySelector(':scope > details')===__historyInner && __historyInner.open && entry.closest('.execution-group')===__historyGroup && document.activeElement===__historyFocus && !!c.querySelector('.execution-group > details[open]') && Math.abs(entry.getBoundingClientRect().top-c.getBoundingClientRect().top-__historyOffset)<=2})()`)
	completionText := "no completion is recorded"
	if lang == "ja" {
		completionText = "完了の記録はありません"
	}
	b.until("historical unfinished tools never claim current execution", fmt.Sprintf(`Array.from(document.querySelectorAll('[data-conversation="4"] .conv-tool-detail')).every(e=>e.textContent.includes(%q))`, completionText))
	nav("settings")
	b.click(`[data-settings-category=personal]`)
	otherLanguage := "ja"
	if lang == "ja" {
		otherLanguage = "en"
	}
	b.eval(fmt.Sprintf(`document.querySelector('.settings-language input[value=%s]').focus();true`, otherLanguage), nil)
	b.key(" ", "Space", 32, 0, " ")
	b.until("real language reload and existing browser preference", fmt.Sprintf(`document.documentElement.lang===%q && localStorage.getItem('hataori.lang')===%q && new URL(location.href).searchParams.get('lang')===%q`, otherLanguage, otherLanguage, otherLanguage))
	b.until("no JavaScript/render errors", `__errors.length===0`)
	mu.Lock()
	defer mu.Unlock()
	if len(unexpected) != 0 {
		t.Errorf("unexpected requests: %v", unexpected)
	}
	if len(mutations) != 2 || mutations[0] != "DELETE:/api/passkeys/synthetic-key" || mutations[1] != mutations[0] || !removed {
		t.Errorf("mutations=%v removed=%v; expected only deliberate synthetic passkey refusal/removal", mutations, removed)
	}
}

func settingsRowsAligned(t *testing.T, b *browser) {
	t.Helper()
	b.until("borderless groups and common aligned setting rows", `(() => {
		const rows=[...document.querySelectorAll('.settings-row')];
		return rows.length>0 && !document.querySelector('.settings-form fieldset') && rows.every(e=>{
			const [label,value]=e.children, rect=e.getBoundingClientRect(), l=label.getBoundingClientRect(), v=value.getBoundingClientRect();
			return Math.abs(l.left-rect.left)<1 && Math.abs(v.left-l.left-224)<1 && getComputedStyle(e).borderBottomWidth==='1px';
		});
	})()`)
}

func dashboardSettingsAppearance(t *testing.T, b *browser, lang string) {
	t.Helper()
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1280, "height": 800, "deviceScaleFactor": 1, "mobile": false})
	b.until("wide Settings screenshot fixture", `document.querySelector('.shell').dataset.layout==='wide'`)
	settingsRowsAligned(t, b)
	b.until("named native language radios and existing selection", fmt.Sprintf(`(() => {
		const group=document.querySelector('.settings-language[role=radiogroup]'), radios=[...group.querySelectorAll('input[type=radio]')];
		return document.getElementById(group.getAttribute('aria-labelledby')).textContent.trim().length>0 && document.getElementById(group.getAttribute('aria-describedby')).textContent.trim().length>0 && radios.length===2 && radios.every(e=>e.labels.length===1 && e.name==='settings-language') && radios.filter(e=>e.checked).map(e=>e.value).join('')===%q;
	})()`, lang))
	b.until("all category icons and filled selection with accent edge", `(() => {
		const categories=[...document.querySelectorAll('[data-settings-category]')], selected=categories.filter(e=>e.getAttribute('aria-pressed')==='true');
		return categories.length===7 && categories.every(e=>e.querySelector('svg[aria-hidden=true] path') && !e.querySelector('img')) && selected.length===1 && getComputedStyle(selected[0]).borderLeftWidth==='3px' && getComputedStyle(selected[0]).borderLeftColor===getComputedStyle(document.querySelector('.application-nav [aria-pressed=true]')).color;
	})()`)
	b.until("active application tab underline retains pressed state", `(() => {
		const tab=document.querySelector('.application-nav [data-app-view=settings][aria-pressed=true]'), style=getComputedStyle(tab);
		return style.borderBottomWidth==='2px' && style.borderTopWidth==='0px' && style.borderBottomColor===style.color;
	})()`)
	b.eval(`document.querySelector('[data-settings-category=personal]').focus();true`, nil)
	b.key("Tab", "Tab", 9, 0, "")
	b.until("category buttons keep tab navigation", `document.activeElement===document.querySelector('[data-settings-category=layout]')`)
	b.key("Enter", "Enter", 13, 0, "\r")
	b.until("keyboard category activation", `document.querySelector('[data-settings-category=layout]').getAttribute('aria-pressed')==='true' && !!document.querySelector('[data-setting=tree]')`)
	settingsRowsAligned(t, b)
	b.click(`[data-settings-category=personal]`)
	for _, theme := range []string{"light", "dark"} {
		b.eval(fmt.Sprintf(`(()=>{const e=document.querySelector('[data-setting=theme]');e.value=%q;e.dispatchEvent(new Event('change',{bubbles:true}));return true})()`, theme), nil)
		b.until("explicit screenshot theme", fmt.Sprintf(`document.documentElement.dataset.theme===%q`, theme))
		b.until("fixed-width preference selects", `[...document.querySelectorAll('[data-setting=theme], [data-setting=density]')].every(e=>e.getBoundingClientRect().width===200)`)
		b.eval(`document.activeElement.blur();true`, nil)
		channelScreenshot(t, b, "settings-ide-"+lang+"-"+theme)
	}
	// The hook's system-following behavior is unchanged. Exercise the CSS media
	// fallback as well, without assigning new theme colors in the Settings view.
	b.eval(`delete document.documentElement.dataset.theme;true`, nil)
	for _, scheme := range []string{"light", "dark"} {
		b.call("Emulation.setEmulatedMedia", map[string]any{"features": []any{map[string]any{"name": "prefers-color-scheme", "value": scheme}}})
		b.until("system theme renders existing palette", fmt.Sprintf(`getComputedStyle(document.documentElement).colorScheme===%q && getComputedStyle(document.querySelector('.settings-categories')).backgroundColor===getComputedStyle(document.querySelector('.application-nav')).backgroundColor && getComputedStyle(document.querySelector('.settings-form')).color===getComputedStyle(document.body).color`, scheme))
	}
	b.call("Emulation.setEmulatedMedia", map[string]any{"features": []any{}})
	b.eval(`(()=>{const e=document.querySelector('[data-setting=theme]');e.value='light';e.dispatchEvent(new Event('change',{bubbles:true}));return true})()`, nil)
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1600, "height": 900, "deviceScaleFactor": 1, "mobile": false})
}
