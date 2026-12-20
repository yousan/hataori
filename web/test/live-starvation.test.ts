import { test } from "node:test";
import assert from "node:assert/strict";
import {
  settleStarvation as settle,
  starvationDashboard,
  starvationSnapshot as snapshot,
} from "./helpers/liveStarvationHarness.ts";

async function dashboard(t: { after: (fn: () => void) => void }) {
  const d = starvationDashboard();
  t.after(() => d.unmount());
  await settle();
  assert.equal(d.state.threads[0].id, 1, "initial snapshot applied");
  assert.equal(d.state.attention.get(1)?.text, "question 1");
  assert.equal(typeof d.stream.onmessage, "function", "startup opened the stream");
  return d;
}

function assertSnapshot(d: ReturnType<typeof starvationDashboard>, id: number) {
  assert.equal(d.state.threads[0].id, id, "thread snapshot");
  assert.equal(d.state.attention.size, 1, "attention snapshot replaced atomically");
  assert.equal(d.state.attention.get(id)?.text, `question ${id}`, "matching attention detail");
}

test("300ms successful reads advance threads AND attention during continuous 150ms events", async (t) => {
  const d = await dashboard(t);
  d.latency(300);
  const before = d.applications.length;
  // Measure while still sending events, before draining outstanding responses.
  for (let i = 0; i < 40; i++) {
    d.event();
    await d.tick(150);
  }
  const during = d.applications.slice(before);
  t.diagnostic(JSON.stringify({ window: d.now, ...d.counts, appliedDuringEvents: during.length }));
  assert.ok(d.counts.completions > 20, "many successful responses completed");
  assert.ok(during.length >= 2, "repeated progress before events become quiet");
  assert.ok(new Set(during.map((s) => s.threads[0].id)).size >= 2, "thread snapshots advance");
  for (const applied of during) {
    const id = applied.threads[0].id;
    assert.ok(applied.at <= 6000);
    assert.equal(applied.attention.size, 1);
    assert.equal(applied.attention.get(id)?.text, `question ${id}`, "attention advances with threads");
  }
});

test("B completes before A: older completion cannot roll back threads or attention", async (t) => {
  const d = await dashboard(t);
  const a = d.defer(); d.event(); await d.tick(150);
  const b = d.defer(); d.event(); await d.tick(150);
  b.resolve(snapshot(3)); await settle();
  assertSnapshot(d, 3);
  const applied = d.applications.length;
  a.resolve(snapshot(2)); await settle();
  assertSnapshot(d, 3);
  assert.equal(d.applications.length, applied, "obsolete completion is discarded");
});

test("A completes while B remains pending: threads and attention make progress", async (t) => {
  const d = await dashboard(t);
  const a = d.defer(); d.event(); await d.tick(150);
  const b = d.defer(); d.event(); await d.tick(150);
  a.resolve(snapshot(2)); await settle();
  assertSnapshot(d, 2);
  b.resolve(snapshot(3)); await settle();
  assertSnapshot(d, 3);
});

test("overlapping successes after unmount cannot apply a snapshot", async (t) => {
  const d = await dashboard(t);
  const a = d.defer(); d.event(); await d.tick(150);
  const b = d.defer(); d.event(); await d.tick(150);
  d.unmount();
  const state = d.state, starts = d.counts.starts;
  a.resolve(snapshot(2)); b.resolve(snapshot(3)); await settle();
  await d.tick(60000);
  assert.equal(d.state, state);
  assert.equal(d.counts.starts, starts);
  assert.equal(d.stream.closed, true);
});

test("401 from A prevents pending B success from applying after signout", async (t) => {
  const d = await dashboard(t);
  const a = d.defer(); d.event(); await d.tick(150);
  const b = d.defer(); d.event(); await d.tick(150);
  a.reject(new d.SignedOut()); await settle();
  assert.equal(d.state.signedOut, true);
  assert.equal(d.stream.closed, true);
  const starts = d.counts.starts;
  b.resolve(snapshot(3)); await settle(); await d.tick(60000);
  assertSnapshot(d, 1);
  assert.equal(d.counts.starts, starts);
});


test("401 from B prevents older pending A success from applying after signout", async (t) => {
  const d = await dashboard(t);
  const a = d.defer(); d.event(); await d.tick(150);
  d.fail(new d.SignedOut()); d.event(); await d.tick(150);
  assert.equal(d.state.signedOut, true);
  a.resolve(snapshot(2)); await settle(); await d.tick(60000);
  assertSnapshot(d, 1);
});

test("obsolete failure after B succeeds preserves last good and cannot start retry", async (t) => {
  const d = await dashboard(t);
  const a = d.defer(); d.event(); await d.tick(150);
  const b = d.defer(); d.event(); await d.tick(150);
  b.resolve(snapshot(3)); await settle();
  a.reject(new Error("obsolete failure")); await settle();
  const starts = d.counts.starts;
  await d.tick(6000);
  assertSnapshot(d, 3);
  assert.equal(d.counts.starts, starts);
});

test("unmount cancels failure retry and late overlap cannot revive it", async (t) => {
  const d = await dashboard(t);
  const a = d.defer(); d.event(); await d.tick(150);
  d.fail(); d.event(); await d.tick(150);
  const starts = d.counts.starts;
  d.unmount();
  a.reject(new Error("late failure")); await settle();
  d.recover(); await d.tick(60000);
  assert.equal(d.counts.starts, starts);
  assert.equal(d.stream.closed, true);
});

test("401 from an overlap cancels a scheduled failure retry", async (t) => {
  const d = await dashboard(t);
  const a = d.defer(); d.event(); await d.tick(150);
  d.fail(); d.event(); await d.tick(150);
  a.reject(new d.SignedOut()); await settle();
  assert.equal(d.state.signedOut, true);
  assert.equal(d.stream.closed, true);
  const starts = d.counts.starts;
  d.recover(); await d.tick(60000);
  assert.equal(d.counts.starts, starts);
  assertSnapshot(d, 1);
});


test("quiet retries back off to the cap, recover matching attention and reset the wait", async (t) => {
  const d = await dashboard(t);
  d.fail(); d.event(); await d.tick(150);
  for (const delay of [2000, 4000, 8000, 16000, 30000, 30000]) {
    const starts = d.counts.starts;
    await d.tick(delay - 1);
    assert.equal(d.counts.starts, starts, "no retry before the backoff delay");
    await d.tick(1);
    assert.equal(d.counts.starts, starts + 1, "one retry at the backoff delay");
    assertSnapshot(d, 1);
  }
  d.recover(); d.latency(300);
  await d.tick(30300);
  assertSnapshot(d, 10);
  const recovered = d.counts.starts;
  await d.tick(30000);
  assert.equal(d.counts.starts, recovered, "successful retry stops recovery");
  d.fail(); d.event(); await d.tick(150);
  const starts = d.counts.starts;
  await d.tick(1999);
  assert.equal(d.counts.starts, starts);
  await d.tick(1);
  assert.equal(d.counts.starts, starts + 1, "success resets the retry wait");
});

for (const side of ["limits", "clients"] as const) {
  const applied = (d: ReturnType<typeof starvationDashboard>) => d.sideApplications.filter((a) => a.side === side);

  test(`300ms successful ${side} reads apply during continuous 150ms events`, async (t) => {
    const d = await dashboard(t);
    d.sideLatency(300);
    const before = applied(d).length;
    // Measure while still sending events, before draining outstanding responses.
    for (let i = 0; i < 40; i++) {
      d.event();
      await d.tick(150);
    }
    const during = applied(d).slice(before);
    t.diagnostic(JSON.stringify({ window: d.now, appliedDuringEvents: during.length }));
    assert.ok(during.length >= 2, `fresh ${side} applied repeatedly before events become quiet`);
    const seqs = applied(d).map((a) => a.seq as number);
    for (let i = 1; i < seqs.length; i++) assert.ok(seqs[i] > seqs[i - 1], `${side} never goes back: ${seqs}`);
  });

  test(`B completes before A: older ${side} completion cannot replace newer`, async (t) => {
    const d = await dashboard(t);
    const a = d.deferSide(side); d.event(); await d.tick(150);
    const b = d.deferSide(side); d.event(); await d.tick(150);
    b.resolve([{ seq: "b" }]); await settle();
    assert.equal(d.state[side][0].seq, "b");
    const count = applied(d).length;
    a.resolve([{ seq: "a" }]); await settle();
    assert.equal(d.state[side][0].seq, "b", "obsolete completion is discarded");
    assert.equal(applied(d).length, count);
  });

  test(`A completes while B remains pending: ${side} make progress`, async (t) => {
    const d = await dashboard(t);
    const a = d.deferSide(side); d.event(); await d.tick(150);
    const b = d.deferSide(side); d.event(); await d.tick(150);
    a.resolve([{ seq: "a" }]); await settle();
    assert.equal(d.state[side][0].seq, "a");
    b.resolve([{ seq: "b" }]); await settle();
    assert.equal(d.state[side][0].seq, "b");
  });

  test(`${side} response after signout is not applied`, async (t) => {
    const d = await dashboard(t);
    const a = d.deferSide(side); d.event(); await d.tick(150);
    d.fail(new d.SignedOut()); d.event(); await d.tick(150);
    assert.equal(d.state.signedOut, true);
    const before = d.state[side];
    a.resolve([{ seq: "late" }]); await settle();
    assert.equal(d.state[side], before);
  });
}
