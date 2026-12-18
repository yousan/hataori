import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, writeFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { build } from "vite";
import react from "@vitejs/plugin-react";

// Availability precedes attention: a thread on an unavailable machine, or
// waiting for placement, is never classified, counted or listed as needing
// attention, even when its last-known state is waiting and a request was
// read for it. The actual NarrowList and StateCounts render on React's
// server renderer; no browser or service is started.

const base = { scope: "s", links: [], repo: "r", started_by: "u", created: "2026-12-01T00:00:00Z", updated: "2026-12-01T00:00:00Z" };
const away = { ...base, id: 1, state: "waiting", machine: "w1", availability: { state: "away", at: "2026-12-01T00:05:00Z", last_known_state: "waiting" } };
const pending = { ...base, id: 2, state: "waiting", placement_pending: true };
const waiting = { ...base, id: 3, state: "waiting" };
const failed = { ...base, id: 4, state: "failed" };
const question = { kind: "question", text: "q" };
const attention = new Map([[1, question], [2, question], [3, question]]);
const threads = [away, pending, waiting, failed];

// sections maps each listed thread to the NarrowList sections that list it.
function sections(markup: string): Map<number, string[]> {
  const found = new Map<number, string[]>();
  for (const part of markup.split(/data-section="/u).slice(1)) {
    const section = part.slice(0, part.indexOf("\""));
    for (const m of part.matchAll(/data-thread="(\d+)"/gu)) {
      const id = Number(m[1]);
      found.set(id, [...(found.get(id) ?? []), section]);
    }
  }
  return found;
}

test("an away or pending thread with a read request is not classified, counted or listed as needing attention", async (t) => {
  const scratch = await mkdtemp(join(tmpdir(), "hataori-machine-attention-"));
  t.after(() => rm(scratch, { recursive: true, force: true }));
  const root = resolve(import.meta.dirname, "..");
  const result = await build({ root, configFile: false, plugins: [react()], logLevel: "silent",
    ssr: { noExternal: true }, build: { ssr: join(import.meta.dirname, "machine-attention.fixture.tsx"), write: false, minify: false,
      rollupOptions: { output: { entryFileNames: "fixture.mjs", inlineDynamicImports: true } } } });
  assert.ok(!Array.isArray(result) && "output" in result);
  for (const file of result.output) await writeFile(join(scratch, file.fileName), file.type === "chunk" ? file.code : file.source, { flag: "wx" });
  const before = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "location", "navigator", "localStorage", "self"]) before.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
  t.after(() => { for (const [name, old] of before) { if (old) Object.defineProperty(globalThis, name, old); else Reflect.deleteProperty(globalThis, name); } });
  const location = { search: "?lang=en" };
  for (const [name, value] of Object.entries({ location, window: { location }, self: {}, navigator: { languages: ["en"], language: "en", userAgent: "hataori synthetic render fixture", platform: "MacIntel" }, localStorage: { getItem() { return null; }, setItem() {} } })) {
    Object.defineProperty(globalThis, name, { configurable: true, value });
  }
  const f = await import(pathToFileURL(join(scratch, "fixture.mjs")).href);

  assert.equal(f.needsAttention(away, attention), false, "away with a request");
  assert.equal(f.needsAttention(pending, attention), false, "pending placement with a request");
  assert.equal(f.needsAttention(waiting, attention), true, "available waiting with a request");
  assert.equal(f.needsAttention(failed, attention), true, "available failed without a read request");
  assert.equal(f.needsAttention({ ...base, id: 5, state: "idle" }, new Map([[5, question]])), true, "available thread with an open request");
  assert.equal(f.matchesState(away, ["attention"], attention), false);
  assert.equal(f.matchesState(pending, ["attention"], attention), false);
  assert.equal(f.matchesState(away, ["away"], attention), true);

  const counts = f.stateCounts(threads, attention);
  assert.equal(counts.get("attention"), 2, "only the available waiting and failed threads");
  assert.equal(counts.get("away"), 1);
  assert.equal(counts.get("pending"), 1);
  assert.equal(counts.get("waiting"), 1, "the away and pending threads are not counted by their raw state");
  assert.match(f.counts(threads, attention), /data-count="attention" data-n="2"/u);

  const listed = sections(f.narrow(threads, attention));
  assert.deepEqual(listed.get(1), ["unavailable"], "away: once, in the unavailable section");
  assert.deepEqual(listed.get(2), ["pending"], "pending: once, in the pending section");
  assert.deepEqual(listed.get(3), ["attention"]);
  assert.deepEqual(listed.get(4), ["attention"]);
});
