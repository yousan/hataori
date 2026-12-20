package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	fakesurface "github.com/yousan/hataori/internal/surface/fake"
	"github.com/yousan/hataori/internal/wire"
)

// Hold only Stop's running-turn reads, leaving the pane's state updates live.
// The responses and Stop requests are real, from this test's daemon; no event
// payloads are synthesized. Bound the retained evidence and release on cleanup.
const stopTurnReadsScript = `{
	const real = window.fetch;
	const kept = [];
	let hold = false;
	window.stopTurnEvidence = { reads: [], requests: [] };
	window.holdStopTurnReads = () => { hold = true; };
	window.releaseStopTurnReads = () => { hold = false; for (const go of kept.splice(0)) go(); };
	window.fetch = async (...args) => {
		const url = new URL(args[0], location.href);
		const r = await real(...args);
		if (url.pathname === '/api/stop') {
			window.stopTurnEvidence.requests.push({ body: JSON.parse(args[1].body), status: r.status });
		}
		if (hold && url.pathname === '/api/thread' && url.searchParams.get('events') === '40') {
			if (kept.length >= 32) throw new Error('too many held Stop reads');
			// Join the held reads before reading the body: a release that comes
			// while the body is read must still let this read go.
			const held = new Promise(go => kept.push(go));
			const d = await r.clone().json();
			window.stopTurnEvidence.reads.push({ state: d.state, turns: (d.events ?? []).filter(e => e.kind === 'turn_started' || e.kind === 'turn_ended').map(e => ({ kind: e.kind, turn: e.data.turn })) });
			await held;
		}
		return r;
	};
}`

func TestDashboardStopWaitsForCurrentTurn(t *testing.T) {
	t.Parallel()
	r := boxRoot(t)
	startDaemon(t, r.root)
	r.connected(t)
	th := r.order(t, 0, "!go repo:"+bareRepo(t)+" tool wait 60s\nreply first")
	x := threadOf(t, r.root)
	c, err := wire.Dial(r.root)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	b := newBrowser(t)
	b.call("Page.enable", map[string]any{})
	b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": stopTurnReadsScript})
	b.call("Page.navigate", map[string]any{"url": signinLink(t, r.root)})
	openThread(t, b, x.ID)
	b.until("the first turn's Stop button", `!!document.querySelector('.pane.active [data-stop-button]')`)
	b.click(".pane.active [data-stop-button]")
	var first int64
	b.eval(`+document.querySelector('.pane.active [data-stop-confirm]').dataset.stopConfirm`, &first)
	if started := lastStarted(t, c, x.ID); first != started {
		t.Fatalf("first confirmation=%d, current=%d", first, started)
	}
	b.click(".pane.active [data-stop-no]")
	b.eval(`window.holdStopTurnReads()`, nil)
	defer b.eval(`window.releaseStopTurnReads()`, nil)
	if err := c.Stop(t.Context(), x.ID, first); err != nil {
		t.Fatal(err)
	}
	b.until("idle with no Stop button", `document.querySelector('.pane.active [data-pane-state]')?.dataset.paneState === 'idle' && !document.querySelector('.pane.active [data-stop-button]')`)
	r.driver.Inject(th, fakesurface.Webhook(e2eHook), "tool wait 60s\nreply second")
	var current int64
	eventually(t, "a distinct current turn", 15*time.Second, func() bool {
		d, err := c.Thread(t.Context(), x.ID, 0, 0)
		current = lastStarted(t, c, x.ID)
		return err == nil && d.State == control.Running && current != first
	})
	b.until("running state while its turn read is held", fmt.Sprintf(`document.querySelector('.pane.active [data-pane-state]')?.dataset.paneState === 'running' && window.stopTurnEvidence.reads.some(r => r.state === 'running' && r.turns.some(e => e.kind === 'turn_started' && e.turn === %d))`, current))
	// If a stale button is offered, record the confirmation and actual HTTP
	// request/refusal before failing. The replacement turn must remain running.
	if countOf(b, ".pane.active [data-stop-button]") != 0 {
		b.click(".pane.active [data-stop-button]")
		var named int64
		b.eval(`+document.querySelector('.pane.active [data-stop-confirm]').dataset.stopConfirm`, &named)
		b.click(".pane.active [data-stop-yes]")
		b.until("the stale Stop request's response", `window.stopTurnEvidence.requests.length === 1`)
		var evidence any
		b.eval(`window.stopTurnEvidence`, &evidence)
		d, err := c.Thread(t.Context(), x.ID, 0, 0)
		t.Fatalf("Stop offered before current-turn read: previous=%d confirmation=%d current=%d state=%s err=%v evidence=%v", first, named, current, d.State, err, evidence)
	}
	b.eval(`window.releaseStopTurnReads()`, nil)
	b.until("the current turn's Stop button", `!!document.querySelector('.pane.active [data-stop-button]')`)
	b.click(".pane.active [data-stop-button]")
	var named int64
	b.eval(`+document.querySelector('.pane.active [data-stop-confirm]').dataset.stopConfirm`, &named)
	if named != current {
		t.Fatalf("confirmation=%d, current=%d, previous=%d", named, current, first)
	}
	b.click(".pane.active [data-stop-yes]")
	b.until("the current Stop request", fmt.Sprintf(`window.stopTurnEvidence.requests.length === 1 && window.stopTurnEvidence.requests[0].body.thread === %d && window.stopTurnEvidence.requests[0].body.turn === %d && window.stopTurnEvidence.requests[0].status === 204`, x.ID, current))
	eventually(t, "the current turn interrupted", 15*time.Second, func() bool {
		evs, err := c.ThreadEvents(t.Context(), x.ID, 0, control.MaxEvents)
		ended := dataOf(evs, "turn_ended")
		return err == nil && len(ended) == 2 && ended[1]["turn"] == float64(current) && ended[1]["reason"] == "interrupted"
	})
	if s := stopsOf(t, c, x.ID); len(s) != 2 || s[1]["turn"] != float64(current) || s[1]["via"] != "dashboard" || s[1]["principal"] != "owner" {
		t.Fatalf("stop events %v, want socket stop then owner dashboard stop", s)
	}
}
