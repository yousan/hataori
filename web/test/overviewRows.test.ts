import assert from "node:assert/strict";
import { test } from "node:test";
import type { ThreadInfo } from "../src/api.ts";
import { overviewRows } from "../src/overviewRows.ts";

const threads = [
  { id: 1, scope: "a", state: "running", updated: "2026-01-02T00:00:00Z" },
  { id: 2, scope: "a", state: "waiting", updated: "2026-01-03T00:00:00Z" },
  { id: 3, scope: "b", state: "asleep", updated: "2026-01-04T00:00:00Z" },
  { id: 4, scope: "a", state: "closed", updated: "2026-01-01T00:00:00Z" },
  { id: 5, scope: "b", state: "failed", updated: "2026-01-05T00:00:00Z" },
] as ThreadInfo[];
const attention = new Map([[1, {}]]);
const currentBase = threads.filter(x => x.id !== 3);
test("Overview counts, state filters and rows use the exact same current/history projection", () => {
  const before = JSON.stringify(threads);
  const current = overviewRows(currentBase, "any", attention);
  assert.deepEqual(current.rows.map(x => x.id), [5, 2, 1, 4]);
  assert.equal(current.total, 4);
  assert.equal(current.count("attention"), 3);
  assert.deepEqual(overviewRows(currentBase, "attention", attention).rows.map(x => x.id), [5, 2, 1]);
  const asleep = overviewRows(currentBase, "asleep", attention);
  assert.equal(asleep.rows.length, asleep.count("asleep"));
  assert.equal(asleep.rows.length, 0);
  const history = overviewRows(threads, "asleep", attention);
  assert.equal(history.total, 5);
  assert.deepEqual(history.rows.map(x => x.id), [3]);
  assert.equal(history.count("asleep"), 1);
  assert.equal(JSON.stringify(threads), before);
});
