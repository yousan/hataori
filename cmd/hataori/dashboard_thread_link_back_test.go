package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/yousan/hataori/internal/control"
)

// Exercise the shipped app against the isolated machine-page API fixture.
// Neither a real agent nor a tmux session is involved.
func TestDashboardThreadLinkBack(t *testing.T) {
	for _, earlierSite := range []bool{false, true} {
		t.Run(fmt.Sprintf("earlier-site=%t", earlierSite), func(t *testing.T) {
			_, b := machinePage(t, "en")
			var origin string
			b.eval(`location.origin`, &origin)
			b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 390, "height": 844, "deviceScaleFactor": 1, "mobile": true})
			if earlierSite {
				other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					fmt.Fprint(w, "<!doctype html><p id=other>Another site</p>")
				}))
				t.Cleanup(other.Close)
				b.call("Page.navigate", map[string]any{"url": other.URL})
				b.until("the earlier site", `!!document.querySelector('#other')`)
				b.call("Page.resetNavigationHistory", map[string]any{})
			}
			b.call("Page.navigate", map[string]any{"url": origin + "/?thread=1&lang=en"})
			b.until("the linked thread on a narrow screen", `!!document.querySelector('.shell.narrow [data-narrow-thread="1"] .xterm')`)
			if !earlierSite {
				b.call("Page.resetNavigationHistory", map[string]any{})
			}
			var entries int
			b.eval(`history.length`, &entries)
			want := 1
			if earlierSite {
				want = 2
			}
			if entries != want {
				t.Fatalf("history has %d entries, want %d", entries, want)
			}
			b.click(`.narrow-back`)
			list := fmt.Sprintf(`location.origin === %q && !!document.querySelector('.narrow-list .row[data-thread="2"]') && !document.querySelector('[data-narrow-thread]')`, origin)
			b.until("the list within the dashboard after linked Back", list)
			b.eval(`window.__beforeReload = true`, nil)
			b.call("Page.reload", map[string]any{})
			b.until("the list after reload", `!window.__beforeReload && `+list)

			b.click(`.narrow-list .row[data-thread="2"]`)
			thread := `!!document.querySelector('[data-narrow-thread="2"]')`
			b.until("another thread opened from the list", thread)
			b.eval(`window.__beforeReload = true`, nil)
			b.call("Page.reload", map[string]any{})
			b.until("the same thread after reload", `!window.__beforeReload && `+thread)
			b.eval(`history.back(); true`, nil)
			b.until("the list after browser Back", list)
			b.eval(`history.forward(); true`, nil)
			b.until("the thread after browser Forward", thread)
			b.click(`.narrow-back`)
			b.until("the list after in-app Back from a pushed entry", list)
		})
	}
}

func TestDashboardThreadLinkBackAfterRemoval(t *testing.T) {
	a, b := machinePage(t, "en")
	var origin string
	b.eval(`location.origin`, &origin)
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 390, "height": 844, "deviceScaleFactor": 1, "mobile": true})
	b.call("Page.navigate", map[string]any{"url": origin + "/?thread=1&lang=en"})
	b.until("the linked thread", `!!document.querySelector('[data-narrow-thread="1"]')`)
	b.click(`.narrow-back`)
	b.until("the list after linked Back", `!!document.querySelector('.narrow-list .row[data-thread="2"]')`)
	b.click(`.narrow-list .row[data-thread="2"]`)
	b.until("the second thread", `!!document.querySelector('[data-narrow-thread="2"]')`)

	// A thread can disappear from this person's permitted list while open.
	a.mu.Lock()
	a.threads = a.threads[:1]
	a.pos++
	for _, ch := range a.streams {
		ch <- control.Event{Kind: "machine_availability", Thread: 1, Scope: "visible", Pos: a.pos}
	}
	a.mu.Unlock()
	list := `!!document.querySelector('.narrow-list .row[data-thread="1"]') && !document.querySelector('[data-narrow-thread]')`
	b.until("the list after the second thread disappears", list+` && history.state === null`)
	b.eval(`history.back(); true`, nil)
	b.until("the earlier list entry", list+` && history.state?.hataoriThread === null`)
	b.eval(`history.forward(); true`, nil)
	b.until("the cleared entry stays on the list instead of reopening the original link", list+` && history.state === null`)
}
