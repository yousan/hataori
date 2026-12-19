package main

import (
	"fmt"
	"os"
	"testing"
)

// Reuse the channel selector's synthetic server, including its attention and
// archived threads, without starting a daemon or reading external data.
func TestDashboardSidebarFilters(t *testing.T) {
	t.Parallel()
	for _, lang := range []string{"en", "ja"} {
		t.Run(lang, func(t *testing.T) {
			for _, scheme := range []string{"light", "dark"} {
				t.Run(scheme, func(t *testing.T) { channelSelectorBrowser(t, lang, scheme, true) })
			}
		})
	}
}

func sidebarFiltersBrowser(t *testing.T, b *browser, lang, scheme string) {
	t.Helper()
	name := "sidebar-" + lang + "-" + scheme
	// Optional screenshot-only mode serves a separately retained baseline build.
	// It supplies before evidence, never acceptance of the changed behavior.
	if os.Getenv("HATAORI_FILTER_BASELINE") == "1" {
		channelScreenshot(t, b, "before-"+name)
		return
	}
	key := func(key, code string, vk int) {
		t.Helper()
		text := ""
		if key == "Enter" {
			text = "\r"
		}
		if key == " " {
			text = " "
		}
		b.key(key, code, vk, 0, text)
	}
	b.until("one sidebar entry point beside text search", `(() => {
		const button = document.querySelector('.tree-top .filter-trigger');
		const input = document.querySelector('.tree-top .filter');
		return !!button?.getAttribute('aria-label') && button.parentElement.parentElement === input.parentElement &&
			!document.querySelector('.tools .show') && !document.querySelector('.tree > .channel-filter');
	})()`)
	b.eval(`document.querySelector('.filter-trigger').focus(); true`, nil)
	key("Enter", "Enter", 13)
	b.until("Enter opens popover", `document.querySelector('.filter-popover').matches(':popover-open') && document.querySelector('.filter-trigger').getAttribute('aria-expanded') === 'true'`)
	b.until("popover and footer agree on every count", `(() => {
		const counts = [...document.querySelectorAll('.counts [data-count]')];
		return counts.length === 4 && counts.every(e => e.querySelector('button').textContent === document.querySelector('[data-filter-state="'+e.dataset.count+'"]').textContent) &&
			document.querySelector('.counts [data-count=attention]').dataset.n === '1';
	})()`)
	b.click(`[data-filter-state=running]`)
	b.until("state immediately narrows rows and sets footer pressed", `document.querySelector('.counts [data-count=running] button').getAttribute('aria-pressed') === 'true' && !document.querySelector('.threads .row[data-thread="3"]')`)
	b.click(`[data-filter-state=asleep]`)
	b.click(`.filter-popover [data-choice=all]`)
	b.until("multiple states include archive without waiting rows", `document.querySelector('[data-filter-state=asleep]').getAttribute('aria-pressed') === 'true' && document.querySelector('[data-filter-state=running]').getAttribute('aria-pressed') === 'true' && !!document.querySelector('[data-archived="1"]') && !document.querySelector('.threads .row[data-thread="3"]')`)
	channelScreenshot(t, b, "open-"+name)
	key("Escape", "Escape", 27)
	b.until("Escape closes and restores focus", `!document.querySelector('.filter-popover').matches(':popover-open') && document.activeElement === document.querySelector('.filter-trigger') && document.querySelector('.filter-trigger').getAttribute('aria-expanded') === 'false'`)
	key(" ", "Space", 32)
	b.until("Space opens popover", `document.querySelector('.filter-popover').matches(':popover-open')`)
	b.click(`.channel-filter summary`)
	b.click(`.channel-filter [data-preset=favorites]`)
	b.filter("no-thread-matches")
	b.until("all filters preserve attention and badge counts groups", `!!document.querySelector('[data-section=attention] .row[data-thread="3"]') && !document.querySelector('.threads .row[data-thread]') && document.querySelector('.filter-badge').textContent === '3'`)
	b.click(`.filter-heading > button`)
	b.until("Clear all restores defaults together", `document.querySelector('.tree-top .filter').value === '' && document.querySelector('.show').dataset.show === 'active' && document.querySelector('[data-preset=all]').getAttribute('aria-pressed') === 'true' && !document.querySelector('.counts button[aria-pressed=true]') && document.querySelector('.filter-badge').textContent === '1'`)
	b.click(`.filter-popover [popovertargetaction=hide]`)
	b.click(`.counts [data-count=running] button`)
	b.until("footer narrows to running and retains attention", `document.querySelector('.counts [data-count=running] button').getAttribute('aria-pressed') === 'true' && !document.querySelector('[data-archived]') && !document.querySelector('.threads .row[data-thread="3"]') && !!document.querySelector('[data-section=attention] .row[data-thread="3"]')`)
	channelScreenshot(t, b, "filtered-"+name)
	// A state filter narrows the chat layout as the text filter does: no
	// chat-only thread and no channel without a thread in the state (#1861).
	b.until("state filter hides chat-only threads and empty channels", `!!document.querySelector('[data-tree-item="scope:build"]') && !document.querySelector('.threads .chat-link') && !document.querySelector('[data-tree-item="chan:fixture/lobby"]') && !document.querySelector('[data-tree-item="scope:design"]') && !document.querySelector('[data-section="threads"] .none')`)
	b.openSidebarFilters()
	b.click(`.channel-filter summary`)
	b.click(`[data-channel-option="scope:build"] input`)
	b.until("a state filter that finds nothing says so", `!document.querySelector('[data-tree-item^="scope:"], [data-tree-item^="chan:"]') && !!document.querySelector('[data-section="threads"] .none')`)
	b.click(`[data-channel-option="scope:build"] input`)
	b.until("channel shown again", `!!document.querySelector('[data-tree-item="scope:build"]') && !document.querySelector('[data-section="threads"] .none')`)
	b.click(`.filter-popover [popovertargetaction=hide]`)
	b.click(`.counts [data-count=running] button`)
	b.until("clicking footer twice clears selection", `!document.querySelector('.counts button[aria-pressed=true]') && !!document.querySelector('.threads .row[data-thread="3"]')`)
	// A pressed footer count toggles off its own state even when other states
	// are selected too, and keeps the others.
	b.openSidebarFilters()
	b.click(`[data-filter-state=running]`)
	b.click(`[data-filter-state=asleep]`)
	b.click(`.filter-popover [popovertargetaction=hide]`)
	b.until("footer shows both selected states pressed", `document.querySelector('.counts [data-count=running] button').getAttribute('aria-pressed') === 'true' && document.querySelector('.counts [data-count=asleep] button').getAttribute('aria-pressed') === 'true'`)
	b.click(`.counts [data-count=running] button`)
	b.until("pressed footer count with several states removes only that state", `document.querySelector('.counts [data-count=running] button').getAttribute('aria-pressed') === 'false' && document.querySelector('.counts [data-count=asleep] button').getAttribute('aria-pressed') === 'true' && document.querySelector('[data-filter-state=running]').getAttribute('aria-pressed') === 'false' && document.querySelector('[data-filter-state=asleep]').getAttribute('aria-pressed') === 'true'`)
	b.click(`.counts [data-count=asleep] button`)
	b.until("last pressed footer count clears selection", `!document.querySelector('.counts button[aria-pressed=true]')`)
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 390, "height": 844, "deviceScaleFactor": 1, "mobile": false})
	b.until("narrow list and equivalent filters", `!!document.querySelector('.channel-narrow-list .filter-trigger')`)
	b.openSidebarFilters()
	b.click(`[data-filter-state=asleep]`)
	b.click(`.filter-popover [data-choice=all]`)
	b.click(`.channel-filter summary`)
	b.click(`.channel-filter [data-preset=favorites]`)
	b.until("narrow filters act immediately but keep attention", `!document.querySelector('[data-section=running] .row') && !!document.querySelector('[data-section=attention] .row[data-thread="3"]')`)
	var fits bool
	b.eval(`document.documentElement.scrollWidth <= innerWidth && (() => { const r=document.querySelector('.filter-popover').getBoundingClientRect(); return r.left >= 0 && r.right <= innerWidth && r.bottom <= innerHeight; })()`, &fits)
	if !fits {
		t.Fatal("filter popover overflows the narrow viewport")
	}
	channelScreenshot(t, b, "narrow-"+name)
	b.click(`.filter-heading > button`)
	b.click(`.filter-popover [popovertargetaction=hide]`)
	b.until("narrow clear restores running and attention", `!!document.querySelector('[data-section=running] .row[data-thread="1"]') && !!document.querySelector('[data-section=attention] .row[data-thread="3"]')`)
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1280, "height": 800, "deviceScaleFactor": 1, "mobile": false})
	b.until("wide return preserves clear state", fmt.Sprintf(`document.documentElement.lang === %q && !document.querySelector('.counts button[aria-pressed=true]') && !!document.querySelector('.tree .filter-trigger')`, lang))
}
