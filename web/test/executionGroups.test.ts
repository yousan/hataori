import assert from "node:assert/strict";
import { test } from "node:test";
import type { Entry } from "../src/conversation.ts";
import { executionGroups } from "../src/executionGroups.ts";

test("only consecutive execution details fold; text, requests and turn boundaries stay visible", () => {
  const list = [
    { kind: "text", pos: 1, text: "Recorded output" },
    { kind: "tool", pos: 2, tool: "opaque-name" },
    { kind: "tool", pos: 3, tool: "unrelated-name" },
    { kind: "request", pos: 4, text: "Choose an option" },
    { kind: "tool", pos: 5, tool: "no-semantic-inference" },
    { kind: "turn_ended", pos: 6 },
  ] as Entry[];
  const before = JSON.stringify(list);
  assert.deepEqual(executionGroups(list), [
    { start: 0, end: 1, pos: 1, tools: false },
    { start: 1, end: 3, pos: 2, tools: true },
    { start: 3, end: 4, pos: 4, tools: false },
    { start: 4, end: 5, pos: 5, tools: true },
    { start: 5, end: 6, pos: 6, tools: false },
  ]);
  assert.equal(JSON.stringify(list), before);
  assert.deepEqual(executionGroups([]), []);
});

test("tool group identity survives prepend, append and a split without duplicate keys", async () => {
  const { identifiedExecutionGroups } = await import("../src/executionGroups.ts");
  const tool = (pos: number) => ({ kind: "tool", pos, tool: "synthetic" }) as Entry;
  const text = (pos: number) => ({ kind: "text", pos, text: "Recorded" }) as Entry;
  const initial = identifiedExecutionGroups([tool(22), tool(23)], []);
  const before = JSON.stringify(initial);
  const prepended = identifiedExecutionGroups([text(1), tool(2), tool(22), tool(23)], initial);
  assert.equal(prepended[1].key, initial[0].key);
  const appended = identifiedExecutionGroups([text(1), tool(2), tool(22), tool(23), tool(24)], prepended);
  assert.equal(appended[1].key, initial[0].key);
  const split = identifiedExecutionGroups([tool(2), text(3), tool(22), tool(23), tool(24)], appended);
  assert.equal(split[0].key, initial[0].key);
  assert.notEqual(split[2].key, initial[0].key);
  assert.equal(new Set(split.map(g => g.key)).size, split.length);
  assert.equal(JSON.stringify(initial), before);
  assert.deepEqual(identifiedExecutionGroups([], split), []);
});
