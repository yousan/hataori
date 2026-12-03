import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, readFile, writeFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { build } from "vite";
import react from "@vitejs/plugin-react";
import type { Event, State } from "../src/api.ts";
import { completedTurn, readNewestTurn, type CompletedTurn } from "../src/desktop-done.ts";

// Real events of a daemon run with its fake agent (see the file's source).
const capture: { events: Event[] } = JSON.parse(await readFile(join(import.meta.dirname, "testdata/desktop-done-events.json"), "utf8"));
const of = (thread: number) => capture.events.filter((e) => e.thread === thread);

test("only a successful recorded end with no background work is a completed turn", () => {
  // Thread 1: one completed turn whose final text is "done".
  const ok = completedTurn(of(1), "idle");
  assert.equal(ok?.turn, 1);
  assert.deepEqual(ok?.result, { kind: "text", text: "done" });
  // Thread 4: a non-final text, then the final one: the final answer is shown.
  assert.deepEqual(completedTurn(of(4), "idle")?.result, { kind: "text", text: "two" });
  // Thread 3: non-ASCII text is kept whole.
  assert.ok(completedTurn(of(3), "idle")?.result.kind === "text");
  // Not successful ends: a question (5), a failure that still wrote text (6), background work left (7), a failure after a completion (2), an interrupted turn (9).
  for (const thread of [5, 6, 7, 2, 9]) assert.equal(completedTurn(of(thread), "idle"), null, `thread ${thread}`);
  // Thread 8 completed twice: the newest end is the one reported.
  assert.equal(completedTurn(of(8), "idle")?.turn, 11);
  assert.deepEqual(completedTurn(of(8), "idle")?.result, { kind: "text", text: "again" });
  // No end record at all: idle with an old last output proves nothing.
  assert.equal(completedTurn([], "idle"), null);
  assert.equal(completedTurn(of(1).filter((e) => e.kind !== "turn_ended"), "idle"), null);
  // A record cut off before the end is not an end.
  assert.equal(completedTurn(of(1).filter((e) => e.pos < 7), "idle"), null);
});

test("the server state decides: a thread that is not idle has no finished turn", () => {
  for (const state of ["creating", "running", "waiting", "asleep", "closed", "removed", "failed"] as State[]) assert.equal(completedTurn(of(1), state), null, state);
});

test("a later turn, input or question moves the view back to what is real", () => {
  const next = (kind: string, data: Event["data"]): Event => ({ pos: 1000, thread: 1, time: "2026-12-01T00:00:00Z", kind, data });
  assert.equal(completedTurn([...of(1), next("turn_started", { by: "caller", session: 1, turn: 99 })], "idle"), null);
  assert.equal(completedTurn([...of(1), next("input", { session: 1, text: "more" })], "idle"), null);
  assert.equal(completedTurn([...of(1), next("request", { session: 1, text: "which?" })], "idle"), null);
  // A later turn that ends in failure is the thread's newest end.
  const started = { ...next("turn_started", { by: "caller", session: 1, turn: 99 }), pos: 1000 };
  const failed = { ...next("turn_ended", { background: 0, by: "caller", outcome: "failure", reason: "limit", session: 1, turn: 99 }), pos: 1001 };
  assert.equal(completedTurn([...of(1), started, failed], "idle"), null);
});

test("duplicate, reordered and replayed events give one completion at one position", () => {
  const once = completedTurn(of(8).filter((e) => e.pos <= 64), "idle")!;
  const noisy = completedTurn([...of(8).filter((e) => e.pos <= 64)].reverse().flatMap((e) => [e, e]), "idle")!;
  assert.deepEqual(noisy, once);
  assert.equal(once.pos, 64);
  // The same end replayed after a reconnect, with the later turn, does not bring the older one back.
  assert.equal(completedTurn(of(8), "idle")!.pos, 87);
});

test("the result is this turn's own final text, withheld or missing, never another turn's", () => {
  const ev = (pos: number, kind: string, data: Event["data"]): Event => ({ pos, thread: 1, time: "2026-12-01T00:00:00Z", kind, data });
  const start = (pos: number, turn: number) => ev(pos, "turn_started", { by: "caller", session: 1, turn });
  const end = (pos: number, turn: number, extra = {}) => ev(pos, "turn_ended", { background: 0, by: "caller", outcome: "completion", session: 1, turn, ...extra });
  const text = (pos: number, data: Event["data"]) => ev(pos, "text", { session: 1, final: true, ...data });
  // Text withheld from this caller: the field is absent.
  assert.deepEqual(completedTurn([start(1, 1), text(2, {}), end(3, 1)], "idle")?.result, { kind: "withheld" });
  // No final text recorded: only a non-final one, or none.
  assert.deepEqual(completedTurn([start(1, 1), text(2, { final: false, text: "partial" }), end(3, 1)], "idle")?.result, { kind: "none" });
  assert.deepEqual(completedTurn([start(1, 1), end(2, 1)], "idle")?.result, { kind: "none" });
  assert.deepEqual(completedTurn([start(1, 1), text(2, { text: "  " }), end(3, 1)], "idle")?.result, { kind: "none" });
  // The previous turn's final text is not this turn's result.
  assert.deepEqual(completedTurn([start(1, 1), text(2, { text: "old" }), end(3, 1), start(4, 2), end(5, 2)], "idle")?.result, { kind: "none" });
  // The start of this turn is not in what was read (a long turn): the previous end bounds it, or the result is called unread, never "none".
  assert.deepEqual(completedTurn([end(1, 1), text(2, { text: "long turn answer" }), end(3, 2)], "idle")?.result, { kind: "text", text: "long turn answer" });
  assert.deepEqual(completedTurn([text(2, { text: "maybe old" }), end(3, 2)], "idle")?.result, { kind: "unread" });
  assert.deepEqual(completedTurn([end(3, 2)], "idle")?.result, { kind: "unread" });
  // Another session's text is not this turn's.
  assert.deepEqual(completedTurn([start(1, 1), { ...text(2, { text: "other" }), data: { session: 2, final: true, text: "other" } }, end(3, 1)], "idle")?.result, { kind: "none" });
  // A background count that is missing or not exactly zero is not "finished".
  assert.equal(completedTurn([start(1, 1), end(2, 1, { background: undefined })], "idle"), null);
  assert.equal(completedTurn([start(1, 1), end(2, 1, { background: 1 })], "idle"), null);
  assert.equal(completedTurn([start(1, 1), end(2, 1, { outcome: "unknown" })], "idle"), null);
  assert.equal(completedTurn([start(1, 1), end(2, 1, { outcome: undefined })], "idle"), null);
});

// Real components rendered by React's server renderer: no browser, native
// bridge, agent, provider or network is started.
test("completed-turn card says only what the record proves, in both languages", async t => {
  const scratch = await mkdtemp(join(tmpdir(), "hataori-native-done-"));
  t.after(() => rm(scratch, { recursive: true, force: true }));
  const root = resolve(import.meta.dirname, "..");
  const result = await build({ root, configFile: false, plugins: [react()], logLevel: "silent",
    ssr: { noExternal: true }, build: { ssr: join(import.meta.dirname, "desktop-render.fixture.tsx"), write: false, minify: false,
      rollupOptions: { output: { entryFileNames: "fixture.mjs", inlineDynamicImports: true } } } });
  assert.ok(!Array.isArray(result) && "output" in result);
  for (const file of result.output) await writeFile(join(scratch, file.fileName), file.type === "chunk" ? file.code : file.source, { flag: "wx" });
  const before = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "location", "navigator", "localStorage", "self"]) before.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
  t.after(() => { for (const [name, old] of before) { if (old) Object.defineProperty(globalThis, name, old); else Reflect.deleteProperty(globalThis, name); } });
  const done: CompletedTurn = { pos: 7, time: "2026-12-01T00:01:00Z", session: 1, turn: 1, result: { kind: "text", text: "Synthetic final answer" } };
  const x = { id: 7, scope: "desktop.local", links: [], title: "Synthetic request", repo: "", started_by: "", created: "2026-12-01T00:00:00Z", updated: "2026-12-01T00:01:00Z", last: "an older last output", turns: 1, state: "idle" };
  for (const language of ["en", "ja"]) {
    const location = { origin: "hataori-desktop://instance", search: "?lang=" + language };
    for (const [name, value] of Object.entries({ location, window: { location }, self: {}, navigator: { languages: [language], language, userAgent: "hataori synthetic render fixture", platform: "MacIntel" }, localStorage: { getItem() { return null; }, setItem() {} } })) {
      Object.defineProperty(globalThis, name, { configurable: true, value });
    }
    const fixture = await import(pathToFileURL(join(scratch, "fixture.mjs")).href + "?lang=" + language);
    const all = { followUp: true, newRequest: true, open: true };
    const html: string = fixture.completed(done, { kind: "managed" }, all);
    assert.match(html, /data-done-turn="1:1"/u);
    assert.match(html, /data-done-result="text"/u);
    assert.ok(html.includes("Synthetic final answer"));
    assert.ok(html.includes("data-done-folder=\"managed\""));
    assert.match(html, /data-done-action="follow-up"/u);
    assert.match(html, /data-done-action="new-request"/u);
    assert.match(html, /data-done-action="open-folder"/u);
    assert.equal(/all done|success|verified|成功|検証済み|すべて完了/iu.test(html.replace(/class="[^"]*"/gu, "")), false); // no claim past the record
    assert.ok(html.includes(language === "ja" ? "正しいことや" : "does not show that the work is correct"));
    // Open folder only for a folder the app holds for this task.
    assert.match(fixture.completed(done, { kind: "chosen", id: "01234567" }, all), /data-done-action="open-folder"/u);
    for (const folder of [{ kind: "unknown" }, { kind: "repository", text: "example.test/org/repo.git" }]) assert.equal(fixture.completed(done, folder, all).includes("open-folder"), false, folder.kind);
    // An action that cannot be done is not offered, and a refused open says so.
    const none: string = fixture.completed(done, { kind: "managed" });
    assert.equal(/data-done-action/u.test(none), false);
    assert.equal(none.includes("data-done-refused"), false);
    assert.match(fixture.completed(done, { kind: "managed" }, { ...all, refused: true }), /data-done-refused/u);
    // Withheld and missing results are described, not invented.
    const withheld: string = fixture.completed({ ...done, result: { kind: "withheld" } }, { kind: "managed" });
    assert.match(withheld, /data-done-result="withheld"/u);
    assert.equal(withheld.includes("Synthetic final answer") || withheld.includes("an older last output"), false);
    assert.match(fixture.completed({ ...done, result: { kind: "none" } }, { kind: "managed" }), /data-done-result="none"/u);
    const unread: string = fixture.completed({ ...done, result: { kind: "unread" } }, { kind: "managed" });
    assert.match(unread, /data-done-result="unread"/u);
    assert.equal(unread.includes(language === "ja" ? "記録されていません" : "No final answer is recorded"), false); // not claimed missing
    // The web dashboard renders none of this, and a thread with no read events renders none yet.
    assert.equal(fixture.doneCard(x), "");
    location.origin = "https://example.test";
    assert.equal(fixture.doneCard(x), "");
  }
});

// A thread's log of `n` events, served as the control API does: the `limit`
// events before position `before` (0 = from the newest).
const log = (n: number, startAt: number[] = []) => {
  const all = Array.from({ length: n }, (_, i) => ({ pos: i + 1, kind: startAt.includes(i + 1) ? "turn_started" : "tool" }));
  const asked: number[] = [];
  const fetchPage = async (before: number, limit: number) => {
    asked.push(before);
    const upto = before === 0 ? all : all.filter((e) => e.pos < before);
    return upto.slice(Math.max(0, upto.length - limit));
  };
  return { fetchPage, asked };
};

test("the newest turn is read back page by page, and only as far as its start", async () => {
  const got: number[] = [];
  const l = log(450, [260]);
  await readNewestTurn(l.fetchPage, (p) => got.push(...p.map((e) => e.pos)), { page: 100, pages: 5, stopped: () => false });
  assert.deepEqual(l.asked, [0, 351]); // the second page holds the start at 260: no third read; each page asks before the last one's oldest
  assert.equal(Math.min(...got), 251);
  assert.equal(new Set(got).size, got.length);
});

test("the read stops at the page bound, at the log's start, and when it is cancelled", async () => {
  const far = log(1000);
  await readNewestTurn(far.fetchPage, () => {}, { page: 100, pages: 5, stopped: () => false });
  assert.equal(far.asked.length, 5);
  const short = log(30);
  await readNewestTurn(short.fetchPage, () => {}, { page: 100, pages: 5, stopped: () => false });
  assert.equal(short.asked.length, 1);
  const added: number[] = [];
  const cancelled = log(1000);
  await readNewestTurn(cancelled.fetchPage, (p) => added.push(p.length), { page: 100, pages: 5, stopped: () => true });
  assert.deepEqual(added, []);
  await assert.rejects(readNewestTurn(async () => { throw new Error("down"); }, () => {}, { page: 100, pages: 5, stopped: () => false }));
});
