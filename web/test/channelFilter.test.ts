import { test } from "node:test";
import assert from "node:assert/strict";
import { allChannels, channelList, channelOptions, channelPreferenceKey, channelTree, readChannelPreference, reconcileChannels, searchChannels, selectedChannels, toggleChannel, toggleFavorite, writeChannelPreference } from "../src/channelFilter.ts";
import type { ChatLayout, ThreadInfo } from "../src/api.ts";
import { chatTree } from "../src/chatTree.ts";

// Synthetic dashboard fixtures, not service/agent captures.
const layout: ChatLayout[] = [{ client: "fixture", groups: [{ id: "work", name: "Work", channels: [
  { id: "lobby", name: "#Lobby", threads: [] },
  { id: "build", scope: "build", name: "#Builds", threads: [{ id: "open", thread: 1 }] },
  { id: "design", scope: "design", name: "#設計", threads: [] },
] }] }];
const threads = [
  { id: 1, scope: "build", state: "running", updated: "2026-01-01" },
  { id: 2, scope: "build", state: "asleep", updated: "2026-01-02" },
  { id: 3, scope: "other", state: "waiting", updated: "2026-01-03" },
] as ThreadInfo[];
const options = channelOptions(layout, [{ key: "other", name: "#Other" }], threads);

test("options retain layout order, include fallback scopes and search only channel names", () => {
  assert.deepEqual(options.map((c) => c.key), ["chan:fixture/lobby", "scope:build", "scope:design", "scope:other"]);
  assert.deepEqual(searchChannels(options, " BUILDS ").map((c) => c.key), ["scope:build"]);
  assert.deepEqual(searchChannels(options, "設計").map((c) => c.key), ["scope:design"]);
  assert.deepEqual(searchChannels(options, "running"), []);
  assert.deepEqual(channelOptions(null, null, null), []);
});

test("presets, multi-select, favorites and explicit empty selection are real choices", () => {
  let p = allChannels();
  assert.equal(selectedChannels(p, options).size, 4);
  p = { ...p, preset: "served" };
  assert.deepEqual([...selectedChannels(p, options)], ["scope:build", "scope:design", "scope:other"]);
  p = toggleChannel(p, options, "scope:build");
  p = toggleChannel(p, options, "chan:fixture/lobby");
  assert.deepEqual([...selectedChannels(p, options)], ["chan:fixture/lobby", "scope:design", "scope:other"]);
  p = toggleFavorite(p, "scope:build");
  p = { ...p, preset: "favorites" };
  assert.deepEqual([...selectedChannels(p, options)], ["scope:build"]);
  p = toggleFavorite(p, "scope:build");
  assert.equal(selectedChannels(p, options).size, 0);
  assert.equal(selectedChannels({ ...p, preset: "custom", selected: [] }, options).size, 0);
});

test("projection keeps group/archive order and does not mutate caller state or fallback scope coverage", () => {
  const original = chatTree(layout, threads, () => true, "", () => true)!;
  const before = JSON.stringify({ layout, threads, original: { ...original, scopes: [...original.scopes] } });
  const tree = channelTree(original, new Set(["scope:build"]))!;
  assert.deepEqual(tree.groups.flatMap((g) => g.channels.map((c) => c.key)), ["scope:build"]);
  assert.deepEqual(tree.groups[0].channels[0].items.map((i) => i.kind === "thread" && i.x.id), [1]);
  assert.deepEqual(tree.groups[0].channels[0].archived.map((x) => x.id), [2]);
  assert.equal(tree.scopes, original.scopes);
  assert.equal(tree.scopes.has("design"), true);
  assert.equal(channelTree(original, new Set())!.groups.length, 0);
  assert.equal(JSON.stringify({ layout, threads, original: { ...original, scopes: [...original.scopes] } }), before);
});

test("preferences are person/listener scoped, reconcile stale keys, and reset only that person", async () => {
  const data = new Map<string, string>();
  const storage = { getItem: (k: string) => data.get(k) ?? null, setItem: (k: string, v: string) => { data.set(k, v); }, removeItem: (k: string) => { data.delete(k); } };
  const a = (await channelPreferenceKey({ person: "fixture-a", way: "web" }))!;
  const b = (await channelPreferenceKey({ person: "fixture-b", way: "web" }))!;
  assert.notEqual(a, b);
  assert.notEqual(a, await channelPreferenceKey({ person: "fixture-a", way: "local" }));
  assert.equal(a, await channelPreferenceKey({ person: "fixture-a", way: "web" }));
  assert.equal(await channelPreferenceKey(null), null);
  assert.equal(await channelPreferenceKey({ person: "", way: "web" }), null);
  assert.ok(!a.includes("fixture-a") && !b.includes("fixture-b"));
  const p = { preset: "custom" as const, selected: ["scope:build", "scope:revoked"], favorites: ["scope:revoked", "scope:build", "scope:build"] };
  assert.equal(writeChannelPreference(storage, a, p), true);
  assert.ok(!JSON.stringify([...data]).includes("fixture-a"));
  assert.deepEqual(readChannelPreference(storage, b), allChannels());
  assert.deepEqual(reconcileChannels(readChannelPreference(storage, a), options), { preset: "custom", selected: ["scope:build"], favorites: ["scope:build"] });
  assert.equal(writeChannelPreference(storage, b, { ...allChannels(), preset: "served" }), true);
  assert.equal(writeChannelPreference(storage, a, null), true);
  assert.deepEqual(readChannelPreference(storage, a), allChannels());
  assert.equal(readChannelPreference(storage, b).preset, "served");
  assert.equal(writeChannelPreference(storage, null, p), false);
  storage.setItem(a, '{"preset":"unknown","selected":[],"favorites":[]}');
  assert.deepEqual(readChannelPreference(storage, a), allChannels());
  const denied = { getItem() { throw Error(); }, setItem() { throw Error(); }, removeItem() { throw Error(); } };
  assert.deepEqual(readChannelPreference(denied, a), allChannels());
  assert.equal(writeChannelPreference(denied, a, p), false);
});

test("unavailable browser hashing refuses a persistent namespace", async (t) => {
  t.mock.method(crypto.subtle, "digest", async () => { throw new Error("fixture hashing unavailable"); });
  assert.equal(await channelPreferenceKey({ person: "fixture-a", way: "web" }), null);
  assert.equal(writeChannelPreference(null, await channelPreferenceKey({ person: "fixture-b", way: "web" }), allChannels()), false);
});

test("narrow projection retains attention, order and source data without changing state classification", () => {
  const before = JSON.stringify(threads);
  assert.deepEqual(channelList(threads, new Set(), new Map())?.map((x) => x.id), [3]);
  assert.deepEqual(channelList(threads, new Set(["scope:build"]), new Map())?.map((x) => x.id), [1, 2, 3]);
  assert.deepEqual(channelList(threads, new Set(), new Map([[1, {}]]))?.map((x) => x.id), [1, 3]);
  assert.equal(channelList(null, new Set(), new Map()), null);
  assert.equal(JSON.stringify(threads), before);
});
