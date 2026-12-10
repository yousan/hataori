package main

import (
	"context"
	"fmt"
	"testing"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/wire"
)

// narrowNoneTexts is every empty-list message the narrow list holds,
// shown or not: a message hidden by a style is still in the page.
const narrowNoneTexts = `JSON.stringify([...document.querySelectorAll('.channel-narrow-list .none')].map(e => e.textContent))`

// On the narrow page, a filter that hides every thread says so, and only
// that: it does not also say there are no threads (#1957).
func TestDashboardNarrowFilterMatchesNothing(t *testing.T) {
	t.Parallel()
	root := newRoot(t) // the fake agent on pipes: no terminal
	withDashboard(t, root, map[string]any{"listen": "127.0.0.1:0"})
	c, ids, b := narrowRig(t, root, []string{"reply done"},
		func(c *wire.Client, ids []control.ThreadID) bool { return stateOf(c, ids[0]).State == control.Idle })
	n := int64(stateOf(c, ids[0]).ID)

	b.filter("matches-no-thread-at-all")
	b.until("the filter's message alone", fmt.Sprintf(`%s === %q && !document.querySelector('.narrow-list .row')`,
		narrowNoneTexts, js([]string{"No thread matches the filter."})))
	var shown bool
	b.eval(`document.querySelector('.channel-narrow-list .none').getClientRects().length > 0`, &shown)
	if !shown {
		t.Fatal("the filter's message is in the page but not shown")
	}

	b.filter("")
	b.until("the thread again with no message", fmt.Sprintf(`%s === '[]' && !!document.querySelector('.narrow-list .row[data-thread="%d"]')`, narrowNoneTexts, n))
}

// With no threads at all, the narrow page still says there are none.
func TestDashboardNarrowNoThreads(t *testing.T) {
	t.Parallel()
	root := newRoot(t)
	withDashboard(t, root, map[string]any{"listen": "127.0.0.1:0"})
	runDaemon(t, root)
	c, err := wire.Dial(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	b := newBrowser(t)
	b.call("Page.enable", map[string]any{})
	b.phone()
	link, err := c.SignInLink(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	b.call("Page.navigate", map[string]any{"url": link})
	b.until("the narrow list's message that there are no threads", fmt.Sprintf(`document.querySelector('.shell')?.dataset.layout === 'narrow' && %s === %q`,
		narrowNoneTexts, js([]string{"No threads."})))
	b.filter("matches-no-thread-at-all")
	b.until("still no threads, not a filter that matched nothing", fmt.Sprintf(`%s === %q`, narrowNoneTexts, js([]string{"No threads."})))
}
