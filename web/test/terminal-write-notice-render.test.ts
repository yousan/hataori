import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtemp, readFile, writeFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";
import { build } from "vite";
import react from "@vitejs/plugin-react";
import { initialTerminalWriteNotice, terminalWriteNotice } from "../src/terminal-write-notice.ts";

// Normalized presentation data, not a captured transport payload.
const details = '  write failed: 日本語\n<script>alert("keys")</script> & <img src=x onerror="send()">  ';

test("terminal write notice renders retained failures and only dismisses them", async t => {
  const scratch = await mkdtemp(join(tmpdir(), "hataori-terminal-write-notice-render-"));
  t.after(() => rm(scratch, { recursive: true, force: true }));
  const root = resolve(import.meta.dirname, "..");
  const result = await build({ root, configFile: false, plugins: [react()], logLevel: "silent",
    ssr: { noExternal: true }, build: { ssr: join(import.meta.dirname, "terminal-write-notice-render.fixture.tsx"), write: false, minify: false,
      rollupOptions: { output: { entryFileNames: "fixture.mjs", inlineDynamicImports: true } } } });
  assert.ok(!Array.isArray(result) && "output" in result);
  for (const file of result.output) {
    assert.equal(file.fileName.includes("/"), false);
    await writeFile(join(scratch, file.fileName), file.type === "chunk" ? file.code : file.source, { flag: "wx" });
  }
  const before = new Map<string, PropertyDescriptor | undefined>();
  for (const name of ["window", "navigator", "localStorage"]) before.set(name, Object.getOwnPropertyDescriptor(globalThis, name));
  t.after(() => { for (const [name, old] of before) { if (old) Object.defineProperty(globalThis, name, old); else Reflect.deleteProperty(globalThis, name); } });
  for (const language of ["en", "ja"]) {
    for (const [name, value] of Object.entries({ window: { location: { search: "?lang=" + language } }, navigator: { languages: [language], language }, localStorage: { getItem() { return null; }, setItem() {} } })) {
      Object.defineProperty(globalThis, name, { configurable: true, value });
    }
    const fixture = await import(pathToFileURL(join(scratch, "fixture.mjs")).href + "?lang=" + language);
    let calls = 0;
    const onDismiss = () => { calls++; };
    assert.equal(fixture.render(null, onDismiss), "");
    assert.equal(fixture.dismissButton(null, onDismiss), undefined);
    const assertNotice = (html: string) => {
      assert.match(html, /class="terminal-write-notice" role="alert" aria-atomic="true"/u);
      assert.ok(html.includes(language === "ja" ? "該当するキー入力が端末に届かなかった可能性があります。" : "The affected keys may not have reached the terminal."));
      assert.ok(html.includes(language === "ja" ? "端末への入力の警告を閉じる" : "Dismiss terminal write warning"));
      assert.match(html, /<button type="button">[^<]+<\/button>/u);
      assert.doesNotMatch(html, /\b(?:hidden|disabled|inert|tabindex|style)=/u);
      assert.doesNotMatch(html, /<(?:script|img|input|a)\b/iu);
      assert.doesNotMatch(html, /success|delivered|retry|再送|成功|届きました/iu);
    };
    // Even an empty opaque error is pending; only null suppresses a notice.
    assertNotice(fixture.render("", onDismiss));
    const current = { thread: 1, generation: 1 };
    let state = terminalWriteNotice(initialTerminalWriteNotice, { type: "select", identity: current });
    state = terminalWriteNotice(state, { type: "snapshot", identity: current, attachment: { thread: 1, phase: "on", error: details } });
    const html = fixture.render(state.pending, onDismiss);
    assertNotice(html);
    assert.ok(html.includes('  write failed: 日本語\n&lt;script&gt;alert(&quot;keys&quot;)&lt;/script&gt; &amp; &lt;img src=x onerror=&quot;send()&quot;&gt;  '));
    state = terminalWriteNotice(state, { type: "snapshot", identity: current, attachment: { thread: 1, phase: "ended" } });
    assert.equal(fixture.render(state.pending, onDismiss), html, "ending an attachment cannot erase a write warning");
    for (const replacement of [{ thread: 2, generation: 1 }, { thread: 1, generation: 2 }]) {
      const selected = terminalWriteNotice(state, { type: "select", identity: replacement });
      assert.equal(fixture.render(selected.pending, onDismiss), "", "another attachment clears the old warning");
    }
    assert.equal(calls, 0, "rendering never dismisses or performs an operation");
    const dismiss = () => {
      calls++;
      state = terminalWriteNotice(state, { type: "dismiss", identity: current });
    };
    const button = fixture.dismissButton(state.pending, dismiss);
    assert.ok(button);
    assert.equal(button.props.type, "button"); // native keyboard activation, no form submission
    assert.equal(button.props.onClick, dismiss, "the sole action is the caller's dismissal callback");
    button.props.onClick();
    assert.equal(calls, 1);
    assert.equal(fixture.render(state.pending, dismiss), "");
    state = terminalWriteNotice(state, { type: "snapshot", identity: current, attachment: { thread: 1, phase: "ended", error: details } });
    assert.equal(fixture.render(state.pending, dismiss), "", "a repeated snapshot cannot undo dismissal");
  }
  const css = await readFile(join(root, "src/terminalWriteNotice.css"), "utf8");
  assert.match(css, /white-space: pre-wrap/u);
  assert.match(css, /overflow-wrap: anywhere/u);
  assert.match(css, /\.terminal-write-notice button:focus-visible\s*\{\s*outline: 3px solid/u);
  assert.doesNotMatch(css, /display:\s*none|visibility:\s*hidden|opacity:\s*0/u);
});
