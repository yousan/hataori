import { after, before, test } from "node:test";
import assert from "node:assert/strict";
import { execFile } from "node:child_process";
import { access, mkdtemp, readFile, rm } from "node:fs/promises";
import { createServer } from "node:http";
import { tmpdir } from "node:os";
import { delimiter, join, resolve, sep } from "node:path";
import { promisify } from "node:util";
import { build } from "vite";
import react from "@vitejs/plugin-react";

const exec = promisify(execFile);
let scratch: string;
let origin: string;
let chrome: string;
const server = createServer(async (req, res) => {
  if (req.url?.startsWith("/?")) {
    res.setHeader("Content-Type", "text/html; charset=utf-8");
    res.end('<!doctype html><meta charset="utf-8"><link rel="stylesheet" href="/fixture.css"><div id="root"></div><pre id="result" data-status="pending"></pre><script type="module" src="/fixture.js"></script>');
    return;
  }
  // Only the built fixture's own files can be served; no service is running.
  const path = resolve(scratch, "." + new URL(req.url!, "http://localhost").pathname);
  if (!path.startsWith(scratch + sep) || req.method !== "GET") {
    res.writeHead(404).end();
    return;
  }
  try {
    res.setHeader("Content-Type", path.endsWith(".css") ? "text/css" : "text/javascript");
    res.end(await readFile(path));
  } catch {
    res.writeHead(404).end();
  }
});

// Match the dashboard Go browser harness: an explicit override, PATH Chrome,
// then macOS app locations. Missing Chrome fails rather than proving nothing.
async function chromePath() {
  if (process.env.HATAORI_TEST_CHROME) return process.env.HATAORI_TEST_CHROME;
  const names = ["google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "chrome"];
  const candidates = (process.env.PATH ?? "").split(delimiter).flatMap(dir => names.map(name => join(dir, name)));
  if (process.platform === "darwin") candidates.push(
    "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
    "/Applications/Chromium.app/Contents/MacOS/Chromium",
  );
  for (const path of candidates) {
    try { await access(path); return path; } catch { /* Try the next installed browser. */ }
  }
  throw new Error("no Chrome or Chromium; set HATAORI_TEST_CHROME");
}

before(async () => {
  chrome = await chromePath();
  scratch = await mkdtemp(join(tmpdir(), "hataori-write-notice-browser-"));
  await build({ root: resolve(import.meta.dirname, ".."), configFile: false,
    plugins: [react()], logLevel: "silent", build: { outDir: scratch, emptyOutDir: false, cssCodeSplit: false,
      rollupOptions: { input: join(import.meta.dirname, "terminal-write-notice-browser.fixture.tsx"),
        output: { entryFileNames: "fixture.js", assetFileNames: "fixture.[ext]", inlineDynamicImports: true } } } });
  await new Promise<void>(ok => server.listen(0, "127.0.0.1", ok));
  const address = server.address();
  assert.ok(address && typeof address !== "string");
  origin = `http://127.0.0.1:${address.port}`;
});

after(async () => {
  if (server.listening) await new Promise<void>((ok, fail) => server.close(error => error ? fail(error) : ok()));
  if (scratch) await rm(scratch, { recursive: true, force: true });
});

for (const language of ["en", "ja"]) {
  for (const scenario of ["retention", "dismissal", "identity", "frames"]) {
    test(`mounted write notice ${scenario} (${language})`, { timeout: 45_000 }, async () => {
      const profile = await mkdtemp(join(tmpdir(), "hataori-write-notice-chrome-"));
      try {
        const { stdout } = await exec(chrome, [
          "--headless=new", "--no-sandbox", "--disable-gpu", "--disable-dev-shm-usage",
          "--no-first-run", "--no-default-browser-check", "--disable-background-networking", "--disable-extensions",
          "--use-mock-keychain", "--password-store=basic", "--user-data-dir=" + profile,
          "--dump-dom", "--virtual-time-budget=5000", `${origin}/?lang=${language}&scenario=${scenario}`,
        ], { timeout: 30_000, maxBuffer: 1024 * 1024 });
        assert.match(stdout, /id="result" data-status="passed"/u, stdout);
        assert.match(stdout, /id="result"[^>]*data-transport-requests="0"/u, stdout);
        assert.match(stdout, /mounted assertions passed/u);
      } finally {
        await rm(profile, { recursive: true, force: true, maxRetries: 20, retryDelay: 100 });
      }
    });
  }
}
