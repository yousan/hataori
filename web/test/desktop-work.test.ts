import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, readFile, writeFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { build } from "vite";
import react from "@vitejs/plugin-react";
import { folderIdentity, repositoryName } from "../src/desktop-work.ts";

const key = "0123456789abcdef0123456789abcdef";
// An address with a sign-in, assembled so that no such literal sits in the source.
const withLogin = (rest: string) => ["https://", "alice", ":", "synthetic-pw", "@", rest].join("");

test("working folder identity says only what this task's own data proves", () => {
  const none = new Map<number, string>();
  assert.deepEqual(folderIdentity({ id: 3, repo: "https://example.test/org/synthetic.git", scope: "x" }, none), { kind: "repository", text: "example.test/org/synthetic.git" });
  assert.deepEqual(folderIdentity({ id: 3, repo: "", scope: "desktop.local" }, new Map([[3, ""]])), { kind: "managed" });
  assert.deepEqual(folderIdentity({ id: 3, repo: "", scope: "desktop.local" }, new Map([[3, key]])), { kind: "chosen", id: "01234567" });
  // The earlier task keeps its folder beside a later one; another task, no binding or a malformed key never name a folder.
  assert.deepEqual(folderIdentity({ id: 3, repo: "", scope: "desktop.local" }, new Map([[3, key], [4, ""]])), { kind: "chosen", id: "01234567" });
  assert.deepEqual(folderIdentity({ id: 4, repo: "", scope: "desktop.local" }, new Map([[3, key]])), { kind: "unknown" });
  assert.deepEqual(folderIdentity({ id: 3, repo: "", scope: "desktop.local" }, none), { kind: "unknown" });
  // The same number in another scope is another task, whatever the draft remembers.
  assert.deepEqual(folderIdentity({ id: 3, repo: "", scope: "C0123" }, new Map([[3, ""]])), { kind: "unknown" });
  assert.deepEqual(folderIdentity({ id: 3, repo: "", scope: "desktop.local" }, new Map([[3, "/Users/someone/private"]])), { kind: "unknown" });
});

test("a repository is named without sign-in, query, fragment or local path", () => {
  assert.equal(repositoryName(withLogin("github.com/org/repo.git?token=x#frag")), "github.com/org/repo.git");
  assert.equal(repositoryName("ssh://git@example.test/org/repo/"), "example.test/org/repo");
  for (const bad of ["/Users/alice/secret-repo", "file:///Users/alice/repo", "javascript:alert(1)", "not a url", "git@github.com:org/repo.git", ""]) assert.equal(repositoryName(bad), "", bad);
});

// Real components rendered by React's server renderer: no browser, native
// bridge, agent, provider or network is started.
test("native working view shows each observed state in both languages without invented progress", async t => {
  const scratch = await mkdtemp(join(tmpdir(), "hataori-native-work-"));
  t.after(() => rm(scratch, { recursive: true, force: true }));
  const root = resolve(import.meta.dirname, "..");
  const result = await build({ root, configFile: false, plugins: [react()], logLevel: "silent",
    ssr: { noExternal: true }, build: { ssr: join(import.meta.dirname, "desktop-render.fixture.tsx"), write: false, minify: false,
      rollupOptions: { output: { entryFileNames: "fixture.mjs", inlineDynamicImports: true } } } });
  assert.ok(!Array.isArray(result) && "output" in result);
  for (const file of result.output) await writeFile(join(scratch, file.fileName), file.type === "chunk" ? file.code : file.source, { flag: "wx" });
  const before = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "location", "navigator", "localStorage", "self"]) before.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
  t.after(() => { for (const [name, old] of before) { if (old) Object.defineProperty(globalThis, name, old); else Reflect.deleteProperty(globalThis, name); } });
  const base = { id: 7, scope: "desktop.local", links: [], title: "Synthetic request", repo: "", started_by: "", created: "2026-12-01T00:00:00Z", updated: "2026-12-01T00:01:00Z", last: "synthetic output", turns: 1 };
  for (const language of ["en", "ja"]) {
    const location = { origin: "hataori-desktop://instance", search: "?lang=" + language };
    for (const [name, value] of Object.entries({ location, window: { location }, self: {}, navigator: { languages: [language], language, userAgent: "hataori synthetic render fixture", platform: "MacIntel" }, localStorage: { getItem() { return null; }, setItem() {} } })) {
      Object.defineProperty(globalThis, name, { configurable: true, value });
    }
    const fixture = await import(pathToFileURL(join(scratch, "fixture.mjs")).href + "?lang=" + language);
    const seen = new Set<string>();
    for (const state of ["creating", "running", "waiting", "idle", "asleep", "failed", "closed", "removed"]) {
      const html: string = fixture.work({ ...base, state }, false);
      assert.match(html, new RegExp(`data-work-state="${state}"`, "u"));
      assert.ok(html.includes("Synthetic request"));
      assert.ok(html.includes("synthetic output"));
      assert.match(html, /<time dateTime="2026-12-01T00:01:00Z">/u); // recorded time stays with the output
      assert.equal(html.includes("desktop-work-offline"), false);
      assert.equal(/progress|%|ETA|残り|予定|<ol|<li/iu.test(html.replace(/class="[^"]*"/gu, "")), false); // no checklist, percentage or estimate
      assert.equal(html.includes("conv-turn-end"), false);
      assert.equal(html.includes("desktop-work-pulse"), state === "running"); // activity decoration only while running
      seen.add(html.match(/data-work-state="[a-z]+"[^>]*>[\s\S]*?<\/strong> ([\s\S]*?)<\/p>/u)![1]);
    }
    assert.equal(seen.size, 8, "every state is described differently"); // creating, running, waiting, stopped and failed stay distinguishable
    assert.equal(fixture.work({ ...base, state: "running" }).includes("desktop-work-pulse"), false); // a stream not yet open shows no live mark
    const stale: string = fixture.work({ ...base, state: "running" }, true);
    assert.match(stale, /data-work-offline/u);
    assert.equal(stale.includes("desktop-work-pulse"), false); // a lost stream does not look alive
    assert.ok(stale.includes(language === "ja" ? "古い可能性" : "out of date"));
    const waiting: string = fixture.workWithRequest({ ...base, state: "waiting" });
    assert.match(waiting, /data-summary-request="r1"/u);
    assert.ok(waiting.includes("Which branch?"));
    assert.ok(waiting.includes(language === "ja" ? "以前のターン" : "earlier turn")); // old output stays labelled historical
    // Folder identity follows the binding for this very thread.
    assert.match(fixture.work({ ...base, state: "idle" }), /data-work-folder="unknown"/u);
    assert.match(fixture.work({ ...base, state: "idle", repo: "https://example.test/synthetic.git" }), /data-work-folder="repository"/u);
    fixture.bindDesktopTask(7, "");
    fixture.bindDesktopTask(8, "0123456789abcdef0123456789abcdef");
    assert.match(fixture.work({ ...base, state: "idle" }), /data-work-folder="managed"/u); // a later request keeps the earlier folder
    const credentials: string = fixture.work({ ...base, state: "idle", repo: withLogin("example.test/org/repo.git?token=x") });
    assert.ok(credentials.includes("example.test/org/repo.git") && !credentials.includes("synthetic-pw") && !credentials.includes("alice"));
    fixture.forgetDesktopTasks();
    assert.match(fixture.work({ ...base, state: "idle" }), /data-work-folder="unknown"/u);
    // The web dashboard's summary is unchanged.
    location.origin = "https://example.test";
    const browser: string = fixture.work({ ...base, state: "running" });
    assert.equal(browser.includes("data-work-state"), false);
    assert.match(browser, /class="work-last"/u);
  }
  const css = await readFile(join(root, "src/desktop.css"), "utf8");
  const motion = css.match(/@media \(prefers-reduced-motion: no-preference\)\s*\{[^}]*\{[^}]*\}\s*\}/u);
  assert.ok(motion && /animation:/u.test(motion[0]));
  assert.equal(/animation:/u.test(css.replace(motion[0], "")), false, "animation only where motion is allowed");
  // Narrow layout: the working view's own rules sit inside the narrow query.
  const narrow = css.match(/@media \(max-width: 680px\)\s*\{([\s\S]*?)\n\}/u);
  assert.ok(narrow && /desktop-work-state/u.test(narrow[1]) && /desktop-output/u.test(narrow[1]));
  // Text on the fixed pale state backgrounds is dark in every theme.
  for (const rule of css.split("\n").filter(l => /desktop-work-(state\.state-(waiting|failed)|offline) \{/u.test(l) && /background: #/u.test(l))) assert.match(rule, /color: #2e2144/u, rule);
});
