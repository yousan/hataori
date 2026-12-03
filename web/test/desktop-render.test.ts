import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, readFile, writeFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { build } from "vite";
import react from "@vitejs/plugin-react";

// Render the actual components with effects disabled by React's server renderer.
// No browser, native IPC, agent, host, provider or network service is started.
test("native first-use branding retains the request flow and historical output", async t => {
  const scratch = await mkdtemp(join(tmpdir(), "hataori-native-render-"));
  t.after(() => rm(scratch, { recursive: true, force: true }));
  const root = resolve(import.meta.dirname, "..");
  const result = await build({ root, configFile: false, plugins: [react()], logLevel: "silent",
    ssr: { noExternal: true }, build: { ssr: join(import.meta.dirname, "desktop-render.fixture.tsx"), write: false, minify: false,
      rollupOptions: { output: { entryFileNames: "fixture.mjs", inlineDynamicImports: true } } } });
  assert.ok(!Array.isArray(result) && "output" in result);
  for (const file of result.output) {
    assert.equal(file.fileName.includes("/"), false);
    await writeFile(join(scratch, file.fileName), file.type === "chunk" ? file.code : file.source, { flag: "wx" });
  }
  const before = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "location", "navigator", "localStorage", "self"]) before.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
  t.after(() => { for (const [name, old] of before) { if (old) Object.defineProperty(globalThis, name, old); else Reflect.deleteProperty(globalThis, name); } });
  for (const language of ["en", "ja"]) {
    const location = { origin: "hataori-desktop://instance", search: "?lang=" + language };
    for (const [name, value] of Object.entries({ location, window: { location }, self: {}, navigator: { languages: [language], language, userAgent: "hataori synthetic render fixture", platform: "MacIntel" }, localStorage: { getItem() { return null; }, setItem() {} } })) {
      Object.defineProperty(globalThis, name, { configurable: true, value });
    }
    const fixture = await import(pathToFileURL(join(scratch, "fixture.mjs")).href + "?lang=" + language);
    const home = fixture.home();
    assert.match(home, /class="desktop-brand"/u);
    assert.match(home, /class="desktop-request-label"/u);
    assert.match(home, /class="desktop-send"/u);
    assert.ok(home.includes(language === "ja" ? "何を手伝いましょうか？" : "What would you like help with?"));
    assert.equal(home.includes("type=\"password\""), false);
    assert.equal(home.includes("<input"), false); // URL/Discord fields remain explicit optional actions.
    assert.equal(home.includes("data-work-summary"), false); // No fabricated task/progress.
    assert.match(home, /<style>[\s\S]*\.desktop-shell/u);
    const x = { id: 1, scope: "desktop.local", state: "idle", title: "request", repo: "", updated: "2026-11-30T00:00:00Z", last: "<script>inert recorded text</script>", turns: 1 };
    const native = fixture.summary(x);
    assert.match(native, /desktop-output-heading/u);
    assert.ok(native.includes("&lt;script&gt;inert recorded text&lt;/script&gt;"));
    assert.equal(native.includes("<script>"), false);
    assert.ok(native.includes(language === "ja" ? "以前のターン" : "earlier turn"));
    assert.equal(native.includes("conv-turn-end"), false); // Idle/last output cannot invent completion.
    location.origin = "https://example.test";
    const browser = fixture.summary(x);
    assert.match(browser, /class="work-last"/u);
    assert.equal(browser.includes("desktop-output-heading"), false);
  }
  const css = await readFile(join(root, "src/desktop.css"), "utf8");
  for (const selectors of css.replace(/\/\*[\s\S]*?\*\//gu, "").matchAll(/(?:^|[{}])\s*([^{}]+)\{/gu)) {
    if (selectors[1].trim().startsWith("@")) continue;
    if (/^(?:from|to|\d+%)(?:\s*,\s*(?:from|to|\d+%))*$/u.test(selectors[1].trim())) continue; // @keyframes steps
    for (const selector of selectors[1].split(",")) assert.ok(selector.trim().startsWith(".desktop-shell"), selector);
  }
  assert.equal(/url\s*\(|@import|\.machine-status|\.cached|\.channel-filter|\.tree-top/u.test(css), false);
});
