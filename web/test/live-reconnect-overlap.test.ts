import { test } from "node:test";
import assert from "node:assert/strict";
import {
  starvationDashboard,
  settleStarvation as settle,
  starvationSnapshot as snapshot,
} from "./helpers/liveStarvationHarness.ts";

function assertSnapshot(d: ReturnType<typeof starvationDashboard>, id: number) {
  assert.equal(d.state.threads[0].id, id, "thread snapshot");
  assert.equal(d.state.attention.size, 1, "attention replaced with the snapshot");
  assert.equal(d.state.attention.get(id)?.text, `question ${id}`, "matching attention");
}

test("pre-reconnect read stays stale until a current-connection retry succeeds", async (t) => {
  const d = starvationDashboard();
  t.after(() => d.unmount());
  await settle();
  d.stream.onopen();
  await d.tick(150);
  assert.equal(d.state.offline, false);
  assertSnapshot(d, 1);

  const old = d.defer();
  d.event(); await d.tick(150);
  d.stream.onerror(); d.fail(); d.stream.onopen();
  // Let the new connection's refresh fail before the old read completes.
  await d.tick(150);
  assert.equal(d.state.offline, true, "failed fresh read stays stale");
  const applications = d.applications.length;
  old.resolve(snapshot(99)); await settle();
  assert.equal(d.state.offline, true, "pre-reconnect completion cannot clear staleness");
  assertSnapshot(d, 1);
  assert.equal(d.applications.length, applications, "old snapshot never applies");

  d.recover(); d.latency(300);
  await d.tick(2300);
  assert.equal(d.state.offline, false);
  assertSnapshot(d, 10);
  const starts = d.counts.starts;
  await d.tick(30000);
  assert.equal(d.counts.starts, starts, "successful recovery stops retries");
});

test("same-connection overlaps progress without pre-reconnect rollback", async (t) => {
  const d = starvationDashboard();
  t.after(() => d.unmount());
  await settle();
  d.stream.onopen(); await d.tick(150);
  const old = d.defer();
  d.event(); await d.tick(150);
  d.stream.onerror(); d.stream.onopen();
  const a = d.defer(); await d.tick(150);
  const b = d.defer(); d.event(); await d.tick(150);

  const applications = d.applications.length;
  old.resolve(snapshot(99)); await settle();
  assert.equal(d.state.offline, true, "pre-reconnect completion stays stale");
  assertSnapshot(d, 1);
  assert.equal(d.applications.length, applications, "old snapshot never applies");
  a.resolve(snapshot(2)); await settle();
  assertSnapshot(d, 2); // A must apply while same-connection B is pending.
  assert.equal(d.state.offline, false);
  b.resolve(snapshot(3)); await settle();
  assertSnapshot(d, 3);
});
