import assert from "node:assert/strict";
import { test } from "node:test";
import { PluginViewLease } from "../src/pluginViewLease.ts";
import { pluginSegments } from "../src/pluginViewSeries.ts";
import type { PluginPoint } from "../src/pluginViews.ts";

test("view lease clears within 15 seconds even while a refresh never answers", async (context) => {
  context.mock.timers.enable({ apis: ["setTimeout"] });
  let value: number | null = null, unavailable = false;
  const lease = new PluginViewLease<number>((next, failed) => { value = next; unavailable = failed; });
  await lease.load(async () => 0, () => false);
  assert.equal(value, 0);
  context.mock.timers.tick(5000);
  let signal: AbortSignal | undefined;
  let finish!: (value: number) => void;
  const pending = lease.load((s) => { signal = s; return new Promise((resolve) => { finish = resolve; }); }, () => false);
  context.mock.timers.tick(9999);
  assert.equal(value, 0);
  context.mock.timers.tick(1);
  assert.equal(value, null);
  assert.equal(unavailable, true);
  assert.equal(signal?.aborted, true);
  finish(42); await pending;
  assert.equal(value, null, "expired reply must not restore data");
  lease.clear();
});

test("signout/revoke clears data and invalidates an in-flight response", async () => {
  let value: string | null = null;
  const lease = new PluginViewLease<string>((next) => { value = next; });
  await lease.load(async () => "owner-a", () => false);
  let finish!: (value: string) => void;
  const pending = lease.load(() => new Promise((resolve) => { finish = resolve; }), () => false);
  lease.clear();
  assert.equal(value, null);
  finish("owner-a-late"); await pending;
  assert.equal(value, null);
  await lease.load(async () => "owner-b", () => false);
  assert.equal(value, "owner-b");
  await lease.load(async () => { throw new Error(); }, () => true);
  assert.equal(value, null);
  lease.clear();
});

test("time series retains genuine zero and breaks null or absent grid gaps", () => {
  const point = (at: number, value: number | null, status: PluginPoint["status"] = "ok"): PluginPoint => ({ at, value, status });
  const segments = pluginSegments([point(0, 0), point(60, 1), point(120, null, "missing"), point(180, 2), point(300, 3), point(360, null, "unsupported"), point(420, NaN)], 60);
  assert.deepEqual(segments.map((segment) => segment.map((p) => p.at)), [[0, 60], [180], [300]]);
  assert.equal(segments[0]?.[0]?.value, 0);
});
