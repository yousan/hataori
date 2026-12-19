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
  assert.deepEqual(reconcileChannels(readChannelPreference(storage, a), options, layout), { preset: "custom", selected: ["scope:build"], favorites: ["scope:build"] });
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

test("stored unserved selections and favorites survive missing client layouts", async () => {
  const data = new Map<string, string>();
  const storage = { getItem: (k: string) => data.get(k) ?? null, setItem: (k: string, v: string) => { data.set(k, v); }, removeItem: (k: string) => { data.delete(k); } };
  const key = (await channelPreferenceKey({ person: "fixture-owner", way: "web" }))!;
  const preference = { preset: "custom" as const, selected: ["chan:fixture/lobby"], favorites: ["chan:fixture/lounge"] };
  const recorded: ChatLayout[] = [{ client: "fixture", groups: [{ id: "work", channels: [
    { id: "lobby", threads: [] }, { id: "lounge", threads: [] },
  ] }] }];
  for (const missing of [[], [{ client: "other", groups: [] }]] as ChatLayout[][]) {
    writeChannelPreference(storage, key, preference);
    for (const read of [missing, recorded]) {
      const options = channelOptions(read, [], []);
      writeChannelPreference(storage, key, reconcileChannels(readChannelPreference(storage, key), options, read));
      assert.deepEqual(readChannelPreference(storage, key), preference);
      assert.deepEqual([...selectedChannels(readChannelPreference(storage, key), options)], read === recorded ? ["chan:fixture/lobby"] : []);
    }
  }
});

test("only recorded clients lose stale channel keys while unreadable scopes are pruned", () => {
  const data = new Map<string, string>();
  const storage = { getItem: (k: string) => data.get(k) ?? null, setItem: (k: string, v: string) => { data.set(k, v); }, removeItem: (k: string) => { data.delete(k); } };
  const keys = ["chan:fixture/lobby", "chan:fixture/gone", "chan:absent/keep", "scope:revoked"];
  writeChannelPreference(storage, "fixture-key", { preset: "custom", selected: keys, favorites: keys });
  writeChannelPreference(storage, "fixture-key", reconcileChannels(readChannelPreference(storage, "fixture-key"), options, layout));
  assert.deepEqual(readChannelPreference(storage, "fixture-key"), {
    preset: "custom", selected: ["chan:fixture/lobby", "chan:absent/keep"], favorites: ["chan:fixture/lobby", "chan:absent/keep"],
  });
  const empty = [{ client: "absent", groups: [] }];
  writeChannelPreference(storage, "fixture-key", reconcileChannels(readChannelPreference(storage, "fixture-key"), channelOptions(empty, [], []), empty));
  assert.deepEqual(readChannelPreference(storage, "fixture-key"), {
    preset: "custom", selected: ["chan:fixture/lobby"], favorites: ["chan:fixture/lobby"],
  });
});

test("custom checkbox edits keep absent-client selections through storage and layout return", async () => {
  const data = new Map<string, string>();
  const storage = { getItem: (k: string) => data.get(k) ?? null, setItem: (k: string, v: string) => { data.set(k, v); }, removeItem: (k: string) => { data.delete(k); } };
  const key = (await channelPreferenceKey({ person: "fixture-owner", way: "web" }))!;
  const scopes = [{ key: "build" }, { key: "deploy" }];
  const missing: ChatLayout[] = [{ client: "other", groups: [] }];
  const available = channelOptions(missing, scopes, []);
  writeChannelPreference(storage, key, {
    preset: "custom", selected: ["chan:fixture/lobby", "chan:fixture/gone", "scope:build"], favorites: ["chan:fixture/lobby"],
  });
  const read = (currentLayout: ChatLayout[]) => {
    const options = channelOptions(currentLayout, scopes, []);
    writeChannelPreference(storage, key, reconcileChannels(readChannelPreference(storage, key), options, currentLayout));
    return readChannelPreference(storage, key);
  };
  read(missing);
  // Exercise the selector's toggle -> hook reconciliation -> persistent write.
  // Selecting another visible option and deselecting one must both retain the
  // custom keys that cannot currently be displayed.
  for (const toggle of ["scope:deploy", "scope:build"]) {
    const next = toggleChannel(readChannelPreference(storage, key), available, toggle);
    writeChannelPreference(storage, key, reconcileChannels(next, available, missing));
    const saved = readChannelPreference(storage, key);
    assert.ok(saved.selected.includes("chan:fixture/lobby"));
    assert.ok(saved.selected.includes("chan:fixture/gone"));
    assert.deepEqual(saved.favorites, ["chan:fixture/lobby"]);
  }
  assert.deepEqual([...selectedChannels(readChannelPreference(storage, key), available)], ["scope:deploy"]);
  const returned = read(layout);
  assert.deepEqual(new Set(returned.selected), new Set(["chan:fixture/lobby", "scope:deploy"]));
  assert.deepEqual(returned.favorites, ["chan:fixture/lobby"]);
  // Switching from a preset does not resurrect its inactive custom selection.
  const fromServed = toggleChannel({ ...returned, preset: "served", selected: ["chan:absent/old-custom"] }, available, "scope:build");
  assert.deepEqual(fromServed.selected, ["scope:deploy"]);
  assert.deepEqual([...selectedChannels(returned, channelOptions(layout, scopes, []))], ["chan:fixture/lobby", "scope:deploy"]);
});
