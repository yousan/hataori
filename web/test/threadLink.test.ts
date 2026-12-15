import assert from "node:assert/strict";
import test from "node:test";
import { linkedThread } from "../src/threadLink.ts";

test("status-card links select one positive thread number", () => {
  assert.equal(linkedThread("?thread=42&lang=ja"), 42);
  for (const search of ["", "?thread=0", "?thread=-1", "?thread=1.5", "?thread=9007199254740992", "?thread=wrong"]) {
    assert.equal(linkedThread(search), null);
  }
});
