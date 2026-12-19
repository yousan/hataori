package main

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yousan/hataori/internal/agent/fake"
	"github.com/yousan/hataori/internal/control"
	"github.com/yousan/hataori/internal/wire"
)

// writeErrorFrame is what the server sends on an attachment when the
// session's terminal could not take a batch of keys (internal/dashboard,
// attach.go). It does not come from the daemon in these tests: the
// terminal took the keys, so the page is given it on its real attachment's
// message handler instead. So is the web test's idle end; the loopback
// test's end is the daemon's.
const writeErrorFrame = `{"error":"the keys could not be written to the terminal","failed":"keys"}`

// resizeErrorFrame is what the server sends when the session's terminal
// could not be resized (attach.go): no key was lost.
const resizeErrorFrame = `{"error":"the terminal could not be resized","failed":"resize"}`

// keepAttachSockets makes the page keep each attachment's WebSocket in
// window.__attach, so that a test can give the page a frame on it, and the
// frames the server sent on them in window.__attachIn.
func keepAttachSockets(b *browser) {
	b.t.Helper()
	b.call("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": `window.__attach = [];
		window.__attachIn = [];
		window.WebSocket = class extends WebSocket {
			constructor(url, ...rest) {
				super(url, ...rest);
				if (new URL(url).pathname === '/api/attach') {
					window.__attach.push(this);
					this.addEventListener('message', (m) => window.__attachIn.push(String(m.data)));
				}
			}
		};`})
}

// checkResizeFailure has the page's attachment, which is on, answered with
// resize errors: the server's own, for a size out of bounds, and the one
// for a terminal that could not be resized. Neither shows the notice of
// keys the terminal could not take, and the attachment goes on (#2913).
func checkResizeFailure(t *testing.T, b *browser) {
	t.Helper()
	var sent bool
	b.eval(`(() => {
		const ws = window.__attach.at(-1);
		if (!ws || ws.readyState !== WebSocket.OPEN) return false;
		ws.send(JSON.stringify({resize: {cols: 501, rows: 24}}));
		return true;
	})()`, &sent)
	if !sent {
		t.Fatal("no open attachment to resize out of bounds")
	}
	b.until("the server's resize error", `window.__attachIn.some((f) => {
		try { const m = JSON.parse(f); return m.failed === 'resize' && typeof m.error === 'string'; } catch { return false; }
	})`)
	giveAttachFrame(b, resizeErrorFrame)
	time.Sleep(500 * time.Millisecond)
	if n := countOf(b, ".pane.active .terminal-write-notice"); n != 0 {
		t.Fatalf("%d write notices after resize errors; want none", n)
	}
	b.until("still attached after the resize errors", `!!document.querySelector('[data-status-attached]')`)
}

// giveAttachFrame gives the page's last attachment frame as if the server
// had sent it, on the handler the page set.
func giveAttachFrame(b *browser, frame string) {
	b.t.Helper()
	var ok bool
	b.eval(fmt.Sprintf(`(() => {
		const ws = window.__attach.at(-1);
		if (!ws || ws.readyState !== WebSocket.OPEN || typeof ws.onmessage !== 'function') return false;
		ws.onmessage(new MessageEvent('message', {data: %s}));
		return true;
	})()`, js(frame)), &ok)
	if !ok {
		b.t.Fatalf("no open attachment to give %s", frame)
	}
}

// writeNoticeShown is true when the active pane shows the notice of keys the
// terminal could not take: visible, with the catalog's warning and the
// server's words, and no other notice.
const writeNoticeShown = `(() => {
	const n = [...document.querySelectorAll('.pane.active .terminal-write-notice')];
	if (n.length !== 1 || n[0].getAttribute('role') !== 'alert') return false;
	const r = n[0].getBoundingClientRect();
	return r.width > 0 && r.height > 0 && r.top >= 0 && r.bottom <= innerHeight && getComputedStyle(n[0]).visibility === 'visible' &&
		n[0].querySelector('p')?.textContent === 'The affected keys may not have reached the terminal.' &&
		n[0].querySelector('pre')?.textContent === 'the keys could not be written to the terminal';
})()`

// checkWriteFailure gives the page the write error on its attachment, which
// is on and has sent keys from event from on, after resize errors that
// show nothing, and checks that the pane shows it, that nothing is sent
// again, that a second failure with the same words shows again after a
// dismissal, and that it stays through the attachment's end, which end
// brings about, until it is dismissed.
func checkWriteFailure(t *testing.T, b *browser, from int, sent string, end func()) {
	t.Helper()
	if n := countOf(b, ".pane.active .terminal-write-notice"); n != 0 {
		t.Fatalf("%d write notices before any write error", n)
	}
	checkResizeFailure(t, b)
	giveAttachFrame(b, writeErrorFrame)
	b.until("the write notice", writeNoticeShown)
	// The notice only shows: no key is sent again, now or a little later.
	time.Sleep(time.Second)
	if keys, other := b.keysSent(from); keys != sent || len(other) != 0 {
		t.Fatalf("after the write error the page sent the keys %q and the frames %q; want only %q, once", keys, other, sent)
	}
	// Dismissed, then another batch fails on the same attachment.
	b.press(".pane.active .terminal-write-notice button")
	b.until("the write notice dismissed", `!document.querySelector('.pane.active .terminal-write-notice')`)
	b.until("still attached", `!!document.querySelector('[data-status-attached]')`)
	giveAttachFrame(b, writeErrorFrame)
	b.until("the second write notice", writeNoticeShown)
	end()
	b.until("the attachment ended in the page", `!document.querySelector('[data-tab-attached]') && !document.querySelector('[data-status-attached]')`)
	time.Sleep(500 * time.Millisecond)
	b.until("the write notice after the end", writeNoticeShown)
	if keys, other := b.keysSent(from); keys != sent || len(other) != 0 {
		t.Fatalf("after the end the page sent the keys %q and the frames %q; want only %q, once", keys, other, sent)
	}
	b.press(".pane.active .terminal-write-notice button")
	b.until("the write notice dismissed", `!document.querySelector('.pane.active .terminal-write-notice')`)
	if keys, other := b.keysSent(from); keys != sent || len(other) != 0 {
		t.Fatalf("after the dismissal the page sent the keys %q and the frames %q; want only %q, once", keys, other, sent)
	}
}

// #1258 on the loopback listener: keys the session's terminal could not
// take are shown in the thread's pane, the notice stays after the
// attachment ends, and nothing is sent again.
func TestDashboardTerminalWriteErrorIsVisible(t *testing.T) {
	t.Parallel()
	r := attachRoot(t, "1h", "1h")
	logged := startDaemonLog(t, r.root)
	r.connected(t)
	th := r.order(t, 0, "!go repo:"+bareRepo(t)+" screen ready-for-keys")
	r.posted(t, th, "done")
	x := threadOf(t, r.root)
	eventually(t, "the session's terminal", 15*time.Second, func() bool { x = threadOf(t, r.root); return x.Terminal != "" })

	b := newBrowser(t)
	b.call("Page.enable", map[string]any{})
	b.call("Network.enable", map[string]any{})
	keepAttachSockets(b)
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1400, "height": 900, "deviceScaleFactor": 1, "mobile": false})
	b.call("Page.navigate", map[string]any{"url": signinLink(t, r.root)})
	from := len(b.events)
	openThreadTerminal(t, b, x.ID, "ready-for-keys")
	b.until("the terminal taking keys", `document.querySelector('.pane.active .terminal-view')?.dataset.typing === 'on'`)
	focusTerminal(b)
	b.call("Input.insertText", map[string]any{"text": "k"})
	b.until("attached", fmt.Sprintf(`!!document.querySelector('[data-status-attached="%d"]') && window.__attach.length === 1`, x.ID))
	eventually(t, "the key sent", 10*time.Second, func() bool { keys, _ := b.keysSent(from); return keys == "k" })
	checkWriteFailure(t, b, from, "k", func() {
		b.eval(`document.querySelector('.filter').focus(), true`, nil)
		eventually(t, "the end when the terminal lost focus", 10*time.Second, func() bool {
			return strings.Contains(logged(), `msg="dashboard: terminal detached"`)
		})
	})

	// Keys typed, and the terminal left before the server answered them:
	// their write error, after the page's end, is shown all the same.
	from = len(b.events)
	focusTerminal(b)
	b.call("Input.insertText", map[string]any{"text": "l"})
	b.until("attached again", fmt.Sprintf(`!!document.querySelector('[data-status-attached="%d"]') && window.__attach.length === 2`, x.ID))
	eventually(t, "the key sent again", 10*time.Second, func() bool { keys, _ := b.keysSent(from); return keys == "l" })
	var late bool
	b.eval(fmt.Sprintf(`(() => {
		const ws = window.__attach.at(-1);
		document.querySelector('.filter').focus();
		if (ws.readyState !== WebSocket.OPEN) return false;
		ws.onmessage(new MessageEvent('message', {data: %s}));
		return true;
	})()`, js(writeErrorFrame)), &late)
	if !late {
		t.Fatal("the attachment closed before the late write error could be given")
	}
	b.until("the attachment ended in the page", `!document.querySelector('[data-tab-attached]') && !document.querySelector('[data-status-attached]')`)
	b.until("the late write notice", writeNoticeShown)
	time.Sleep(500 * time.Millisecond)
	if keys, other := b.keysSent(from); keys != "l" || len(other) != 0 {
		t.Fatalf("after the late write error the page sent the keys %q and the frames %q; want only %q, once", keys, other, "l")
	}
}

// #1258 on the web listener: the same, with the attachment ended by the
// server after the idle period, while the switch's note says it ended.
func TestDashboardTerminalWriteErrorIsVisibleOnTheWeb(t *testing.T) {
	t.Parallel()
	d := newPasskeyDash(t)
	setConfig(t, d.root, func(cfg map[string]any) {
		ad := cfg["adapters"].(map[string]any)[fake.Name].(map[string]any)
		ad["terminal"], ad["hataori"] = true, os.Args[0] // its hooks run as this binary
	})
	startDaemonLog(t, d.root)
	c, err := wire.Dial(d.root)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	startThread(t, d.root, "t1", "screen ready-for-keys")
	var x control.ThreadInfo
	eventually(t, "the thread", 20*time.Second, func() bool {
		ts, _ := c.Threads(t.Context(), control.Filter{})
		if len(ts) == 1 {
			x = ts[0]
		}
		return len(ts) == 1 && x.State == control.Idle
	})
	b := newBrowser(t, "--host-resolver-rules=MAP "+webName+" 127.0.0.1",
		"--ignore-certificate-errors-spki-list="+base64.StdEncoding.EncodeToString(d.spki))
	b.call("Page.enable", map[string]any{})
	b.call("Network.enable", map[string]any{})
	b.call("WebAuthn.enable", map[string]any{})
	b.call("WebAuthn.addVirtualAuthenticator", map[string]any{"options": map[string]any{
		"protocol": "ctap2", "transport": "internal", "hasResidentKey": true, "hasUserVerification": true,
		"isUserVerified": true, "automaticPresenceSimulation": true}})
	keepAttachSockets(b)
	b.call("Emulation.setDeviceMetricsOverride", map[string]any{"width": 1400, "height": 900, "deviceScaleFactor": 1, "mobile": false})
	b.call("Page.navigate", map[string]any{"url": signinLink(t, d.root, "--web")})
	b.until("the offer to add a passkey", `!!document.querySelector('[data-passkey=offer] [data-passkey=register]')`)
	b.press("[data-passkey=register]")
	b.until("the passkey added", `document.querySelector('[data-passkey=offer]')?.textContent.includes('Passkey added')`)
	from := len(b.events)
	openThreadTerminal(t, b, x.ID, "ready-for-keys")
	b.press(".pane.active .attach [role=switch]")
	b.until("attached after the check", `document.querySelector('.pane.active .attach')?.dataset.attach === 'on' && window.__attach.length === 1`)
	focusTerminal(b)
	b.call("Input.insertText", map[string]any{"text": "k"})
	eventually(t, "the key sent", 10*time.Second, func() bool { keys, _ := b.keysSent(from); return keys == "k" })
	checkWriteFailure(t, b, from, "k", func() {
		giveAttachFrame(b, `{"ended":"idle"}`)
		b.until("the idle end on the switch", `document.querySelector('.pane.active .attach')?.dataset.attach === 'ended' && document.querySelector('.pane.active [data-attach-end]')?.dataset.attachEnd === 'idle'`)
	})
}
