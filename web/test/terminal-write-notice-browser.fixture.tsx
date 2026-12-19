import { useReducer } from "react";
import { createRoot } from "react-dom/client";
import { flushSync } from "react-dom";
import { Attachment, type AttachState } from "../src/attach";
import { lang, t } from "../src/catalog";
import { TerminalWriteNotice } from "../src/TerminalWriteNotice";
import {
  initialTerminalWriteNotice,
  terminalWriteNotice,
  type TerminalWriteIdentity,
  type TerminalWriteNoticeAction,
} from "../src/terminal-write-notice";

// Explicit normalized attachment snapshots, not invented service payloads.
const failure = '  write failed: 日本語\n<script>window.noticeInjected = true</script> & <img src=x onerror="window.noticeInjected = true">  ';
const first = { thread: 1, generation: 1 };
const fresh = { thread: 1, generation: 2 };
const other = { thread: 2, generation: 1 };
let dispatch: (action: TerminalWriteNoticeAction) => void;

function Fixture() {
  const [state, send] = useReducer(terminalWriteNotice, initialTerminalWriteNotice);
  dispatch = send;
  return <TerminalWriteNotice pending={state.pending} onDismiss={() => {
    if (state.identity) send({ type: "dismiss", identity: state.identity });
  }} />;
}

function check(ok: unknown, message: string): asserts ok {
  if (!ok) throw new Error(message);
}

const scenario = new URLSearchParams(location.search).get("scenario");

// FakeAttachSocket stands for the attachment's WebSocket in the frames
// scenario: the test gives the page the frames attach.go sends, and no
// connection is made.
class FakeAttachSocket {
  readyState = 1; // WebSocket.OPEN
  sent: string[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((m: MessageEvent) => void) | null = null;
  onclose: ((e: CloseEvent) => void) | null = null;
  onerror: (() => void) | null = null;
  send(frame: string) {
    this.sent.push(frame);
  }
  close() {}
  receive(frame: unknown) {
    this.onmessage?.(new MessageEvent("message", { data: JSON.stringify(frame) }));
  }
}
const sockets: FakeAttachSocket[] = [];

const requests: string[] = [];
function recordRequest(description: string) {
  requests.push(description);
  // Keep observing after the assertions finish: a delayed retry within the
  // browser's virtual-time budget must still fail the Node-side assertion.
  result.dataset.transportRequests = String(requests.length);
}
// Observe the browser transport boundary, including a send attempted before
// a socket opens. No real terminal or service is involved in this fixture.
window.fetch = async (...args: Parameters<typeof fetch>) => {
  // The frames scenario's check before an attachment needs nothing more.
  if (scenario === "frames" && String(args[0]) === "/api/act/check") return Response.json({});
  recordRequest(`fetch ${String(args[0])}`);
  return new Response(null, { status: 204 });
};
window.WebSocket = new Proxy(WebSocket, { construct(_, args: unknown[]) {
  if (scenario === "frames" && new URL(String(args[0])).pathname === "/api/attach") {
    const ws = new FakeAttachSocket();
    sockets.push(ws);
    return ws as unknown as WebSocket;
  }
  recordRequest("WebSocket connect");
  throw new Error("unexpected attachment transport");
} });
XMLHttpRequest.prototype.send = function () {
  recordRequest("XMLHttpRequest send");
  throw new Error("unexpected HTTP transport");
};
navigator.sendBeacon = () => { recordRequest("sendBeacon"); return false; };

function act(action: TerminalWriteNoticeAction) {
  flushSync(() => dispatch(action));
  check(requests.length === 0, `notice sent input/resend requests: ${requests}`);
}
const select = (identity: TerminalWriteIdentity) => act({ type: "select", identity });
function snapshot(identity = first, phase: AttachState["phase"] = "on", error?: string) {
  const attachment: AttachState = { thread: identity.thread, phase, idle: 60, error };
  act({ type: "snapshot", identity, attachment });
}

async function settle() {
  // Let queued effects, promises and timers reach the transport spies before
  // deciding that an interaction is silent. Chrome advances this virtual time.
  await new Promise(resolve => setTimeout(resolve, 50));
  check(requests.length === 0, `notice sent input/resend requests: ${requests}`);
}

async function notice(expected: string | null) {
  await settle();
  const alert = document.querySelector<HTMLElement>('[role="alert"]');
  if (expected === null) {
    check(alert === null, "notice must be absent");
    return;
  }
  check(alert, "notice must be mounted");
  check(alert.getBoundingClientRect().height > 0 && getComputedStyle(alert).visibility === "visible", "notice must be visible");
  check(alert.querySelector("pre")?.textContent === expected, "opaque failure must remain exact text");
  check(alert.querySelector("p")?.textContent === t("terminalWriteNotice.warning"), "warning must use the catalog");
  check(alert.querySelector("button")?.textContent === t("terminalWriteNotice.dismiss"), "dismiss must use the catalog");
  check(!alert.querySelector("script, img"), "opaque failure must not become markup");
  check(!("noticeInjected" in window), "opaque failure must not execute");
}

// The frames attach.go sends for a failed resize and for keys it could not
// write (internal/dashboard/attach.go and its tests).
const resizeBounds = { error: "a terminal of 501x24 is not given: it must be from 40x10 to 500x200", failed: "resize" };
const resizeFailed = { error: "the terminal could not be resized", failed: "resize" };
const keysFailed = { error: "the keys could not be written to the terminal", failed: "keys" };

// frames drives a real Attachment with the server's frames, its states
// going to the notice as App.tsx gives them: a resize that failed shows no
// notice of lost keys, while it is on and after the page stopped it, and
// keys that could not be written still do (#2913).
async function frames() {
  const a = new Attachment(first.thread, (s) => act({ type: "snapshot", identity: first, attachment: s }));
  select(first);
  a.begin();
  await settle();
  check(sockets.length === 1, `the attachment must open one socket, not ${sockets.length}`);
  const ws = sockets[0];
  ws.onopen?.();
  ws.receive({ attached: { idle: 60 } });
  ws.receive(resizeBounds);
  ws.receive(resizeFailed);
  await notice(null);
  ws.receive(keysFailed);
  await notice(keysFailed.error);
  const button = document.querySelector<HTMLButtonElement>("button")!;
  flushSync(() => button.click());
  await notice(null);
  a.stop();
  check(ws.sent.at(-1) === JSON.stringify({ end: true }), "the page must ask the server to end");
  // Answers to requests sent before the end.
  ws.receive(resizeFailed);
  await notice(null);
  ws.receive(keysFailed);
  await notice(keysFailed.error);
  check(!ws.sent.some((f) => "keys" in JSON.parse(f)), "the notice must send no keys");
}

async function run() {
  // A positive control proves the request spy works before zero-send checks.
  await fetch("/fixture-transport-probe", { method: "POST", body: "probe" });
  check(requests.length === 1, "transport instrumentation must observe a send");
  requests.length = 0;
  result.dataset.transportRequests = "0";
  const root = createRoot(document.getElementById("root")!);
  flushSync(() => root.render(<Fixture />));
  try {
    check(lang === new URLSearchParams(location.search).get("lang"), "requested catalog must be selected");
    await notice(null);
    if (scenario === "frames") {
      await frames();
      return;
    }
    select(first);
    snapshot(first, "on", failure);
    await notice(failure);
    if (scenario === "retention") {
      snapshot();
      await notice(failure);
      snapshot(first, "ended");
      await notice(failure);
    } else if (scenario === "dismissal") {
      snapshot();
      await notice(failure);
      snapshot(first, "ended");
      await notice(failure);
      // Click the mounted DOM button through React's real event delegation.
      const button = document.querySelector<HTMLButtonElement>("button")!;
      check(!button.disabled && button.type === "button", "dismiss must be an enabled button");
      flushSync(() => button.click());
      await notice(null);
      snapshot(first, "on", failure);
      await notice(null);
      snapshot(first, "ended");
      await notice(null);
      snapshot(first, "ended", failure);
      await notice(null);
      select(fresh);
      snapshot(fresh, "on", failure);
      await notice(failure);
    } else if (scenario === "identity") {
      select(fresh);
      await notice(null);
      snapshot(first, "on", "stale generation");
      await notice(null);
      snapshot(fresh, "on", "fresh failure");
      snapshot(first, "ended", "stale generation");
      act({ type: "dismiss", identity: first });
      await notice("fresh failure");
      select(other);
      await notice(null);
      snapshot(fresh, "on", "old thread");
      await notice(null);
      snapshot(other, "on", "selected thread failure");
      snapshot(first, "ended", "old thread and generation");
      act({ type: "dismiss", identity: fresh });
      await notice("selected thread failure");
    } else {
      throw new Error(`unknown scenario: ${scenario}`);
    }
  } finally {
    flushSync(() => root.unmount());
  }
  await settle();
}

const result = document.getElementById("result")!;
run().then(() => {
  result.dataset.status = "passed";
  result.textContent = "mounted assertions passed";
}, (error: unknown) => {
  result.dataset.status = "failed";
  result.textContent = String(error);
});
