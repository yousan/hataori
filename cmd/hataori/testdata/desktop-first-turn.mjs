// Hosted-only first-screen proof. All windows, processes, roots and fake-agent
// receipts belong to this disposable run; no login or OS service is exercised.
import * as electron from 'electron';
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { mkdtemp, mkdir } from 'node:fs/promises';
import { join } from 'node:path';
import { inspect } from 'node:util';
import { NativeTransport } from './src/transport.mjs';
import { createWindow } from './src/window.mjs';

const { app, protocol } = electron;
const mode = process.env.FIRST_LOCAL_MODE;
if (process.platform !== 'darwin' || process.getuid() === 0 || process.env.GITHUB_ACTIONS !== 'true' || process.env.RUNNER_ENVIRONMENT !== 'github-hosted' || !['ready', 'blocked'].includes(mode)) throw Error('Disposable ordinary-user macOS proof required');
let child, childDone, window, transport, scratch, ending = false, aborted = false, fatalReject, fatalError;
let diagnosticBytes = 0, errorBytes = 0;
let childLog = '', childStderr = '', outputRefused = false, childExit;
// Only the isolated fake fixture's bounded diagnostics may reach the CI log.
// Protocol records contain private bindings/drafts and are never printed.
// Strings an assertion may print: fixed page text and states this driver
// compares against. Any other string (draft, path, binding) is omitted.
const publicStrings = new Set(['What would you like help with?', 'hataori-desktop://instance', 'undefined', 'object', 'function', 'failed', 'creating', 'ready', 'blocked', '']);
// A plain object from any realm (the page's results come from another one).
function plain(value) { const proto = Object.getPrototypeOf(value); return proto === null || Object.getPrototypeOf(proto) === null; }
function publicValue(value, nested = false) {
  if (value === null || ['undefined', 'boolean', 'number', 'bigint'].includes(typeof value)) return String(value);
  if (typeof value === 'string') return publicStrings.has(value) ? JSON.stringify(value) : `[string omitted: ${value.length} chars]`;
  if (nested || typeof value !== 'object' || Array.isArray(value) || !plain(value)) return `[${Array.isArray(value) ? 'array' : typeof value} omitted]`;
  const keys = Object.keys(value);
  if (keys.length > 16 || !keys.every(key => /^[A-Za-z_][A-Za-z0-9_]{0,31}$/u.test(key))) return '[object omitted]';
  return '{ ' + keys.map(key => key + ': ' + publicValue(value[key], true)).join(', ') + ' }';
}
// The failed assertion's driver line, operator and values, without its diff.
function assertionSummary(error) {
  try {
    const frame = String(error.stack).split('\n').find(line => /^\s+at /u.test(line)) || '';
    const line = /:(\d+):\d+\)?$/u.exec(frame)?.[1] || 'unknown';
    return `\nAssertion at driver line ${line} (${String(error.operator)}): expected ${publicValue(error.expected)}; actual ${publicValue(error.actual)}`;
  } catch { return '\n[unformattable assertion values]'; }
}
function diagnostic(value) {
  try {
    let text = typeof value === 'string' ? value : value instanceof Error ? value.stack || value.message : inspect(value, { depth: 2, maxStringLength: 4096, maxArrayLength: 32, customInspect: false, getters: false });
    // Assertion diffs can contain a private draft/object. Keep their headline
    // and only the values publicValue lets through.
    if (value instanceof Error && value.name === 'AssertionError') text = 'AssertionError: ' + value.message.split('\n')[0] + assertionSummary(value);
    text = text.split('\n').map(line => line.includes('FIRST_LOCAL_1194 ') ? line.slice(0, line.indexOf('FIRST_LOCAL_1194 ')) + '[private fixture protocol omitted]' : line).join('\n');
    for (const path of [scratch, process.env.RUNNER_TEMP, process.env.FIRST_LOCAL_BINARY, process.env.FIRST_LOCAL_TRANSPORT, process.env.HOME].filter(Boolean).sort((a, b) => b.length - a.length)) text = text.split(path).join('[private path]');
    return text;
  } catch { return '[unformattable private proof error]'; }
}
function report(label, value, fixture = false) {
  try {
    // Reserve separate 64 KiB slots for status, stdout and stderr. Repeated
    // errors share the remaining slot and cannot suppress the fixture summary.
    const budget = fixture ? 64 * 1024 : Math.max(0, 64 * 1024 - errorBytes);
    const remaining = Math.min(budget, Math.max(0, 256 * 1024 - diagnosticBytes));
    if (!remaining) return;
    const bytes = Buffer.from(label + ': ' + diagnostic(value).replaceAll('\n', '\n  '));
    let output = bytes.subarray(0, remaining);
    const marker = Buffer.from('\n  [private proof diagnostic truncated]\n');
    if (bytes.length > remaining && remaining > marker.length) {
      // Go writes t.Fatal/FAIL at the end; preserve both the heading/context
      // and the failure tail when a diagnostic exceeds its reserved slot.
      const half = Math.floor((remaining - marker.length) / 2);
      output = Buffer.concat([bytes.subarray(0, half), marker, bytes.subarray(bytes.length - half)]);
    }
    console.error(output.toString('utf8'));
    diagnosticBytes += Math.min(bytes.length, remaining);
    if (!fixture) errorBytes += Math.min(bytes.length, remaining);
    if (bytes.length > remaining) console.error('Private proof diagnostic log limit');
  } catch { /* Reporting must never interrupt owned cleanup. */ }
}
function expectedRegression(error) {
  try { return error?.message === 'EXPECTED_UNTAKEABLE_READY_STILL_CREATING'; } catch { return false; }
}
// Fixed-schema evidence only: no text, URLs, exception values or stack data.
// Cumulative lifecycle flags do not establish which assertion failed.
const firstScreenStages = { contentsCreated: false, loadStarted: false, domReady: false, loadFinished: false, loadFailed: false, preloadFailed: false, rendererGone: false, scriptRequestCompleted: false, scriptRequestFailed: false };
// The page bundle is one /assets/*.js file. Whether its response body reached
// the renderer whole separates a failed transfer from a bundle that ran but
// never rendered. Only the outcome is kept: no URL, status or error text.
function observeFirstScreenSession(session) {
  const script = details => { try { const url = new URL(details.url); return url.pathname.startsWith('/assets/') && url.pathname.endsWith('.js'); } catch { return false; } };
  try {
    session.webRequest.onCompleted(details => { if (script(details)) firstScreenStages.scriptRequestCompleted = true; });
    session.webRequest.onErrorOccurred(details => { if (script(details)) firstScreenStages.scriptRequestFailed = true; });
  } catch { /* Missing observation stays false; it never fails the proof. */ }
}
function observeFirstScreen(contents) {
  firstScreenStages.contentsCreated = true;
  for (const [event, key] of [['did-start-loading', 'loadStarted'], ['dom-ready', 'domReady'], ['did-finish-load', 'loadFinished'], ['did-fail-load', 'loadFailed'], ['preload-error', 'preloadFailed'], ['render-process-gone', 'rendererGone']]) contents.on(event, () => { firstScreenStages[key] = true; });
}
async function firstScreenState() {
  const state = { ...firstScreenStages, windowAvailable: false, snapshotRead: false, documentLoading: false, documentInteractive: false, documentComplete: false, headingPresent: false, editableTextareaPresent: false, rootPresent: false, rootHasChildren: false, bundleExecuted: false };
  try {
    state.windowAvailable = !!window && !window.isDestroyed() && !window.webContents.isDestroyed();
    if (state.windowAvailable) {
      const snapshot = await cleanupBounded(window.webContents.executeJavaScript(`(() => {
        const root = document.getElementById('root');
        return { documentLoading: document.readyState === 'loading', documentInteractive: document.readyState === 'interactive', documentComplete: document.readyState === 'complete', headingPresent: !!document.querySelector('h1'), editableTextareaPresent: !!document.querySelector('textarea:not([readonly])'), rootPresent: !!root, rootHasChildren: !!root?.firstElementChild, bundleExecuted: document.title !== '' };
      })()`), 2000);
      // Never serialize the returned object: accept only explicit boolean keys.
      for (const key of ['documentLoading', 'documentInteractive', 'documentComplete', 'headingPresent', 'editableTextareaPresent', 'rootPresent', 'rootHasChildren', 'bundleExecuted']) state[key] = snapshot?.[key] === true;
      state.snapshotRead = true;
    }
  } catch { /* Missing state is evidence, never a reason to skip cleanup. */ }
  return JSON.stringify(state);
}
const pending = new Map();
const fatal = new Promise((_, reject) => { fatalReject = reject; });
fatal.catch(() => {});
function fail(error) { error = Error(diagnostic(error)); fatalError ||= error; aborted = true; fatalReject(error); for (const p of pending.values()) p.reject(error); pending.clear(); }
function active() { if (aborted) throw Error('Private proof already ended'); }
process.on('uncaughtException', error => { report('Uncaught private proof failure', error); fail(error); });
process.on('unhandledRejection', error => { report('Unhandled private proof failure', error); fail(error); });
const delay = ms => new Promise(resolve => setTimeout(resolve, ms));
async function bounded(promise, ms, message) {
  let timer;
  try { return await Promise.race([promise, fatal, new Promise((_, reject) => { timer = setTimeout(() => reject(Error(message)), ms); })]); }
  finally { clearTimeout(timer); }
}
async function cleanupBounded(promise, ms) {
  let timer;
  try { return await Promise.race([promise, new Promise((_, reject) => { timer = setTimeout(() => reject(Error('Owned cleanup deadline')), ms); })]); }
  finally { clearTimeout(timer); }
}
function event(name) {
  active();
  if (pending.has(name)) throw Error('Overlapping private fixture request');
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => { pending.delete(name); reject(Error('Private fixture response timeout')); }, 45000);
    pending.set(name, { resolve(value) { clearTimeout(timer); resolve(value); }, reject(error) { clearTimeout(timer); reject(error); } });
  });
}
async function tell(command, name) { active(); const next = event(name); child.stdin.write(command + '\n'); const value = await next; active(); return value; }
async function initialize() {
  app.enableSandbox();
  app.commandLine.appendSwitch('lang', 'en-US');
  app.on('web-contents-created', (_event, contents) => observeFirstScreen(contents));
  app.on('session-created', created => observeFirstScreenSession(created));
  app.on('window-all-closed', () => {});
  app.on('browser-window-created', (_event, created) => { if (aborted) created.destroy(); else window = created; });
  protocol.registerSchemesAsPrivileged([{ scheme: 'hataori-desktop', privileges: { standard: true, secure: true, supportFetchAPI: true, stream: true, corsEnabled: true } }]);
  scratch = await mkdtemp(join(process.env.RUNNER_TEMP, 'first-local-1194-')); active();
  for (const name of ['home', 'tmp', 'profile']) { await mkdir(join(scratch, name), { mode: 0o700 }); active(); }
  app.setPath('userData', join(scratch, 'profile')); app.setPath('sessionData', join(scratch, 'profile'));
}
async function run() {
  active();
  const ready = event('ready');
  // The fake's Record feature records its environment: use this allowlist,
  // never the runner token, user home, SSH agent or provider environment.
  child = spawn(process.env.FIRST_LOCAL_BINARY, ['-test.run=^TestDesktopFirstLocal1194$', '-test.v', '-test.parallel=1', '-test.timeout=4m'], {
    shell: false, stdio: ['pipe', 'pipe', 'pipe'],
    env: { PATH: '/usr/bin:/bin:/usr/sbin:/sbin', HOME: join(scratch, 'home'), TMPDIR: join(scratch, 'tmp'), LANG: 'en_US.UTF-8', LC_ALL: 'en_US.UTF-8',
      GITHUB_ACTIONS: 'true', RUNNER_ENVIRONMENT: 'github-hosted', HATAORI_FIRST_LOCAL_1194: '1', FIRST_LOCAL_MODE: mode, FIRST_LOCAL_TRANSPORT: process.env.FIRST_LOCAL_TRANSPORT },
  });
  let buffer = '', bytes = 0;
  child.stdout.setEncoding('utf8');
  child.stdout.on('data', part => {
    if (outputRefused) return;
    const remaining = Math.max(0, 128 * 1024 - bytes);
    childLog += Buffer.from(part).subarray(0, remaining).toString('utf8');
    bytes += Buffer.byteLength(part);
    if (bytes > 128 * 1024 || buffer.length + part.length > 32768) { outputRefused = true; buffer = ''; fail(Error('Private fixture output limit')); return; }
    buffer += part;
    let at;
    while ((at = buffer.indexOf('\n')) >= 0) {
      const line = buffer.slice(0, at); buffer = buffer.slice(at + 1);
      if (aborted || !line.startsWith('FIRST_LOCAL_1194 ')) continue;
      try { const value = JSON.parse(line.slice(17)); pending.get(value.event)?.resolve(value); pending.delete(value.event); }
      catch { fail(Error('Invalid private fixture message')); }
    }
  });
  child.stderr.setEncoding('utf8');
  child.stderr.on('data', part => {
    if (outputRefused) return;
    const remaining = Math.max(0, 128 * 1024 - bytes);
    childStderr += Buffer.from(part).subarray(0, remaining).toString('utf8');
    bytes += Buffer.byteLength(part);
    if (bytes > 128 * 1024) { outputRefused = true; fail(Error('Private fixture output limit')); }
  });
  child.stdin.on('error', error => { report('Private fixture input refused', error); fail(error); });
  childDone = new Promise((resolve, reject) => {
    child.once('error', error => { report('Private fixture spawn refused', error); fail(error); reject(error); });
    child.once('close', (code, signal) => {
      childExit = `exit code=${code}; signal=${signal || 'none'}`;
      if (code === 0 && ending) resolve();
      else { const error = Error('Private fixture ended before owned cleanup: ' + childExit); fail(error); reject(error); }
    });
  });
  childDone.catch(() => {});
  const initial = await ready; active();
  assert.equal(initial.fresh_default, true); assert.equal(initial.prior_threads, 0); assert.equal(initial.fake_adapter_injection, true);
  transport = new NativeTransport(process.env.FIRST_LOCAL_TRANSPORT, initial.binding);
  const facade = { fetch: request => transport.fetch(request), socket: (...args) => transport.socket(...args), close: () => transport.close(),
    desktop: async value => (await tell('desktop ' + Buffer.from(JSON.stringify(value)).toString('base64'), 'desktop')).reply };
  await app.whenReady(); active();
  const open = async () => { active(); await createWindow(electron, facade, join(import.meta.dirname, 'src/preload.cjs')); active(); };
  await open();
  const evaluate = async code => { active(); const value = await window.webContents.executeJavaScript(code); active(); return value; };
  const prefs = window.webContents.getLastWebPreferences();
  assert.equal(prefs.nodeIntegration, false); assert.equal(prefs.sandbox, true); assert.equal(prefs.contextIsolation, true);
  assert.deepEqual(await evaluate(`({node:typeof require,process:typeof process,origin:location.origin})`), { node: 'undefined', process: 'undefined', origin: 'hataori-desktop://instance' });
  for (let i = 0; i < 200 && !(await evaluate(`!!document.querySelector('textarea:not([readonly])')`)); i++) await delay(50);
  assert.equal(await evaluate(`!!document.querySelector('textarea:not([readonly])')`), true, 'first screen must show an editable request box');
  assert.equal(await evaluate(`document.querySelector('h1')?.textContent`), 'What would you like help with?');
  assert.equal(await evaluate(`!!document.querySelector('input,select,[data-work-summary]')`), false);
  const text = mode === 'ready' ? 'reply first local request completed' : 'reply retained local request';
  await evaluate(`{const input=document.querySelector('textarea');Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype,'value').set.call(input,${JSON.stringify(text)});input.dispatchEvent(new Event('input',{bubbles:true}));}`);
  await delay(100);
  await evaluate(`document.querySelector('form').requestSubmit()`);
  let draft;
  for (let i = 0; i < 200; i++) {
    if (await evaluate(`Array.from(document.querySelectorAll('form button')).some(x=>x.textContent==='New request')`)) {
      draft = (await evaluate(`window.hataoriNative.desktop({action:'load'})`)).draft;
      if (draft?.thread) break;
    }
    await delay(50);
  }
  assert.ok(draft?.thread); assert.equal(draft.text, text); assert.equal(draft.repository, ''); assert.equal(draft.folder, '');
  let detail;
  for (let i = 0; i < (mode === 'ready' ? 200 : 1700); i++) {
    detail = await evaluate(`fetch('/api/thread?events=64&thread='+${draft.thread}).then(r=>{if(!r.ok)throw Error('task read refused');return r.json()})`);
    if (mode === 'ready' ? detail.events?.some(x => x.kind === 'turn_ended') : detail.failed_start) break;
    await delay(50);
  }
  assert.equal(detail.id, draft.thread);
  if (mode === 'ready') {
    assert.equal(detail.events.filter(x => x.kind === 'turn_ended').length, 1, 'first-screen turn must actually finish');
    const before = await tell('verify', 'verified');
    assert.equal(before.agent_inputs, 1); assert.equal(before.thread, draft.thread);
    assert.deepEqual(before.counts, { threads: 1, inputs: 1, turns: 1, ended: 1, outbox: 0 });
    await transport.close(); active(); window.destroy(); window = undefined;
    const restarted = await tell('restart', 'restarted');
    transport = new NativeTransport(process.env.FIRST_LOCAL_TRANSPORT, restarted.binding);
    await open();
    for (let i = 0; i < 200 && !(await evaluate(`document.querySelector('textarea')?.value===${JSON.stringify(text)} && document.querySelector('textarea').readOnly`)); i++) await delay(50);
    assert.equal(await evaluate(`document.querySelector('textarea')?.value===${JSON.stringify(text)} && document.querySelector('textarea').readOnly`), true, 'reopened screen must show the retained request read-only');
    const reopened = await evaluate(`window.hataoriNative.desktop({action:'load'})`);
    assert.deepEqual(reopened.draft, draft);
    const after = await tell('verify', 'verified');
    assert.equal(after.agent_inputs, 1); assert.equal(after.attempt, before.attempt); assert.deepEqual(after.counts, before.counts);
    assert.equal(after.request_sha256, before.request_sha256);
    console.log('PASS first-local-1194 completed-turn; exact-input-once; fresh-default; retained-restart; bounded-restart-counters-unchanged');
    console.log('EVENTS first-local-1194 ' + JSON.stringify(after.events));
  } else {
    if (!detail.failed_start && detail.state === 'creating') throw Error('EXPECTED_UNTAKEABLE_READY_STILL_CREATING');
    assert.ok(detail.failed_start, 'untakeable ready report must fail visibly');
    assert.equal(detail.state, 'failed'); assert.equal(detail.failed_start.text, text);
    assert.ok(detail.failed_start.detail.includes('could not read or accept the session startup reports'));
    assert.equal(detail.failed_start.detail.includes(initial.binding.Root), false);
    let reason;
    for (let i = 0; i < 200; i++) { reason = await evaluate(`document.querySelector('[data-failed-start] [data-field="why"] dd')?.textContent`); if (reason) break; await delay(50); }
    assert.ok(reason?.includes('not ready in time'), 'normal failed-start view must show its reason');
    const retained = await tell('verify', 'verified');
    assert.equal(retained.agent_inputs, 0); assert.equal(retained.thread, draft.thread);
    assert.deepEqual(retained.counts, { threads: 1, inputs: 0, turns: 0, ended: 0, outbox: 0 });
    console.log('PASS first-local-1194 untakeable-ready-visible-reason; draft-workspace-retained; input-not-replayed');
    console.log('EVENTS first-local-1194 ' + JSON.stringify(retained.events));
  }
}
async function finish(error) {
  aborted = true;
  let code = error ? 1 : 0;
  ending = true;
  const screenState = error && !expectedRegression(error) ? await firstScreenState() : undefined;
  for (const p of pending.values()) p.reject(Error('Private proof cleanup')); pending.clear();
  let clean = true;
  for (const close of [() => transport?.close(), () => window?.destroy(), () => child?.stdin.end()]) {
    try { await cleanupBounded(Promise.resolve(close()), 10000); } catch (error) { clean = false; report('Owned cleanup failed', error); }
  }
  if (childDone) {
    try { await cleanupBounded(childDone, 35000); } catch (error) { clean = false; report('Owned cleanup failed', error); }
  }
  if (fatalError || !childDone || outputRefused || !childLog.includes('FIRST_LOCAL_CLEANUP_1194: owned-session-closed; launcher-joined') || !/--- PASS: TestDesktopFirstLocal1194 /u.test(childLog) || childLog.includes('--- SKIP:')) clean = false;
  if (clean) console.log('PASS first-local-1194 owned-cleanup-joined; named-Go-test-PASS; no-skip');
  else { code = 2; console.error('First-screen owned cleanup or named Go test refused'); }
  if ((error && !expectedRegression(error)) || !clean) {
    report('Private fixture status', (childExit || 'no close status received') + (screenState ? '\nFirst-local boolean failure snapshot: ' + screenState : ''), true);
    report('Private fixture stdout', childLog, true);
    report('Private fixture stderr', childStderr, true);
    if (fatalError) report('Private fixture failure', fatalError);
  }
  // The expected regression marker is valid only after successful cleanup.
  if (error) {
    if (expectedRegression(error) && clean) console.error(error.message);
    else report('First-screen proof failed', error);
  }
  app.exit(code);
}
async function execute() {
  try { await bounded(run(), 150000, 'First-screen proof deadline'); active(); await finish(); }
  catch (error) { await finish(error); }
}
// Release ESM evaluation before waiting for Electron's appCodeLoaded/ready.
try { await bounded(initialize(), 15000, 'First-screen initialization deadline'); void execute(); }
catch (error) { void finish(error); }
