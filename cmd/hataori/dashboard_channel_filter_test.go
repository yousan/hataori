package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// All names, identities and responses here are synthetic. This serves the
// committed page with a recording API fixture: no daemon, agent, tmux, host
// terminal discovery, real config or external service is started or read.
func TestDashboardChannelSelector(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"en", "ja"} {
		t.Run(lang, func(t *testing.T) {
			for _, scheme := range []string{"light", "dark"} {
				t.Run(scheme, func(t *testing.T) { channelSelectorBrowser(t, lang, scheme, false) })
			}
		})
	}
}

func channelSelectorBrowser(t *testing.T, lang, scheme string, sidebar bool) {
	screenshotName := lang
	if scheme == "dark" {
		screenshotName += "-dark-start"
	}
	var mu sync.Mutex
	var writes, unexpected []string
	var sends []map[string]any
	var revoked, empty, noIdentity bool
	var refuseReads bool
	var identityGate chan struct{}
	thread := func(id int, scope, state string) map[string]any {
		return map[string]any{"id": id, "scope": scope, "state": state, "links": []any{}, "repo": "https://example.test/project", "title": fmt.Sprintf("Synthetic task %d", id), "created": "2026-01-01T00:00:00Z", "updated": "2026-01-01T00:00:00Z", "requests": []any{}, "events": []any{}}
	}
	threads := []map[string]any{thread(1, "build", "running"), thread(2, "build", "asleep"), thread(3, "design", "waiting")}
	threads[2]["requests"] = []any{map[string]any{"id": "fixture-question", "kind": 0, "text": "Synthetic review question"}}
	pageDir := os.Getenv("HATAORI_CHANNEL_PAGE")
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
		w.Header().Set("Content-Type", "application/json")
		person := "fixture-a"
		if r.Header.Get("Authorization") == "Bearer fixture-session-b" {
			person = "fixture-b"
		} else if r.Header.Get("Authorization") != "Bearer fixture-session-a" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// A channel choice must never enter any read/action request.
		for key := range r.URL.Query() {
			if key != "thread" && key != "recent" && key != "events" && key != "limit" && key != "before" && key != "after" {
				unexpected = append(unexpected, "query:"+key)
			}
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			writes = append(writes, r.URL.Path)
			if r.URL.Path == "/api/send" {
				var body map[string]any
				if json.NewDecoder(r.Body).Decode(&body) != nil || person != "fixture-a" {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				sends = append(sends, body)
				fmt.Fprint(w, `{}`)
				return
			}
			unexpected = append(unexpected, r.Method+":"+r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		answer := func(v any) { json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/api/me":
			if noIdentity {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if gate := identityGate; gate != nil {
				mu.Unlock()
				select {
				case <-gate:
				case <-r.Context().Done():
				}
				mu.Lock()
			}
			answer(map[string]any{"person": person, "way": "web", "passkey": false})
		case "/api/threads":
			if refuseReads {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if empty {
				answer([]any{})
				return
			}
			if revoked {
				answer(threads[:2])
				return
			}
			answer(threads)
		case "/api/thread":
			n, _ := strconv.Atoi(r.URL.Query().Get("thread"))
			if n < 1 || n > 3 || revoked && n == 3 {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			answer(threads[n-1])
		case "/api/scopes":
			scopes := []any{map[string]any{"key": "build", "name": "#Builds"}}
			if !revoked {
				scopes = append(scopes, map[string]any{"key": "design", "name": "#設計"})
			}
			if empty {
				scopes = []any{}
			}
			answer(scopes)
		case "/api/layout":
			channels := []any{map[string]any{"id": "lobby", "name": "#Lobby", "threads": []any{}}, map[string]any{"id": "build", "name": "#Builds", "scope": "build", "threads": []any{map[string]any{"id": "open", "thread": 1}, map[string]any{"id": "chat-only", "name": "Synthetic chat thread", "url": "https://chat.example.test/chat-only"}}}}
			if !revoked {
				channels = append(channels, map[string]any{"id": "design", "name": "#設計", "scope": "design", "threads": []any{map[string]any{"id": "review", "thread": 3}}})
			}
			if empty {
				answer([]any{})
				return
			}
			answer([]any{map[string]any{"client": "fixture", "groups": []any{map[string]any{"id": "work", "name": "Synthetic work", "channels": channels}}}})
		case "/api/act/may":
			answer(map[string]any{"may": person == "fixture-a"})
		case "/api/operate/may":
			answer(map[string]any{"may": false})
		case "/api/dashboard-access":
			answer(map[string]any{"may_decide": false})
		case "/api/limits", "/api/clients", "/api/threadevents", "/api/pluginviews":
			answer([]any{})
		case "/api/hostterminals":
			w.WriteHeader(http.StatusForbidden)
		case "/api/workspace":
			answer(map[string]any{"branch": "synthetic-work", "base": "main", "added": 0, "removed": 0, "uncommitted": 0, "unpushed": 0})
		case "/api/events", "/api/terminal":
			if r.Method == "HEAD" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, ": fixture\n\n")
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
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1280, "height": 800, "deviceScaleFactor": 1, "mobile": false})
	b.call("Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{{"name": "prefers-color-scheme", "value": scheme}}})
	b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": `if (!localStorage.getItem('hataori-session')) localStorage.setItem('hataori-session', 'fixture-session-a');`})
	navigate := func() {
		b.call("Page.navigate", map[string]any{"url": s.URL + "/?lang=" + lang})
		b.until("three available synthetic channels", `document.querySelector('.channel-filter summary')?.textContent.includes('3')`)
	}
	navigate()
	b.until("permitted identity", `document.querySelector('.me-name')?.textContent === 'fixture-a'`)
	if sidebar {
		sidebarFiltersBrowser(t, b, lang, scheme)
		return
	}
	// Baseline is the delivered page with the selector collapsed/showing all.
	channelScreenshot(t, b, "before-"+screenshotName)
	b.openSidebarFilters()
	b.click(`.channel-filter summary`)
	b.until("selector choices", `document.querySelectorAll('[data-channel-option]').length === 3`)
	setSearch := func(query string) {
		b.eval(fmt.Sprintf(`(() => { const e = document.querySelector('.channel-filter input[type="search"]'); Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(e, %q); e.dispatchEvent(new Event('input', {bubbles:true})); return true; })()`, query), nil)
	}
	setSearch("BUILD")
	b.until("channel name search", `document.querySelectorAll('[data-channel-option]').length === 1 && document.querySelector('[data-channel-option="scope:build"]') !== null`)
	setSearch("missing-channel")
	b.until("channel search empty state", `document.querySelector('.channel-filter [role="status"]') && document.querySelectorAll('[data-channel-option]').length === 0`)
	setSearch("")
	// Served excludes the unserved layout channel without changing the tree's order.
	b.click(`.channel-filter [data-preset="served"]`)
	b.until("served preset", `!document.querySelector('[data-tree-item="chan:fixture/lobby"]') && !!document.querySelector('[data-tree-item="scope:build"]') && !!document.querySelector('[data-tree-item="scope:design"]')`)
	// Native checkbox keyboard interaction, not a synthetic click handler.
	b.eval(`document.querySelector('[data-channel-option="chan:fixture/lobby"] input').focus(); true`, nil)
	for i := 0; i < 2; i++ {
		b.call("Input.dispatchKeyEvent", map[string]any{"type": "keyDown", "key": " ", "code": "Space", "windowsVirtualKeyCode": 32})
		b.call("Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": " ", "code": "Space", "windowsVirtualKeyCode": 32})
		b.until("keyboard toggles channel visibility", fmt.Sprintf(`!!document.querySelector('[data-tree-item="chan:fixture/lobby"]') === %t`, i == 0))
	}
	b.eval(`(() => { const n = document.querySelector('.tree [data-node="scope:build"]'); if (n.dataset.open !== 'yes') n.querySelector(':scope > .node-head').click(); return true; })()`, nil)
	b.until("build row", `!!document.querySelector('.threads .row[data-thread="1"]')`)
	b.click(`.threads .row[data-thread="1"]`)
	b.until("open input for permitted thread", `!!document.querySelector('[data-input-box="1"] textarea')`)
	var tabsBefore string
	b.eval(`JSON.stringify([...document.querySelectorAll('.tab[data-tab]')].map(e => [e.dataset.tab,e.className]))`, &tabsBefore)
	// Hiding a channel leaves its tab and actions available and does not stop work.
	b.click(`[data-channel-option="scope:build"] input`)
	b.until("hidden channel and intact tab", `!document.querySelector('[data-tree-item="scope:build"]') && !!document.querySelector('[data-input-box="1"] textarea')`)
	var tabsAfter string
	b.eval(`JSON.stringify([...document.querySelectorAll('.tab[data-tab]')].map(e => [e.dataset.tab,e.className]))`, &tabsAfter)
	if tabsAfter != tabsBefore {
		t.Fatal("filter changed open/selected tabs")
	}
	mu.Lock()
	if len(writes) != 0 {
		t.Errorf("selector issued a mutation: %v", writes)
	}
	mu.Unlock()
	b.eval(`(() => { const e = document.querySelector('[data-input-box="1"] textarea'); Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype,'value').set.call(e,'Synthetic follow-up'); e.dispatchEvent(new Event('input',{bubbles:true})); return true; })()`, nil)
	b.click(`[data-input-box="1"] .box-send`)
	b.until("existing send action completes while its channel is hidden", `document.querySelector('[data-input-box="1"] textarea').value === ''`)
	mu.Lock()
	if len(sends) != 1 || sends[0]["thread"] != float64(1) || sends[0]["text"] != "Synthetic follow-up" || len(sends[0]) != 3 {
		t.Errorf("existing action changed: %+v", sends)
	}
	mu.Unlock()
	// Favorite selection remains distinct from thread search and the attention list.
	b.click(`[data-channel-option="scope:build"] button`)
	b.click(`.channel-filter [data-preset="favorites"]`)
	b.until("favorite-only tree, cross-channel attention", `!!document.querySelector('[data-tree-item="scope:build"]') && !document.querySelector('[data-tree-item="scope:design"]') && !!document.querySelector('[data-section="attention"] .row[data-thread="3"]')`)
	b.filter("no-thread-matches")
	b.until("thread search empty state", `!!document.querySelector('[data-section="threads"] .none')`)
	b.filter("")
	wantTheme := "dark"
	if scheme == "dark" {
		wantTheme = "light"
	}
	b.click(`[data-tool="theme"]`)
	b.until(wantTheme+" selector theme", `document.documentElement.dataset.theme === `+js(wantTheme))
	channelScreenshot(t, b, "after-"+screenshotName)
	// Reload the same identity restores favorites/preset without storing a bearer.
	navigate()
	b.openSidebarFilters()
	b.click(`.channel-filter summary`)
	b.until("restored favorite preset", `document.querySelector('[data-preset="favorites"]')?.getAttribute('aria-pressed') === 'true' && document.querySelector('[data-channel-option="scope:build"] button')?.getAttribute('aria-pressed') === 'true'`)
	var safe bool
	b.eval(`Object.keys(localStorage).filter(k=>k.startsWith('hataori.channels.')).every(k=>!JSON.stringify([k,localStorage[k]]).match(/fixture-session|fixture-a|fixture-b|#Builds|#設計/))`, &safe)
	if !safe {
		t.Fatal("channel preferences stored credentials or channel names")
	}
	// Another person starts with defaults; resetting B cannot erase A's favorites.
	b.eval(`localStorage.setItem('hataori-session','fixture-session-b'); true`, nil)
	navigate()
	b.openSidebarFilters()
	b.click(`.channel-filter summary`)
	b.until("different person starts with all channels", `document.querySelector('[data-preset="all"]')?.getAttribute('aria-pressed') === 'true' && document.querySelector('[data-channel-option="scope:build"] button')?.getAttribute('aria-pressed') === 'false'`)
	b.click(`.channel-filter [data-preset="favorites"]`)
	b.until("no favorites empty state", `!!document.querySelector('.channel-filter > [role="status"]') && !document.querySelector('[data-tree-item="scope:build"]')`)
	b.click(`.channel-filter-heading button`)
	b.eval(`localStorage.setItem('hataori-session','fixture-session-a'); true`, nil)
	navigate()
	b.openSidebarFilters()
	b.click(`.channel-filter summary`)
	b.until("first person's favorites preserved", `document.querySelector('[data-preset="favorites"]')?.getAttribute('aria-pressed') === 'true'`)
	// Narrow mode uses the same choices and always retains needs-attention access.
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 390, "height": 844, "deviceScaleFactor": 1, "mobile": false})
	b.until("narrow selector", `!!document.querySelector('.channel-narrow-list .channel-filter')`)
	b.openSidebarFilters()
	b.click(`.channel-filter summary`)
	b.until("narrow running choice", `!!document.querySelector('[data-section="running"] .row[data-thread="1"]')`)
	b.click(`[data-channel-option="scope:build"] input`)
	b.until("empty selection with attention access", `!document.querySelector('[data-section="running"] .row') && !!document.querySelector('[data-section="attention"] .row[data-thread="3"]') && !!document.querySelector('.channel-filter > [role="status"]')`)
	var fits bool
	b.eval(`document.documentElement.scrollWidth <= innerWidth && [...document.querySelectorAll('.channel-filter button,.channel-filter input[type="search"]')].every(e=>e.getBoundingClientRect().right <= innerWidth)`, &fits)
	if !fits {
		t.Fatal("selector overflows narrow viewport")
	}
	channelScreenshot(t, b, "narrow-"+screenshotName)
	b.click(`.channel-filter-heading button`)
	b.until("reset shows all", `document.querySelector('.channel-filter summary').textContent.includes('3')`)
	b.eval(`Object.keys(localStorage).some(k=>k.startsWith('hataori.channels.'))`, &safe)
	if safe {
		t.Fatal("reset did not remove this person's preference")
	}
	// Persist a soon-revoked key, reload with reduced permitted layout: no resurrection.
	b.openSidebarFilters()
	b.click(`.channel-filter summary`)
	b.click(`[data-channel-option="scope:design"] button`)
	b.click(`.channel-filter [data-preset="favorites"]`)
	mu.Lock()
	revoked = true
	mu.Unlock()
	b.call("Page.navigate", map[string]any{"url": s.URL + "/?lang=" + lang})
	b.until("revoked channel reconciled", `document.querySelector('.channel-filter summary')?.textContent.includes('0') && document.querySelector('.channel-filter summary')?.textContent.includes('2')`)
	b.openSidebarFilters()
	b.click(`.channel-filter summary`)
	b.until("no revoked preference retained", `!document.querySelector('[data-channel-option="scope:design"]') && Object.keys(localStorage).filter(k=>k.startsWith('hataori.channels.')).every(k=>!localStorage[k].includes('scope:design'))`)
	mu.Lock()
	empty = true
	mu.Unlock()
	b.call("Page.navigate", map[string]any{"url": s.URL + "/?lang=" + lang})
	b.until("no available channels empty state", `document.querySelector('.channel-filter summary')?.textContent.includes('0')`)
	b.openSidebarFilters()
	b.click(`.channel-filter summary`)
	b.until("empty options explanation", `!!document.querySelector('.channel-filter details [role="status"]') && document.querySelectorAll('[data-channel-option]').length === 0`)
	// A missing identity cannot adopt or overwrite the preceding person's filter.
	mu.Lock()
	empty = false
	revoked = false
	noIdentity = true
	mu.Unlock()
	navigate()
	b.openSidebarFilters()
	b.click(`.channel-filter summary`)
	b.until("unknown identity defaults to all", `document.querySelector('[data-preset="all"]')?.getAttribute('aria-pressed') === 'true'`)
	var persistedBefore, persistedAfter string
	b.eval(`JSON.stringify(Object.keys(localStorage).filter(k=>k.startsWith('hataori.channels.')).map(k=>[k,localStorage[k]]))`, &persistedBefore)
	b.click(`.channel-filter [data-preset="served"]`)
	b.until("unknown identity can filter in memory", `document.querySelector('[data-preset="served"]')?.getAttribute('aria-pressed') === 'true'`)
	b.eval(`JSON.stringify(Object.keys(localStorage).filter(k=>k.startsWith('hataori.channels.')).map(k=>[k,localStorage[k]]))`, &persistedAfter)
	if persistedAfter != persistedBefore {
		t.Fatal("unknown identity wrote shared or another person's preferences")
	}
	// Refusing just preference storage must leave controls usable and truthful.
	mu.Lock()
	noIdentity = false
	mu.Unlock()
	b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": `for (const name of ['getItem','setItem','removeItem']) { const original = Storage.prototype[name]; Storage.prototype[name] = function(key,...args) { if (key.startsWith('hataori.channels.')) throw new Error('fixture storage denied'); return original.call(this,key,...args); }; }`})
	navigate()
	b.openSidebarFilters()
	b.click(`.channel-filter summary`)
	b.click(`.channel-filter [data-preset="favorites"]`)
	b.until("storage failure leaves usable in-memory choice", `document.querySelector('[data-preset="favorites"]')?.getAttribute('aria-pressed') === 'true' && !!document.querySelector('.channel-filter > [role="status"]')`)
	b.click(`.channel-filter-heading button`)
	b.until("storage failure reset works", `document.querySelector('[data-preset="all"]')?.getAttribute('aria-pressed') === 'true'`)
	// A late /api/me response must not restore a signed-out person's namespace.
	b.call("Emulation.clearDeviceMetricsOverride", map[string]any{})
	b.until("wide identity bar before the race", `document.querySelector('.shell')?.dataset.layout === 'wide' && !!document.querySelector('.me-name')`)
	b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": `const originalFetch = window.fetch; window.__identityReplies = 0; window.fetch = (...args) => originalFetch(...args).then(r => { if (args[0] === '/api/me') window.__identityReplies++; return r; });`})
	mu.Lock()
	refuseReads = true
	identityGate = make(chan struct{})
	mu.Unlock()
	b.call("Page.navigate", map[string]any{"url": s.URL + "/?lang=" + lang})
	b.until("signed out before identity returns", `!!document.querySelector('.signed-out')`)
	mu.Lock()
	close(identityGate)
	identityGate = nil
	mu.Unlock()
	b.until("late identity response completed", `window.__identityReplies > 0`)
	b.eval(`new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => resolve(true))))`, nil)
	var lateIdentity bool
	b.eval(`!!document.querySelector('.me-name') || !document.querySelector('.signed-out')`, &lateIdentity)
	if lateIdentity {
		t.Fatal("late identity response restored a signed-out identity")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(unexpected) != 0 {
		t.Errorf("unexpected request or filter transport: %v", unexpected)
	}
	if len(writes) != 1 || writes[0] != "/api/send" {
		t.Errorf("unexpected worker/action mutations: %v", writes)
	}
}

// Optional evidence contains only the synthetic fixture above. It is not a
// production screenshot or operator acceptance of the deployed dashboard.
func channelScreenshot(t *testing.T, b *browser, name string) {
	t.Helper()
	dir := os.Getenv("HATAORI_CHANNEL_SCREENSHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	var shot struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(b.call("Page.captureScreenshot", map[string]any{"format": "png"}), &shot); err != nil {
		t.Fatal(err)
	}
	data, err := base64.StdEncoding.DecodeString(shot.Data)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name+".png"), data, 0644); err != nil {
		t.Fatal(err)
	}
}
