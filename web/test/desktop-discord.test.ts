import test from "node:test";
import assert from "node:assert/strict";
import { discordRequest, DiscordViewRead, type DiscordState } from "../src/desktop-discord.ts";

test("Discord connection bridge is native-only and never turns an entered ID into proof", async () => {
  let calls = 0;
  Object.assign(globalThis, { location: { origin: "https://browser.example" }, window: { hataoriNative: { discord: async () => { calls++; return { status: "idle" }; } } } });
  await assert.rejects(discordRequest({ action: "status" })); assert.equal(calls, 0);
  Object.assign(globalThis, { location: { origin: "hataori-desktop://instance" } });
  assert.deepEqual(await discordRequest({ action: "status" }), { status: "idle" }); assert.equal(calls, 1);
  window.hataoriNative!.discord = async () => ({ status: "verified", account: { id: "unverified-typed-name", name: "User" } });
  await assert.rejects(discordRequest({ action: "status" }));
});

test("late initial idle/error cannot overwrite a newer pending challenge or cancellation", async () => {
  for (const fails of [false, true]) {
    const view = new DiscordViewRead(); let release: (value: DiscordState) => void = () => {}; let refuse: (error: Error) => void = () => {};
    const held = new Promise<DiscordState>((resolve, reject) => { release = resolve; refuse = reject; });
    let shown: DiscordState = { status: "idle" };
    const initial = view.load(() => held, value => { shown = value; });
    view.invalidate(); shown = { status: "pending", nonce: "a".repeat(32) };
    if (fails) refuse(new Error("stale initial error")); else release({ status: "idle" });
    await initial; assert.equal(shown.status, "pending");
    view.invalidate(); shown = { status: "idle" }; assert.equal(shown.status, "idle");
  }
});
