import { test } from "node:test";
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { mkdtemp, writeFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { promisify } from "node:util";
import { build } from "vite";
import react from "@vitejs/plugin-react";

// The runtime default locale is fixed when a process starts, so each case
// renders the real PluginChart in a child process whose locale is set by the
// environment, with the page language chosen by ?lang=.
const runner = `
const page = process.env.PAGE_LANG;
const location = { origin: "https://example.test", search: "?lang=" + page };
const browser = process.env.LC_ALL.slice(0, 2);
for (const [name, value] of Object.entries({ location, window: { location }, self: {}, navigator: { languages: [browser], language: browser, userAgent: "synthetic", platform: "Linux" }, localStorage: { getItem() { return null; }, setItem() {} } })) {
  Object.defineProperty(globalThis, name, { configurable: true, value });
}
const fixture = await import(process.env.FIXTURE);
process.stdout.write(JSON.stringify({ locale: Intl.DateTimeFormat().resolvedOptions().locale, html: fixture.chart() }));
`;

test("the plugin view formats times and numbers in the page language, not the runtime locale", async (t) => {
  const scratch = await mkdtemp(join(tmpdir(), "hataori-plugin-locale-"));
  t.after(() => rm(scratch, { recursive: true, force: true }));
  const root = resolve(import.meta.dirname, "..");
  const result = await build({ root, configFile: false, plugins: [react()], logLevel: "silent",
    ssr: { noExternal: true }, build: { ssr: join(import.meta.dirname, "pluginDashboard-render.fixture.tsx"), write: false, minify: false,
      rollupOptions: { output: { entryFileNames: "fixture.mjs", inlineDynamicImports: true } } } });
  assert.ok(!Array.isArray(result) && "output" in result);
  for (const file of result.output) {
    assert.equal(file.fileName.includes("/"), false);
    await writeFile(join(scratch, file.fileName), file.type === "chunk" ? file.code : file.source, { flag: "wx" });
  }
  await writeFile(join(scratch, "runner.mjs"), runner, { flag: "wx" });
  const render = async (locale: string, page: string) => {
    const { stdout } = await promisify(execFile)(process.execPath, [join(scratch, "runner.mjs")], {
      env: { ...process.env, LC_ALL: locale, LANG: locale, TZ: "Asia/Tokyo", PAGE_LANG: page, FIXTURE: new URL("fixture.mjs", "file://" + scratch + "/").href },
    });
    return JSON.parse(stdout) as { locale: string; html: string };
  };

  // An English runtime, a Japanese page: Japanese dates.
  const ja = await render("en_US.UTF-8", "ja");
  assert.equal(ja.locale, "en-US", "the child's default locale must be English for this case to mean anything");
  assert.ok(ja.html.includes("2026/12/7 14:04:05 — 2026/12/7 15:04:05"), ja.html);
  assert.ok(ja.html.includes("<td>2026/12/7 15:04:05</td>"), ja.html);
  assert.equal(ja.html.includes("12/7/2026"), false, ja.html);

  // A Japanese runtime, an English page: English dates.
  const en = await render("ja_JP.UTF-8", "en");
  assert.equal(en.locale, "ja-JP", "the child's default locale must be Japanese for this case to mean anything");
  assert.match(en.html, /12\/7\/2026, 2:04:05\sPM — 12\/7\/2026, 3:04:05\sPM/u);
  assert.match(en.html, /<td>12\/7\/2026, 3:04:05\sPM<\/td>/u);
  assert.equal(en.html.includes("2026/12/7"), false, en.html);

  // English and Japanese write numbers alike, so a German runtime shows
  // that the axis and the observed values follow the page too.
  const de = await render("de_DE.UTF-8", "en");
  assert.equal(de.locale, "de-DE", "the child's default locale must be German for this case to mean anything");
  assert.ok(de.html.includes(">12,345.5</text>"), de.html);
  assert.ok(de.html.includes("<td>12,345.5</td>"), de.html);
  assert.equal(de.html.includes("12.345,5"), false, de.html);
});
