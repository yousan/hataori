import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import ts from "typescript";

// Exercise the actual hook's effect with synthetic API functions, a quiet
// stream and a controlled clock. No service payload parser is replaced.
const code = ts.transpileModule(readFileSync(new URL("../src/live.ts", import.meta.url), "utf8"), {
  compilerOptions: { module: ts.ModuleKind.CommonJS, target: ts.ScriptTarget.ES2022 },
}).outputText;
const settle = async () => { for (let i = 0; i < 20; i++) await Promise.resolve(); };

function dashboard() {
  let state, effect, cleanup;
  let now = 0, next = 0;
  const timers = new Map();
  const setTimer = (fn, delay, interval = false) => {
    const id = ++next;
    timers.set(id, { fn, at: now + delay, interval: interval ? delay : 0 });
    return id;
  };
  const stream = { onopen: null, onmessage: null, onerror: null, closed: false };
  class Stream {
    static CLOSED = 2;
    constructor() { return Object.assign(stream, { close() { stream.closed = true; }, addEventListener() {} }); }
  }
  class SignedOut extends Error {}
  const counts = { threads: 0, scopes: 0, layout: 0 };
  let bad = "", error: Error = new Error("temporary failure");
  const pending = new Map();
  let list = [{ id: 1, state: "idle" }];
  const api = { SignedOut, eventsPath: "/events", thread: async () => ({ events: [] }), limits: async () => [], clients: async () => [] };
  for (const name of Object.keys(counts)) api[name] = async () => {
    counts[name]++;
    if (pending.has(name)) {
      const promise = pending.get(name);
      pending.delete(name);
      return promise;
    }
    if (bad === name) throw error;
    return name === "threads" ? list : [];
  };
  const exports = {};
  runInNewContext(code, {
    exports,
    require(name) {
      if (name === "react") return {
        useState(initial) { state = initial; return [state, (f) => { state = f(state); }]; },
        useRef: (current) => ({ current }),
        useEffect(fn) { effect = fn; },
      };
      if (name === "./api") return api;
      if (name === "./stream") return { Stream };
      if (name === "./failure") return { failureReason() {} };
      if (name === "./machine") return { unavailable: (x) => !!x.availability && x.availability.state !== "ready" };
      throw new Error(`unexpected import ${name}`);
    },
    setTimeout: setTimer, clearTimeout: (id) => timers.delete(id),
    setInterval: (fn, delay) => setTimer(fn, delay, true), clearInterval: (id) => timers.delete(id),
  });
  exports.useDashboard();
  cleanup = effect();
  return {
    counts, stream, SignedOut,
    get state() { return state; },
    fail(name = "threads", err = new Error("temporary failure")) { bad = name; error = err; },
    recover() { bad = ""; list = [{ id: 1, state: "idle" }, { id: 2, state: "idle" }]; },
    defer(name = "threads") {
      let resolve, reject;
      pending.set(name, new Promise((ok, fail) => { resolve = ok; reject = fail; }));
      return { resolve, reject };
    },
    event() { stream.onmessage({ lastEventId: "2", data: "{}" }); },
    unmount() { cleanup(); },
    async tick(ms) {
      const end = now + ms;
      for (;;) {
        const due = [...timers].filter(([, v]) => v.at <= end).sort((a, b) => a[1].at - b[1].at)[0];
        if (!due) break;
        const [id, timer] = due;
        now = timer.at;
        timers.delete(id);
        if (timer.interval) timers.set(id, { ...timer, at: now + timer.interval });
        timer.fn();
        await settle();
      }
      now = end;
      await settle();
    },
  };
}

for (const endpoint of ["threads", "scopes", "layout"]) test(`a failed ${endpoint} refresh recovers without a stream event`, async () => {
  const d = dashboard();
  await settle();
  d.stream.onopen();
  await d.tick(150);
  const good = d.state.threads;
  d.fail(endpoint);
  d.event();
  await d.tick(150);
  assert.equal(d.state.threads, good);
  assert.equal(d.state.live.connected, true);
  const reads = d.counts.threads;
  await d.tick(1999);
  assert.equal(d.counts.threads, reads, "no busy retry loop");
  await d.tick(1);
  assert.equal(d.counts.threads, reads + 1, "one retry per delay");
  assert.equal(d.state.threads, good);
  d.recover();
  await d.tick(4000);
  assert.equal(d.state.threads.length, 2);
  const recovered = d.counts.threads;
  await d.tick(6000);
  assert.equal(d.counts.threads, recovered, "success stops retries");
  d.unmount();
});

test("persistent failure backs off to a capped delay and success resets it", async () => {
  const d = dashboard();
  await settle();
  d.fail(); d.event(); await d.tick(150);
  for (const delay of [2000, 4000, 8000, 16000, 30000, 30000]) {
    const reads = d.counts.threads;
    await d.tick(delay - 1);
    assert.equal(d.counts.threads, reads);
    await d.tick(1);
    assert.equal(d.counts.threads, reads + 1);
  }
  d.recover(); await d.tick(30000);
  assert.equal(d.state.threads.length, 2);
  d.fail(); d.event(); await d.tick(150);
  const reads = d.counts.threads;
  await d.tick(2000);
  assert.equal(d.counts.threads, reads + 1, "success resets backoff");
  d.unmount();
});

test("401 during a retry signs out and stops further reads", async () => {
  const d = dashboard();
  await settle();
  d.fail(); d.event(); await d.tick(150);
  d.fail("threads", new d.SignedOut());
  await d.tick(2000);
  assert.equal(d.state.signedOut, true);
  assert.equal(d.stream.closed, true);
  const reads = d.counts.threads;
  await d.tick(60000);
  assert.equal(d.counts.threads, reads);
  d.unmount();
});

test("unmount cancels a pending refresh retry", async () => {
  const d = dashboard();
  await settle();
  d.fail(); d.event(); await d.tick(150);
  const reads = d.counts.threads;
  d.unmount(); d.recover(); await d.tick(60000);
  assert.equal(d.counts.threads, reads);
  assert.equal(d.stream.closed, true);
});

test("real events expedite a pending retry and coalesce into one refresh", async () => {
  const d = dashboard();
  await settle();
  d.fail(); d.event(); await d.tick(150);
  const reads = d.counts.threads;
  d.recover(); d.event(); d.event();
  await d.tick(149);
  assert.equal(d.counts.threads, reads);
  await d.tick(1);
  assert.equal(d.counts.threads, reads + 1);
  await d.tick(2000);
  assert.equal(d.counts.threads, reads + 1, "successful event refresh cancels retry");
  d.unmount();
});

test("a late failure after unmount cannot schedule a retry", async () => {
  const d = dashboard();
  await settle();
  const pending = d.defer();
  d.event(); await d.tick(150);
  const reads = d.counts.threads;
  d.unmount(); pending.reject(new Error("late failure"));
  await settle(); await d.tick(60000);
  assert.equal(d.counts.threads, reads);
});

test("an obsolete failed read cannot restart retry after a newer success", async () => {
  const d = dashboard();
  await settle();
  const pending = d.defer();
  d.event(); await d.tick(150);
  d.recover(); d.event(); await d.tick(150);
  assert.equal(d.state.threads.length, 2);
  const reads = d.counts.threads;
  pending.reject(new Error("obsolete failure"));
  await settle(); await d.tick(6000);
  assert.equal(d.counts.threads, reads);
  d.unmount();
});

test("401 from an overlapping refresh cancels a pending retry", async () => {
  const d = dashboard();
  await settle();
  const pending = d.defer();
  d.event(); await d.tick(150);
  d.fail(); d.event(); await d.tick(150);
  pending.reject(new d.SignedOut());
  await settle();
  const reads = d.counts.threads;
  assert.equal(d.state.signedOut, true);
  await d.tick(60000);
  assert.equal(d.counts.threads, reads);
  d.unmount();
});

for (const endpoint of ["threads", "scopes", "layout"]) test(`failed event refreshes do not grow ${endpoint} retry backoff`, async () => {
  const d = dashboard();
  await settle();
  const good = d.state.threads;
  d.fail(endpoint);
  for (let i = 0; i < 4; i++) {
    d.event();
    await d.tick(150);
    assert.equal(d.state.threads, good);
  }
  const reads = d.counts.threads;
  d.recover();
  await d.tick(1999);
  assert.equal(d.counts.threads, reads, "wait for the first backoff step");
  await d.tick(1);
  assert.equal(d.counts.threads, reads + 1);
  assert.equal(d.state.threads.length, 2, "recover within 2 seconds of quiet");
  await d.tick(30000);
  assert.equal(d.counts.threads, reads + 1, "successful retry stops recovery");
  d.unmount();
});


test("reconnect stays stale through refresh failure until a retry succeeds", async () => {
  const d = dashboard();
  await settle();
  d.stream.onopen();
  await d.tick(150);
  assert.equal(d.state.offline, false);
  const pending = d.defer();
  d.event(); await d.tick(150);
  d.stream.onerror();
  assert.equal(d.state.offline, true);
  d.fail();
  d.stream.onopen();
  pending.resolve([{ id: 99, state: "idle" }]);
  await settle();
  assert.equal(d.state.offline, true, "a pre-reconnect read cannot clear staleness");
  await d.tick(150);
  assert.equal(d.state.offline, true, "a failed reconnect refresh cannot clear staleness");
  d.recover();
  await d.tick(2000);
  assert.equal(d.state.offline, false);
  assert.equal(d.state.threads.length, 2);
  const reads = d.counts.threads;
  await d.tick(30000);
  assert.equal(d.counts.threads, reads, "successful recovery stops retries");
  d.unmount();
});
