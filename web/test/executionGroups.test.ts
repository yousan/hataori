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
