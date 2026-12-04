import assert from "node:assert/strict";
import { test } from "node:test";
import { preferenceResult } from "../src/preferenceResult.ts";

test("a preference claims persistence only after exact read-back", () => {
  Object.defineProperty(globalThis, "localStorage", { configurable: true, value: { getItem: () => "dark" } });
  assert.equal(preferenceResult("hataori.theme", "dark"), "kept");
  assert.equal(preferenceResult("hataori.theme", "light"), "pageOnly");
  Object.defineProperty(globalThis, "localStorage", { configurable: true, get() { throw new Error("blocked"); } });
  assert.equal(preferenceResult("hataori.theme", "dark"), "pageOnly");
  delete (globalThis as { localStorage?: unknown }).localStorage;
});
