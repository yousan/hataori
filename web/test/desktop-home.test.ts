import { test } from "node:test";
import assert from "node:assert/strict";
import { DesktopDraftWriter, type DesktopDraft, type DesktopRequest } from "../src/desktop-home.ts";

const draft: DesktopDraft = { key: "a".repeat(32), text: "first", folder: "", repository: "" };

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
