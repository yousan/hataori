import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { build } from "vite";
import react from "@vitejs/plugin-react";
import { find, type FakeDocument, type FakeElement, installFakeDom, props } from "./helpers/fakeDom.ts";

// The real StopButton, rendered with react-dom/client into a fake document
// so that its effects run, against a fake server and event stream. The
// values are synthetic: they drive the button's reads and events in a
// chosen order, and parse no captured service output.

const A = 1;
const B = 2;
const notRunningReason = "that turn is no longer running: nothing was stopped";

type Ev = { thread: number; kind: string; data: { turn: number } };

function deferred<T>() {
  let resolve!: (v: T) => void;
  const promise = new Promise<T>((ok) => (resolve = ok));
  return { promise, resolve };
}

async function settle() {
  for (let i = 0; i < 20; i++) await new Promise((r) => setImmediate(r));
}

const running = (id: number) => ({ id, scope: "s", links: [], repo: "r", state: "running", started_by: "p" });
const detail = (id: number, events: { kind: string; turn: number }[]) =>
  Response.json({ ...running(id), requests: null, events: events.map((e, i) => ({ pos: i + 1, thread: id, time: "", kind: e.kind, data: { turn: e.turn } })) });
const refusedNotRunning = () => new Response(notRunningReason, { status: 409, headers: { "Hataori-Refused": "turn-not-running" } });
const refusedGoesOn = () => new Response("the agent's window did not take the interrupt: the turn goes on", { status: 409 });

// A fake server: each read of a thread waits for the test to answer it, in
// order; so does each stop, whose bodies are kept.
function fakeServer() {
  const reads = new Map<number, { resolve: (r: Response) => void }[]>();
  const stops: { body: unknown; answer: (r: Response) => void }[] = [];
  const fetch = async (input: string | URL, init?: RequestInit): Promise<Response> => {
    const u = new URL(String(input), "http://localhost");
    if (u.pathname === "/api/thread") {
      const d = deferred<Response>();
      const id = Number(u.searchParams.get("thread"));
      reads.set(id, [...(reads.get(id) ?? []), d]);
      return d.promise;
    }
    if (u.pathname === "/api/stop") {
      const d = deferred<Response>();
      stops.push({ body: JSON.parse(String(init?.body)), answer: d.resolve });
      return d.promise;
    }
    throw new Error("unexpected request " + u.pathname);
  };
  // answer answers the oldest read of thread id that waits.
  const answer = (id: number, r: Response) => {
    const q = reads.get(id) ?? [];
    const d = q.shift();
    if (!d) throw new Error(`no read of thread ${id} waits`);
    d.resolve(r);
  };
  const waiting = (id: number) => (reads.get(id) ?? []).length;
  return { fetch, answer, waiting, stops };
}

function fakeStream() {
  const subs = new Set<(e: Ev) => void>();
  return {
    subscribe: (f: (e: Ev) => void) => {
      subs.add(f);
      return () => void subs.delete(f);
    },
    emit: (thread: number, kind: string, turn: number) => {
      for (const f of [...subs]) f({ thread, kind, data: { turn } });
    },
  };
}

// What the button shows: the Stop button, the turn its confirmation is
// for, and the refusal.
function view(doc: FakeDocument) {
  const c = doc.body;
  const at = (a: string) => find(c, (e) => e.hasAttribute(a));
  return {
    stop: at("data-stop-button") !== null,
    confirm: at("data-stop-confirm")?.getAttribute("data-stop-confirm") ?? null,
    refused: at("data-stop-refused")?.textContent ?? null,
  };
}
const nothing = { stop: false, confirm: null, refused: null };

async function click(doc: FakeDocument, attr: string) {
  const e = find(doc.body, (e: FakeElement) => e.hasAttribute(attr));
  assert.ok(e, `no ${attr}`);
  (props(e).onClick as () => void)();
  await settle();
}

type Fixture = { mount: (c: unknown, s: unknown) => { show: (x: unknown) => void; unmount: () => void } };

async function withButton(t: { after: (f: () => unknown) => void }, f: (h: { doc: FakeDocument; server: ReturnType<typeof fakeServer>; stream: ReturnType<typeof fakeStream>; show: (id: number) => Promise<void> }) => Promise<void>) {
  const fixture = await loadFixture();
  const server = fakeServer();
  const oldFetch = globalThis.fetch;
  globalThis.fetch = server.fetch as typeof globalThis.fetch;
  t.after(() => (globalThis.fetch = oldFetch));
  const stream = fakeStream();
  const doc = globalThis.document as unknown as FakeDocument;
  const container = doc.body.appendChild(doc.createElement("div"));
  const m = fixture.mount(container, stream.subscribe);
  t.after(() => {
    m.unmount();
    doc.body.removeChild(container);
  });
  await f({ doc, server, stream, show: async (id) => (m.show(running(id)), await settle()) });
}

let loaded: Promise<Fixture> | null = null;
function loadFixture(): Promise<Fixture> {
  loaded ??= (async () => {
    const scratch = await mkdtemp(join(tmpdir(), "hataori-stop-button-"));
    const root = resolve(import.meta.dirname, "..");
    const result = await build({ root, configFile: false, plugins: [react()], logLevel: "silent",
      ssr: { noExternal: true }, build: { ssr: join(import.meta.dirname, "stopButton.fixture.tsx"), write: false, minify: false,
        rollupOptions: { output: { entryFileNames: "fixture.mjs", inlineDynamicImports: true } } } });
    assert.ok(!Array.isArray(result) && "output" in result);
    for (const file of result.output) await writeFile(join(scratch, file.fileName), file.type === "chunk" ? file.code : file.source, { flag: "wx" });
    const dom = installFakeDom(); // react-dom reads the document when it loads
    process.once("exit", dom.restore);
    const fixture = (await import(pathToFileURL(join(scratch, "fixture.mjs")).href)) as Fixture;
    await rm(scratch, { recursive: true, force: true });
    return fixture;
  })();
  return loaded;
}

// The narrow layout moves its one pane, and so its Stop button, from
// thread A to thread B. A's turn, confirmation and refusal are not B's:
// while B's first read waits, B offers nothing, whatever A's late events
// and reads say; then B's own turn is stopped and refused by its number,
// and the refusal goes at B's own later end, not at what A had seen.
test("the Stop button of one thread offers nothing of another", async (t) => {
  await withButton(t, async ({ doc, server, stream, show }) => {
    await show(A);
    server.answer(A, detail(A, [{ kind: "turn_started", turn: 9 }]));
    await settle();
    assert.deepEqual(view(doc), { stop: true, confirm: null, refused: null });
    await click(doc, "data-stop-button");
    assert.deepEqual(view(doc), { stop: false, confirm: "9", refused: null }); // A's confirmation is open

    stream.emit(A, "turn_ended", 9); // A's next read now waits too
    await settle();
    await show(B); // B's first read waits
    assert.equal(server.waiting(B), 1);
    assert.deepEqual(view(doc), nothing);
    server.answer(A, detail(A, [{ kind: "turn_started", turn: 10 }])); // A's late read
    stream.emit(A, "turn_started", 11); // A's late event
    await settle();
    assert.deepEqual(view(doc), nothing);

    server.answer(B, detail(B, [{ kind: "turn_started", turn: 2 }]));
    await settle();
    assert.deepEqual(view(doc), { stop: true, confirm: null, refused: null });
    await click(doc, "data-stop-button");
    assert.deepEqual(view(doc), { stop: false, confirm: "2", refused: null });
    await click(doc, "data-stop-yes");
    assert.deepEqual(server.stops.map((s) => s.body), [{ thread: B, turn: 2 }]);
  });
});

test("a refusal of one thread does not move with the pane, and another's turns do not keep it", async (t) => {
  await withButton(t, async ({ doc, server, stream, show }) => {
    await show(A);
    server.answer(A, detail(A, [{ kind: "turn_started", turn: 9 }]));
    await settle();
    await click(doc, "data-stop-button");
    await click(doc, "data-stop-yes");
    server.stops[0].answer(refusedNotRunning());
    await settle();
    stream.emit(A, "turn_ended", 9);
    await settle();
    assert.deepEqual(view(doc), { stop: false, confirm: null, refused: `Not stopped: ${notRunningReason}` }); // A's refusal, past A's turn 9

    await show(B);
    assert.deepEqual(view(doc), nothing); // B's read waits: no A turn and no A refusal
    server.answer(B, detail(B, [{ kind: "turn_started", turn: 2 }]));
    await settle();
    await click(doc, "data-stop-button");
    await click(doc, "data-stop-yes");
    assert.deepEqual(server.stops[1].body, { thread: B, turn: 2 });
    server.stops[1].answer(refusedNotRunning());
    await settle();
    const refused = { stop: true, confirm: null, refused: `Not stopped: ${notRunningReason}` }; // turn 2 is still the last read
    assert.deepEqual(view(doc), refused);

    // B's turn 2 had ended before the refusal: its late end keeps it.
    stream.emit(B, "turn_ended", 2);
    await settle();
    assert.equal(view(doc).refused, refused.refused);
    server.answer(B, detail(B, [{ kind: "turn_started", turn: 2 }, { kind: "turn_ended", turn: 2 }]));
    await settle();
    assert.equal(view(doc).refused, refused.refused);
    stream.emit(B, "turn_started", 3);
    await settle();
    server.answer(B, detail(B, [{ kind: "turn_started", turn: 3 }]));
    await settle();
    assert.deepEqual(view(doc), { stop: true, confirm: null, refused: refused.refused });
    // B's turn 3 is later than any turn B had seen end: its end ends it.
    stream.emit(B, "turn_ended", 3);
    await settle();
    assert.equal(view(doc).refused, null);
  });
});

// Codex review of #1969 at 51349d8b: the end of the refused turn was missed
// (the event stream opened again), but the start of the next turn came.
test("a refusal of a running turn goes when the next turn starts after its end was missed", async (t) => {
  await withButton(t, async ({ doc, server, stream, show }) => {
    await show(B);
    server.answer(B, detail(B, [{ kind: "turn_started", turn: 2 }]));
    await settle();
    await click(doc, "data-stop-button");
    await click(doc, "data-stop-yes");
    server.stops[0].answer(refusedGoesOn());
    await settle();
    assert.notEqual(view(doc).refused, null);
    stream.emit(B, "turn_started", 3); // turn 2's end was missed
    await settle();
    assert.equal(view(doc).refused, null);
  });
});
