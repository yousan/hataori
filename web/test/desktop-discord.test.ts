import test from "node:test";
import assert from "node:assert/strict";
import { discordRequest } from "../src/desktop-discord.ts";

test("Discord connection bridge is native-only and never turns an entered ID into proof", async () => {
  let calls = 0;
  Object.assign(globalThis, { location: { origin: "https://browser.example" }, window: { hataoriNative: { discord: async () => { calls++; return { status: "idle" }; } } } });
  await assert.rejects(discordRequest({ action: "status" })); assert.equal(calls, 0);
  Object.assign(globalThis, { location: { origin: "hataori-desktop://instance" } });
  assert.deepEqual(await discordRequest({ action: "status" }), { status: "idle" }); assert.equal(calls, 1);
  window.hataoriNative!.discord = async () => ({ status: "verified", account: { id: "unverified-typed-name", name: "User" } });
  await assert.rejects(discordRequest({ action: "status" }));
});
