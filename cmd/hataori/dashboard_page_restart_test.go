package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/wire"
)

// One open page follows a thread across a daemon restart: the page is not
// reloaded or navigated; its stream goes off when the daemon stops and on
// again after it restarts on the same address; and the conversation it
// shows is then the server's, entry for entry, with a message from before
// the outage, one written while the page had not caught up yet, and one
// after the reconnect, each once and in order.
//
// The record of this check is
// docs/evidence/dashboard-readonly-acceptance/page-restart.md.
func TestDashboardPageCatchesUpAfterDaemonRestart(t *testing.T) {
	t.Parallel()
	root := newRoot(t) // the fake agent on pipes: the tab is the conversation
	withDashboard(t, root, map[string]any{"listen": heldPort(t)})
	stop := runDaemon(t, root)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dial := func() *wire.Client {
		t.Helper()
		c, err := wire.Dial(root)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	const before, during, after = "marker-before-outage", "marker-during-catch-up", "marker-after-reconnect"
	// replied waits until the thread's log has text and a turn's end after
	// it, and the thread is idle.
	replied := func(c *wire.Client, id control.ThreadID, text string) {
		t.Helper()
		eventually(t, "the reply "+text, 30*time.Second, func() bool {
			d, err := c.Thread(ctx, id, 0, 0)
			if err != nil || d.State != control.Idle {
				return false
			}
			seen := false
			for _, e := range allEvents(t, c, id) {
				if e.Kind == "text" && textOf(e) == text {
					seen = true
				} else if seen && e.Kind == "turn_ended" {
					return true
				}
			}
			return false
		})
	}

	// Before the outage: one turn, shown live.
	c := dial()
	id, err := c.Start(ctx, control.StartRequest{Key: "k1", Scope: "s", Thread: "t1", Repo: bareRepo(t), Input: control.Input{Text: "reply " + before}})
	if err != nil {
		t.Fatal(err)
	}
	replied(c, id, before)
	b := newBrowser(t)
	b.call("Page.enable", map[string]any{})
	b.call("Network.enable", map[string]any{})
	link, err := c.SignInLink(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	b.call("Page.navigate", map[string]any{"url": link})
	b.until("the thread in the tree", fmt.Sprintf(`!!document.querySelector('[data-section=threads] .row[data-thread="%d"]')`, id))
	b.click(fmt.Sprintf(`[data-section=threads] .row[data-thread="%d"]`, id))
	conv := fmt.Sprintf(`.pane[data-pane="0"] [data-conversation="%d"]`, id)
	b.until("the live mark on", `document.querySelector('.live')?.dataset.live === 'on'`)
	shownBefore := b.untilConversation("the conversation before the outage", conv, c, id)
	t.Logf("before the outage: live %s, shown %q, texts %q", b.liveMark(), shownBefore, b.shownTexts(conv))
	// A reload or a navigation would lose this, and add a document to the
	// page's frame.
	b.eval(`window.__samePage = true`, nil)
	c.Close()

	// The daemon stops: the page's stream goes off, and the page keeps what
	// it shows.
	stop()
	b.until("the live mark off", `document.querySelector('.live').dataset.live === 'off'`)
	if got := b.shownConversation(conv); !slices.Equal(got, shownBefore) {
		t.Fatalf("while the daemon is stopped the page shows\n%q\nit showed\n%q", got, shownBefore)
	}
	t.Logf("daemon stopped: live %s, shown %q", b.liveMark(), b.shownConversation(conv))

	// The page is held off the network while the daemon restarts and a turn
	// runs, so that turn is written before the page catches up, whenever
	// its stream would retry.
	b.call("Network.emulateNetworkConditions", map[string]any{"offline": true, "latency": 0, "downloadThroughput": -1, "uploadThroughput": -1})
	runDaemon(t, root)
	c = dial()
	defer c.Close()
	if err := c.Send(ctx, id, "k2", control.Input{Text: "reply " + during}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	replied(c, id, during)
	var live string
	b.eval(`document.querySelector('.live').dataset.live`, &live)
	if got := b.shownConversation(conv); live != "off" || !slices.Equal(got, shownBefore) {
		t.Fatalf("before the page caught up: live %q, shown\n%q\nwant off and\n%q", live, got, shownBefore)
	}
	t.Logf("daemon restarted, turn written, page not caught up: live %s, shown %q, server %q",
		b.liveMark(), b.shownConversation(conv), conversationOf(allEvents(t, c, id)))

	// The page reconnects by itself and catches up.
	b.call("Network.emulateNetworkConditions", map[string]any{"offline": false, "latency": 0, "downloadThroughput": -1, "uploadThroughput": -1})
	b.until("the live mark on again", `document.querySelector('.live').dataset.live === 'on'`)
	shownCaught := b.untilConversation("the conversation after the reconnect", conv, c, id)
	t.Logf("caught up: live %s, shown %q, texts %q", b.liveMark(), shownCaught, b.shownTexts(conv))

	// After the reconnect: a turn shown live.
	if err := c.Send(ctx, id, "k3", control.Input{Text: "reply " + after}, control.Refuse); err != nil {
		t.Fatal(err)
	}
	replied(c, id, after)
	shown := b.untilConversation("the conversation after a turn after the reconnect", conv, c, id)
	texts := b.shownTexts(conv)
	t.Logf("after the reconnect: live %s, shown %q, texts %q", b.liveMark(), shown, texts)

	// Each entry once, in the log's order; each marker once, in order.
	for i := 1; i < len(shown); i++ {
		if entryPos(shown[i]) <= entryPos(shown[i-1]) {
			t.Fatalf("entries out of order or repeated: %q", shown)
		}
	}
	var markers []string
	for _, s := range texts {
		if s == before || s == during || s == after {
			markers = append(markers, s)
		}
	}
	if !slices.Equal(markers, []string{before, during, after}) {
		t.Fatalf("the agent's texts shown: %q", texts)
	}
	var same bool
	b.eval(`window.__samePage === true`, &same)
	if !same {
		t.Fatal("the page was reloaded or navigated")
	}
}

// textOf is the text of a text event.
func textOf(e control.Event) string {
	var d struct{ Text string }
	json.Unmarshal(e.Data, &d)
	return d.Text
}

// entryPos is the position of an entry given as "kind:pos".
func entryPos(entry string) uint64 {
	n, _ := strconv.ParseUint(entry[strings.LastIndex(entry, ":")+1:], 10, 64)
	return n
}

// liveMark is the page's live mark as "on@pos" or "off@pos".
func (b *browser) liveMark() string {
	b.t.Helper()
	var s string
	b.eval(`(() => { const l = document.querySelector('.live'); return l.dataset.live + '@' + l.dataset.pos; })()`, &s)
	return s
}

// shownTexts are the agent's texts the conversation at selector shows, in
// order.
func (b *browser) shownTexts(selector string) []string {
	b.t.Helper()
	var out []string
	b.eval(fmt.Sprintf(`[...document.querySelectorAll('%s .conv-list li[data-kind=text] .conv-text')].map(e => e.textContent)`, selector), &out)
	return out
}
