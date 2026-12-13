import { after, before, test } from "node:test";
import assert from "node:assert/strict";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { createServer } from "vite";
import react from "@vitejs/plugin-react";

// Render the actual components through the existing TSX toolchain. These
// synthetic presentation fixtures do not read a service or agent payload.
let server;
let ChannelSelector, Tree, t;
before(async () => {
  globalThis.window = { location: { search: "?lang=en" } };
  server = await createServer({ configFile: false, plugins: [react()], server: { middlewareMode: true, watch: null }, appType: "custom" });
  ({ ChannelSelector } = await server.ssrLoadModule("/src/ChannelSelector.tsx"));
  ({ Tree } = await server.ssrLoadModule("/src/Tree.tsx"));
  ({ t } = await server.ssrLoadModule("/src/catalog.ts"));
});
after(async () => { await server?.close(); delete globalThis.window; });

const control = (ready: boolean) => ({
  ready, options: [], selected: new Set(), preference: { preset: "all", selected: [], favorites: [] },
  query: "", memoryOnly: true, onQuery() {}, onChange() {}, onReset() {},
});
const treeProps = {
  threads: null, scopes: null, layout: null, open: null, attention: new Map(), now: 0,
  filter: "", onFilter() {}, density: "dense", onDensity() {}, selected: null, onSelect() {},
  stateFilter: [], onStateFilter() {}, onShow() {}, hiddenHosts: 0,
  show: "active", hidden: 0, hosts: [], selectedHost: null, onOpenHost() {}, clients: [], me: null, limits: [],
};
const render = (component, props) => renderToStaticMarkup(createElement(component, props));

test("collapsed channel summary reports loading instead of unknown zero counts", () => {
  const html = render(ChannelSelector, { control: control(false) });
  assert.ok(html.includes(`<summary>${t("channels.loading")}</summary>`));
  assert.ok(!html.includes(t("channels.selected", { n: 0, total: 0 })));
  // Partially arrived channel data is also unknown until the first complete read.
  const partial = { ...control(false), options: [{ key: "scope:demo", name: "Demo", served: true }], selected: new Set(["scope:demo"]) };
  assert.ok(render(ChannelSelector, { control: partial }).includes(`<summary>${t("channels.loading")}</summary>`));
});

test("tree exposes loading outside collapsed controls, alongside the host group", () => {
  const html = render(Tree, { ...treeProps, channels: control(false) });
  assert.ok(html.includes(`<div class="tree-body"><p class="none" role="status">${t("channels.loading")}</p>`));
  assert.ok(!html.includes(t("tree.none")));
  assert.ok(html.includes('data-tree-item="host"'));
});

test("loaded empty and populated channel counts retain their meaning", () => {
  const loaded = control(true);
  assert.ok(render(ChannelSelector, { control: loaded }).includes(`<summary>${t("channels.selected", { n: 0, total: 0 })}</summary>`));
  const html = render(Tree, { ...treeProps, threads: [], scopes: [], layout: [], channels: loaded });
  assert.ok(!html.includes(t("channels.loading")));
  assert.ok(html.includes(t("tree.none")));
  const populated = { ...loaded, options: [{ key: "scope:demo", name: "Demo", served: true }], selected: new Set(["scope:demo"]) };
  assert.ok(render(ChannelSelector, { control: populated }).includes(`<summary>${t("channels.selected", { n: 1, total: 1 })}</summary>`));
});
