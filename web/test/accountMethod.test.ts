import assert from "node:assert/strict";
import { test } from "node:test";
import { accountMethod } from "../src/accountMethod.ts";

test("only known account ways identify a sign-in method", () => {
  for (const [way, passkey, expected] of [
    ["web", false, "tree.byLink"], ["local", false, "tree.byLocalLink"],
    ["web", true, "tree.byPasskey"], ["local", true, "tree.byPasskey"],
    ["native", false, "settings.byNative"], ["native", true, "settings.byNative"],
    ["future-way", false, "settings.methodUnknown"], ["future-way", true, "settings.methodUnknown"],
  ] as const) assert.equal(accountMethod({ person: "synthetic-person", way, passkey }), expected);
});
