package main

import (
	"testing"
	"time"
)

// A temporary list failure must recover even while the real daemon's stream
// stays open and quiet. All agents and chat surfaces belong to the fixture.
func TestDashboardRefreshRecovers(t *testing.T) {
	root := newRoot(t)
	withDashboard(t, root, map[string]any{"listen": "127.0.0.1:0"})
	runDaemon(t, root)
	startThread(t, root, "t1", "reply initial")
	b := newBrowser(t)
	b.call("Page.navigate", map[string]any{"url": signinLink(t, root)})
	b.until("first thread", `!!document.querySelector('.tree [data-thread="1"]')`)
	b.eval(`window.__refreshBroken=true; window.__refreshReads=0; window.__refreshReconnects=0; window.__fetch=window.fetch; window.fetch=(url, init)=>{if(String(url).startsWith('/api/events')) window.__refreshReconnects++; if(String(url)==='/api/threads'){window.__refreshReads++; if(window.__refreshBroken) return Promise.resolve(new Response('temporary failure',{status:500}));}return window.__fetch(url,init);};true`, nil)
	startThread(t, root, "t2", "reply added")
	b.until("refresh failed", `window.__refreshReads > 0`)
	// Allow the final state events to settle before restoring the route.
	time.Sleep(2 * time.Second)
	b.until("last good list stays live", `!!document.querySelector('.tree [data-thread="1"]') && !document.querySelector('.tree [data-thread="2"]') && document.querySelector('[data-live="on"]')`)
	var pos string
	b.eval(`document.querySelector('[data-live]').dataset.pos`, &pos)
	b.eval(`window.__refreshBroken=false`, nil)
	b.timeout = 5 * time.Second
	b.until("recovered list without another event", `!!document.querySelector('.tree [data-thread="2"]')`)
	var after string
	b.eval(`document.querySelector('[data-live="on"]').dataset.pos`, &after)
	var reconnects int
	b.eval(`window.__refreshReconnects`, &reconnects)
	if reconnects != 0 {
		t.Fatalf("stream reconnected %d times during recovery", reconnects)
	}
	if after != pos {
		t.Fatalf("recovery required another event: position %s -> %s", pos, after)
	}
}
