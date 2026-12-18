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

// The host terminals of the state filter fixture: one tmux shell pane idle
// for three days, which Active hides, and one used a minute ago, which it
// shows. Host terminals have no state.
const (
	stateFilterIdlePane = "/dev/pts/901"
	stateFilterBusyPane = "/dev/pts/902"
)

// Synthetic permitted dashboard data, not a chat-service or agent capture.
// No daemon, host discovery, agent or external service is used.
func TestDashboardStateFilterRows(t *testing.T) {
	for _, lang := range []string{"en", "ja"} {
		t.Run(lang, func(t *testing.T) {
			for _, width := range []int{1280, 390} {
				t.Run(fmt.Sprint(width), func(t *testing.T) { stateFilterRowsBrowser(t, lang, width) })
			}
		})
	}
}

func stateFilterRowsBrowser(t *testing.T, lang string, width int) {
	states := []string{"creating", "idle", "running", "waiting", "asleep", "closed", "removed", "failed"}
	var threads []map[string]any
	for n, state := range states {
		threads = append(threads, map[string]any{"id": n + 1, "scope": "permitted", "state": state,
			"links": []any{}, "title": "Synthetic " + state, "repo": "https://example.test/project",
			"created": "2026-01-01T00:00:00Z", "updated": "2026-01-01T00:00:00Z"})
	}
	pane := func(device, id string, idle time.Duration) map[string]any {
		return map[string]any{"device": device, "process": "zsh", "activity": time.Now().Add(-idle).UTC().Format(time.RFC3339),
			"tmux": map[string]any{"pane": id, "session": "work", "window": id[1:], "index": "0", "attached": false}}
	}
	hostTerms := []any{pane(stateFilterIdlePane, "%1", 72*time.Hour), pane(stateFilterBusyPane, "%2", time.Minute)}
	page := os.Getenv("HATAORI_STATE_FILTER_PAGE")
	if page == "" {
		page = "../../internal/dashboard/page"
	}
	files := http.FileServer(http.Dir(page))
	var mu sync.Mutex
	var unexpected []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			files.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer fixture-filter-session" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		for key := range r.URL.Query() {
			if key != "thread" && key != "recent" && key != "events" && key != "after" {
				mu.Lock()
				unexpected = append(unexpected, "query:"+key)
				mu.Unlock()
			}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			mu.Lock()
			unexpected = append(unexpected, r.Method+":"+r.URL.RequestURI())
			mu.Unlock()
			w.WriteHeader(http.StatusForbidden)
			return
		}
		answer := func(v any) { json.NewEncoder(w).Encode(v) }
		switch r.URL.Path {
		case "/api/me":
			answer(map[string]any{"person": "fixture-reader", "way": "web", "passkey": false})
		case "/api/threads":
			answer(threads)
		case "/api/thread":
			id, _ := strconv.Atoi(r.URL.Query().Get("thread"))
			if id < 1 || id > len(threads) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			answer(threads[id-1])
		case "/api/scopes":
			answer([]any{map[string]any{"key": "permitted", "name": "Synthetic permitted scope"}})
		case "/api/layout", "/api/limits", "/api/clients", "/api/pluginviews":
			answer([]any{})
		case "/api/act/may", "/api/operate/may":
			answer(map[string]any{"may": false})
		case "/api/dashboard-access":
			answer(map[string]any{"may_decide": false})
		case "/api/hostterminals":
			answer(hostTerms)
		case "/api/workspace":
			w.WriteHeader(http.StatusForbidden)
		case "/api/events":
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, ": fixture\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			mu.Lock()
			unexpected = append(unexpected, r.Method+":"+r.URL.Path)
			mu.Unlock()
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(s.Close)
	b := newBrowser(t, "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1")
	b.call("Page.enable", map[string]any{})
	b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": `localStorage.setItem('hataori-session', 'fixture-filter-session');`})
	b.call("Page.navigate", map[string]any{"url": s.URL + "/?lang=" + lang})
	b.until("permitted state counts without a chat layout", `document.querySelectorAll('.counts [data-count]').length === 9`)
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": 844, "deviceScaleFactor": 1, "mobile": false})
	b.until("requested sidebar layout", fmt.Sprintf(`!!document.querySelector('.channel-narrow-list') === %t`, width == 390))
	// Before any choice is kept, and again once Active is kept.
	stateRoundTripKeepsShow(b, width)
	b.chooseShow("active")
	stateRoundTripKeepsShow(b, width)
	choices := []string{"closed", "removed", "asleep", "creating", "idle", "running", "waiting", "failed", "attention"}
	if width == 390 {
		choices[0], choices[1] = choices[1], choices[0]
	}
	for _, state := range choices {
		// Every state begins from Active. This is the broken interaction:
		// closed/removed/asleep used to advertise one but render no row.
		b.chooseShow("active")
		b.until("Active clears explicit states", `document.querySelector('.show').dataset.show === 'active' && !document.querySelector('.counts button[aria-pressed=true]')`)
		b.openSidebarFilters()
		b.click(fmt.Sprintf(`[data-filter-state=%s]`, state))
		stateFilterRowsMatch(t, b, state, width)
		b.until("explicit state visibly selects All", `document.querySelector('.show').dataset.show === 'all'`)
		b.click(`.filter-popover [popovertargetaction=hide]`)
		// Footer and popover must use the same interaction in both sizes.
		b.chooseShow("active")
		b.click(fmt.Sprintf(`.counts [data-count=%s] button`, state))
		stateFilterRowsMatch(t, b, state, width)
	}
	b.openSidebarFilters()
	b.click(`[data-filter-state=attention]`)
	b.click(`[data-filter-state=closed]`)
	b.click(`[data-filter-state=removed]`)
	b.until("multiple explicit states include closed and removed", `document.querySelectorAll('.counts button[aria-pressed=true]').length === 2`)
	stateFilterRowsMatch(t, b, "closed", width)
	stateFilterRowsMatch(t, b, "removed", width)
	b.click(`.filter-popover [popovertargetaction=hide]`)
	b.click(`[data-app-view=overview]`)
	b.click(`[data-overview-show=active]`)
	b.click(`[data-app-view=work]`)
	b.until("Overview Active also clears sidebar state selection", `document.querySelector('.show').dataset.show === 'active' && !document.querySelector('.counts button[aria-pressed=true]')`)
	b.openSidebarFilters()
	b.click(`[data-filter-state=closed]`)
	b.click(`.filter-heading > button`)
	b.until("Clear all restores Active", `document.querySelector('.show').dataset.show === 'active' && !document.querySelector('.counts button[aria-pressed=true]')`)
	b.until("Active hides inactive rows and keeps permitted attention", `(() => {
		const list = document.querySelector('.channel-narrow-list') ? '.narrow-list' : '.threads';
		return !document.querySelector(list+' .row[data-state=closed],'+list+' .row[data-state=removed],'+list+' .row[data-state=asleep]') &&
			document.querySelectorAll('[data-section=attention] .row').length === 2 &&
			document.querySelector('.counts [data-count=closed]').dataset.n === '1';
	})()`)
	b.click(`.filter-popover [popovertargetaction=hide]`)
	stateSelectionKeepsShow(t, b, width)
	mu.Lock()
	defer mu.Unlock()
	if len(unexpected) > 0 {
		t.Fatalf("presentation filters made unexpected requests: %v", unexpected)
	}
}

// stateRoundTripKeepsShow checks that, from Active, a state selected and
// cleared again, by the footer and by the popover, returns to Active
// without writing the person's saved Active/All choice, and that while it
// is selected the idle shell pane Active hides is not added (#2044).
func stateRoundTripKeepsShow(b *browser, width int) {
	b.t.Helper()
	hosts := ".tree [data-node=host] [data-host]"
	if width == 390 {
		hosts = ".narrow-list [data-host]"
	} else {
		b.unfoldHosts()
	}
	var saved any
	b.eval(`localStorage.getItem('hataori.show')`, &saved)
	keep, err := json.Marshal(saved)
	if err != nil {
		b.t.Fatal(err)
	}
	noIdlePane := func(what string) {
		b.t.Helper()
		b.until(what, fmt.Sprintf(`(() => {
			const shown = [...document.querySelectorAll(%q)].map(e => e.dataset.host);
			return shown.includes(%q) && !shown.includes(%q);
		})()`, hosts, stateFilterBusyPane, stateFilterIdlePane))
	}
	selected := func(what, state string) {
		b.t.Helper()
		b.until(what, fmt.Sprintf(`document.querySelector('.counts [data-count=%s] button').getAttribute('aria-pressed') === 'true' &&
			document.querySelector('.show').dataset.show === 'all'`, state))
		noIdlePane(what + " adds no idle shell pane")
	}
	activeAgain := func(what string) {
		b.t.Helper()
		b.until(what, fmt.Sprintf(`document.querySelector('.show').dataset.show === 'active' &&
			!document.querySelector('.counts button[aria-pressed=true]') &&
			JSON.stringify(localStorage.getItem('hataori.show')) === %q`, keep))
		noIdlePane(what + " hides the idle shell pane")
	}
	activeAgain("Active before a state is selected")
	b.click(`.counts [data-count=running] button`)
	selected("a footer state", "running")
	b.click(`.counts [data-count=running] button`)
	activeAgain("clearing the footer state returns to the saved Active")
	b.openSidebarFilters()
	b.click(`[data-filter-state=asleep]`)
	selected("a popover state", "asleep")
	b.click(`[data-filter-state=asleep]`)
	activeAgain("clearing the popover state returns to the saved Active")
	b.click(`.filter-popover [popovertargetaction=hide]`)
}

func stateFilterRowsMatch(t *testing.T, b *browser, state string, width int) {
	t.Helper()
	rows := ".threads .row[data-thread]"
	if width == 390 {
		rows = ".narrow-list .row[data-thread]"
	}
	// Attention stays pinned even outside the selected state. Count only
	// rows of this state; Tree has its own additional attention section.
	b.until("selected "+state+" rows equal footer and popover counts", fmt.Sprintf(`(() => {
		const state = %q;
		const allRows = [...document.querySelectorAll(%q)];
		const attention = e => ['waiting','failed'].includes(e.dataset.state);
		const rows = allRows.filter(e => state === 'attention' ? attention(e) : e.dataset.state === state);
		const selected = [...document.querySelectorAll('.counts [data-count]')].filter(e => e.querySelector('button').getAttribute('aria-pressed') === 'true').map(e => e.dataset.count);
		const onlySelected = allRows.every(e => selected.includes(e.dataset.state) ||
			(selected.includes('attention') && attention(e)) || !!e.closest('.narrow-list [data-section=attention]'));
		const count = document.querySelector('.counts [data-count="'+state+'"]');
		const option = document.querySelector('[data-filter-state="'+state+'"]');
		return onlySelected && count?.dataset.n === (state === 'attention' ? '2' : '1') && rows.length === Number(count.dataset.n) &&
			count.querySelector('button').getAttribute('aria-pressed') === 'true' &&
			count.textContent === option?.textContent;
	})()`, state, rows))
}

// stateSelectionKeepsShow checks that a state selection overrides the
// Active/All choice only while states are selected: clearing the last
// state, in the footer or the popover, returns to the choice in effect
// before, and neither a selection nor a reload changes the kept choice.
func stateSelectionKeepsShow(t *testing.T, b *browser, width int) {
	t.Helper()
	const activeRows = `(() => {
		const list = document.querySelector('.channel-narrow-list') ? '.narrow-list' : '.threads';
		return document.querySelector('.show').dataset.show === 'active' &&
			!document.querySelector('.counts button[aria-pressed=true]') &&
			!document.querySelector(list+' .row[data-state=closed],'+list+' .row[data-state=removed],'+list+' .row[data-state=asleep]') &&
			localStorage.getItem('hataori.show') === 'active';
	})()`
	const selected = `document.querySelector('.show').dataset.show === 'all' && localStorage.getItem('hataori.show') === 'active'`
	b.chooseShow("active")
	b.until("Active is the kept choice", activeRows)
	b.click(`.counts [data-count=closed] button`)
	b.until("a footer state shows All rows without keeping All", selected)
	stateFilterRowsMatch(t, b, "closed", width)
	b.click(`.counts [data-count=closed] button`)
	b.until("clearing the footer state returns to Active", activeRows)
	b.click(`[data-app-view=overview]`)
	b.until("Overview is on Active again", `document.querySelector('[data-overview-show=active]').getAttribute('aria-pressed') === 'true'`)
	b.click(`[data-app-view=work]`)
	b.openSidebarFilters()
	b.click(`[data-filter-state=closed]`)
	b.click(`[data-filter-state=asleep]`)
	b.until("popover states show All rows without keeping All", selected)
	b.click(`[data-filter-state=closed]`)
	b.click(`[data-filter-state=asleep]`)
	b.click(`.filter-popover [popovertargetaction=hide]`)
	b.until("clearing the last popover state returns to Active", activeRows)
	b.click(`.counts [data-count=running] button`)
	b.until("a selected state before reload", selected)
	b.call("Page.reload", map[string]any{})
	b.until("state counts after reload", `document.querySelectorAll('.counts [data-count]').length === 9`)
	b.until("reload opens on the kept Active choice", activeRows)
}
