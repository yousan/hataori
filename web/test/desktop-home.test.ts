import { test } from "node:test";
import assert from "node:assert/strict";
import { DesktopDraftWriter, openDesktopFolder, openDesktopThread, desktopText, applyDesktopExample, desktopExamples, desktopExamplesVisible, type DesktopDraft, type DesktopRequest } from "../src/desktop-home.ts";

const draft: DesktopDraft = { key: "a".repeat(32), text: "first", folder: "", repository: "" };

test("Japanese, emoji and escaped drafts stay within UTF-8 and JSON persistence limits", () => {
  for (const input of ["日".repeat(12000), "🌱".repeat(10000), "\u0001".repeat(32768), "<".repeat(12000), ">&\u2028\u2029".repeat(4000), "ordinary request"]) {
    const text = desktopText(input);
    assert.ok(new TextEncoder().encode(text).length <= 32768);
    assert.equal(text.includes("\ufffd"), false);
    assert.ok(new TextEncoder().encode(JSON.stringify({ action: "save", ...draft, text, repository: "\u0001".repeat(2048) })).length < 65536);
  }
  assert.equal(desktopText("日".repeat(12000)), "日".repeat(10922));
  assert.equal(desktopText("<".repeat(12000)), "<".repeat(8000));
  assert.equal(desktopText("ordinary request"), "ordinary request");
});

test("second accepted task notifies an already-mounted history consumer", t => {
  const before = new Map<string, PropertyDescriptor | undefined>();
  const selected: number[] = [];
  const history = { state: { unrelated: true, hataoriThread: 0, hataoriHost: "previous-host" }, replaceState(state: typeof history.state) { this.state = state; } };
  class HistoryEvent { type: string; state: typeof history.state; constructor(type: string, init: { state: typeof history.state }) { this.type = type; this.state = init.state; } }
  for (const [key, value] of Object.entries({ history, PopStateEvent: HistoryEvent, window: { dispatchEvent(event: HistoryEvent) { assert.equal(event.type, "popstate"); selected.push(event.state.hataoriThread); } } })) {
    before.set(key, Object.getOwnPropertyDescriptor(globalThis, key));
    Object.defineProperty(globalThis, key, { configurable: true, value });
  }
  t.after(() => { for (const [key, old] of before) { if (old) Object.defineProperty(globalThis, key, old); else Reflect.deleteProperty(globalThis, key); } });
  openDesktopThread(1); openDesktopThread(2);
  assert.deepEqual(selected, [1, 2]); assert.equal(history.state.unrelated, true);
  assert.equal("hataoriHost" in history.state, false);
  openDesktopThread(undefined); assert.equal(selected.length, 2);
  assert.throws(() => openDesktopThread(-1));
});

test("draft writer keeps latest edits, finishes before explicit execution and never replays failed input", async () => {
  const calls: DesktopRequest[] = [];
  let release!: () => void;
  const gate = new Promise<void>(resolve => { release = resolve; });
  const writer = new DesktopDraftWriter(async request => { calls.push(request); if (calls.length === 1) await gate; return {}; });
  const first = writer.save(draft);
  const second = writer.save({ ...draft, text: "second" });
  writer.save({ ...draft, text: "latest", folder: "b".repeat(32) });
  assert.equal(first, second); assert.equal(calls.length, 1);
  release(); await first;
  assert.deepEqual(calls.map(r => r.action === "save" && r.text), ["first", "latest"]);
  assert.equal(calls.some(r => r.action === "start"), false);
  let attempts = 0;
  const failed = new DesktopDraftWriter(async () => { attempts++; throw new Error("scratch refusal"); });
  await assert.rejects(failed.save(draft));
  await new Promise(resolve => setImmediate(resolve));
  assert.equal(attempts, 1);
});

test("StrictMode initial reads share one IPC and browser pages have no desktop capability", async t => {
  let calls = 0;
  const previous = new Map<string, PropertyDescriptor | undefined>();
  for (const [name, value] of Object.entries({ location: { origin: "hataori-desktop://instance" }, window: { hataoriNative: { desktop: async () => { calls++; return { draft }; } } } })) {
    previous.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
    Object.defineProperty(globalThis, name, { configurable: true, value });
  }
  t.after(() => { for (const [name, old] of previous) { if (old) Object.defineProperty(globalThis, name, old); else Reflect.deleteProperty(globalThis, name); } });
  const home = await import("../src/desktop-home.ts?initial-read");
  const a = home.loadDesktopDraft(), b = home.loadDesktopDraft();
  assert.equal(a, b); await Promise.all([a, b]); assert.equal(calls, 1);
  Object.defineProperty(globalThis, "location", { configurable: true, value: { origin: "https://example.test" } });
  await assert.rejects(home.desktopRequest({ action: "load" })); assert.equal(calls, 1);
});

test("opening a folder sends only the task number and refuses anything but an opened reply", async t => {
  const sent: unknown[] = [];
  let reply: unknown = { opened: true };
  const before = new Map<string, PropertyDescriptor | undefined>();
  const location = { origin: "hataori-desktop://instance" };
  for (const [key, value] of Object.entries({ location, window: { hataoriNative: { desktop: async (request: unknown) => { sent.push(request); if (reply instanceof Error) throw reply; return reply; } } } })) {
    before.set(key, Object.getOwnPropertyDescriptor(globalThis, key));
    Object.defineProperty(globalThis, key, { configurable: true, value });
  }
  t.after(() => { for (const [key, old] of before) { if (old) Object.defineProperty(globalThis, key, old); else Reflect.deleteProperty(globalThis, key); } });
  Object.defineProperty(globalThis, "window", { configurable: true, value: { location, hataoriNative: { desktop: async (request: unknown) => { sent.push(request); if (reply instanceof Error) throw reply; return reply; } } } });
  await openDesktopFolder(7);
  assert.deepEqual(sent, [{ action: "open-folder", thread: 7 }]); // no path, URL or command
  for (const bad of [0, -1, 1.5, Number.NaN]) await assert.rejects(openDesktopFolder(bad)); // refused before the bridge
  assert.equal(sent.length, 1);
  reply = {}; await assert.rejects(openDesktopFolder(7)); // not opened is not success
  reply = { opened: false }; await assert.rejects(openDesktopFolder(7));
  reply = new Error("Refused"); await assert.rejects(openDesktopFolder(7)); // a refusal by the app is visible to the caller
});

test("an example fills only an empty editable draft and never replaces a retained one", () => {
  const empty: DesktopDraft = { key: "b".repeat(32), text: "", folder: "", repository: "" };
  const filled = applyDesktopExample(empty, "Help me plan a trip.");
  assert.equal(filled.text, "Help me plan a trip.");
  // Only the text changes: the key, the chosen-folder receipt and the repository stay as they were.
  assert.deepEqual({ ...filled, text: "" }, empty);
  const withFolder = { ...empty, folder: "c".repeat(32) };
  assert.equal(applyDesktopExample(withFolder, "x").folder, withFolder.folder);
  // Whitespace alone is still an empty request.
  assert.equal(applyDesktopExample({ ...empty, text: " \n\t " }, "Explain this.").text, "Explain this.");
  // A retained or half-typed draft, and one already sent as a thread, come back as the same object.
  for (const kept of [{ ...empty, text: "my retained request" }, { ...empty, text: "x" }, { ...empty, thread: 2 }, { ...empty, text: "sent", thread: 2 }]) {
    assert.equal(applyDesktopExample(kept, "Explain this."), kept);
    assert.equal(desktopExamplesVisible(kept), false);
  }
  assert.equal(desktopExamplesVisible(null), false);
  assert.equal(desktopExamplesVisible(empty), true);
  // An example longer than the persistence limit is cut like any typed text.
  assert.ok(new TextEncoder().encode(applyDesktopExample(empty, "日".repeat(20000)).text).length <= 32768);
  assert.equal(desktopExamples.length, 4);
});
