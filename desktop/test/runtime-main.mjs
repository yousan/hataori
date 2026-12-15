// Hosted-only Electron proof. Every daemon, session and repository belongs to
// the scratch fixture. This never starts the product LaunchAgent or an agent
// provider, changes login settings, looks up PIDs or uses a live instance.
import * as electron from 'electron';
import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { mkdtemp } from 'node:fs/promises';
import { join, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { NativeTransport } from '../src/transport.mjs';
import { createWindow } from '../src/window.mjs';
import { guiEnvironment } from '../src/lifecycle.mjs';

const { app, protocol } = electron;
let child, window, transport, childDone;
let aborted = false, intentionalExit = false, rejectFatal;
const fatal = new Promise((_, reject) => { rejectFatal = reject; });
const active = () => { if (aborted) throw new Error('Hosted proof already failed'); };
const fail = error => {
  const reason = error instanceof Error ? error : new Error('Unhandled hosted proof failure');
  aborted = true;
  rejectFatal(reason);
  for (const p of pending.values()) p.reject(reason);
  pending.clear();
};
// Electron's default exception dialog cannot be used as a headless failure
// path. All asynchronous failures must reach the bounded owned cleanup below.
process.on('uncaughtException', fail);
process.on('unhandledRejection', fail);
const pending = new Map();
let childLog = '';
// Bounded renderer/transport timeline, printed only when the proof fails. The
// fixture is synthetic, so request paths and page text carry no private data.
const started = Date.now();
const timeline = [];
// The first entries (page load) matter most: keep those, then count the rest.
let dropped = 0;
const note = text => { if (timeline.length < 160) timeline.push(('+' + (Date.now() - started) + 'ms ' + text).slice(0, 400)); else dropped++; };
function observe(contents) {
  contents.on('console-message', (event, ...positional) => {
    const level = event.level ?? positional[0], message = event.message ?? positional[1];
    if (level !== 'info' && level !== 'debug' && level !== 0 && level !== 1) note('console ' + level + ' ' + String(message));
  });
  contents.on('did-start-loading', () => note('did-start-loading'));
  contents.on('dom-ready', () => note('dom-ready'));
  contents.on('did-finish-load', () => note('did-finish-load'));
  contents.on('did-fail-load', (_event, code, description, url) => note('did-fail-load ' + code + ' ' + description + ' ' + url));
  contents.on('preload-error', (_event, _path, error) => note('preload-error ' + String(error?.message ?? error)));
  contents.on('render-process-gone', (_event, details) => note('render-process-gone ' + details?.reason));
  contents.on('unresponsive', () => note('unresponsive'));
  contents.on('responsive', () => note('responsive'));
}
async function traced(request, fetch) {
  const path = request.url.slice(0, 120), at = Date.now();
  try { const response = await fetch(request); note('fetch ' + request.method + ' ' + path + ' ' + response.status + ' headers ' + (Date.now() - at) + 'ms'); return response; }
  catch (error) { note('fetch ' + request.method + ' ' + path + ' refused ' + (Date.now() - at) + 'ms ' + String(error?.message ?? error)); throw error; }
}
async function rendererState() {
  if (!window || window.isDestroyed() || window.webContents.isDestroyed()) return 'renderer: no window';
  const state = window.webContents.executeJavaScript(`(() => {
    const navigation = performance.getEntriesByType('navigation')[0];
    return JSON.stringify({ now: Math.round(performance.now()), readyState: document.readyState, visibility: document.visibilityState, title: document.title,
      domContentLoaded: Math.round(navigation?.domContentLoadedEventEnd ?? -1), load: Math.round(navigation?.loadEventEnd ?? -1),
      scripts: Array.from(document.scripts, s => s.src.slice(0, 120)), root: document.getElementById('root')?.childElementCount ?? null,
      body: (document.body?.innerText ?? '').slice(0, 300), heading: document.querySelector('h1')?.textContent ?? null,
      textarea: document.querySelector('textarea')?.readOnly ?? null,
      resources: performance.getEntriesByType('resource').map(r => [r.name.slice(0, 120), Math.round(r.startTime), Math.round(r.duration), r.responseStatus, r.decodedBodySize]) });
  })()`);
  return 'renderer: ' + await bounded(state, 5000, 'renderer state timed out');
}
// Separates a slow first commit from one that never happens. Diagnostic only:
// the proof has already failed and stays failed.
async function lateHeading() {
  for (let n = 0; n < 200; n++) {
    if (!window || window.isDestroyed()) return 'late heading: no window';
    const heading = await bounded(window.webContents.executeJavaScript(`document.querySelector('h1')?.textContent ?? null`), 2000, 'late heading read timed out');
    if (heading !== null) return 'late heading: ' + JSON.stringify(heading) + ' at +' + (Date.now() - started) + 'ms';
    await new Promise(resolve => setTimeout(resolve, 50));
  }
  return 'late heading: none within a further 10s';
}
async function bounded(promise, milliseconds, message) {
  let timer;
  try { return await Promise.race([promise, new Promise((_, reject) => { timer = setTimeout(() => reject(new Error(message)), milliseconds); })]); }
  finally { clearTimeout(timer); }
}
function awaitEvent(name) {
  active();
  let timer;
  if (pending.has(name)) note('overlapping fixture wait replaced: ' + name);
  return new Promise((resolve, reject) => {
    timer = setTimeout(() => { pending.delete(name); reject(new Error('Fixture event timed out: ' + name)); }, 60000);
    pending.set(name, { resolve(value) { clearTimeout(timer); resolve(value); }, reject(error) { clearTimeout(timer); reject(error); } });
  });
}
async function tell(command, expected) { active(); const next = awaitEvent(expected); child.stdin.write(command + '\n'); const value = await next; active(); return value; }
const proof = name => { active(); console.log('PASS desktop hosted ' + name); };
async function initialize() {
  if (process.platform !== 'darwin' || process.env.GITHUB_ACTIONS !== 'true' || process.env.RUNNER_ENVIRONMENT !== 'github-hosted' || process.env.CI !== 'true') throw new Error('Disposable standard macOS runner required');
  app.enableSandbox();
  // Only this harness creates windows. Retain the handle before loadURL can
  // block, and destroy any late creation after failure rather than adopting it.
  app.on('browser-window-created', (_event, created) => { if (aborted) created.destroy(); else window = created; });
  app.on('web-contents-created', (_event, contents) => observe(contents));
  // How each page file's body ended, after its headers: a failed transfer of
  // the bundle and a bundle that ran but never rendered look alike otherwise.
  app.on('session-created', created => {
    const page = details => { try { return !new URL(details.url).pathname.startsWith('/api/'); } catch { return false; } };
    created.webRequest.onCompleted(details => { if (page(details)) note('completed ' + details.url.slice(0, 120) + ' ' + details.statusCode); });
    created.webRequest.onErrorOccurred(details => note('request failed ' + details.url.slice(0, 120) + ' ' + details.error));
  });
  app.on('window-all-closed', () => {});
  protocol.registerSchemesAsPrivileged([{ scheme: 'hataori-desktop', privileges: { standard: true, secure: true, supportFetchAPI: true, stream: true, corsEnabled: true } }]);
  const scratch = await mkdtemp(join(process.env.RUNNER_TEMP, 'hataori-electron-'));
  active(); app.setPath('userData', scratch); app.setPath('sessionData', scratch);
}
async function run() {
  active();
  const ready = awaitEvent('ready');
  child = spawn(process.env.DESKTOP_FIXTURE_BINARY, ['-test.run=^TestDesktopHostedFixture$', '-test.v', '-test.parallel=1', '-test.timeout=3m'], {
    stdio: ['pipe', 'pipe', 'pipe'], shell: false,
    env: { ...guiEnvironment(), GITHUB_ACTIONS: 'true', RUNNER_ENVIRONMENT: 'github-hosted', HATAORI_DESKTOP_HOSTED_FIXTURE: '1',
      ...Object.fromEntries(['DESKTOP_TRANSPORT_BINARY', 'DESKTOP_PROOF_NEXT_VERSION', 'DESKTOP_NEXT_FIXTURE_BINARY', 'DESKTOP_NEXT_TRANSPORT_BINARY'].map(key => [key, process.env[key]])) },
  });
  let buffer = '';
  child.stdout.setEncoding('utf8');
  child.stdout.on('data', chunk => {
    childLog = (childLog + chunk).slice(-16384);
    if (aborted) return;
    buffer += chunk;
    if (buffer.length > 32768) { fail(new Error('Fixture output limit')); return; }
    let at;
    while ((at = buffer.indexOf('\n')) !== -1) {
      const line = buffer.slice(0, at); buffer = buffer.slice(at + 1);
      if (!line.startsWith('DESKTOP_FIXTURE ')) continue;
      try { const event = JSON.parse(line.slice(16)); pending.get(event.event)?.resolve(event); pending.delete(event.event); }
      catch { fail(new Error('Invalid private fixture event')); }
    }
  });
  child.stderr.on('data', chunk => { childLog = (childLog + chunk).slice(-16384); });
  childDone = new Promise((resolve, reject) => {
    const ended = error => { fail(error); reject(error); };
    child.once('error', () => ended(new Error('Private fixture could not start')));
    child.once('close', code => code === 0 && intentionalExit ? resolve() : ended(new Error('Private fixture ended unexpectedly')));
  });
  childDone.catch(() => {});
  const fixture = await ready;
  active(); console.log('Desktop hosted phase: private fixture ready');
  assert.equal(fixture.binding.Version, 'hataori ' + process.env.DESKTOP_PROOF_VERSION);
  transport = new NativeTransport(process.env.DESKTOP_TRANSPORT_BINARY, fixture.binding);
  const original = await transport.fetch(new Request('hataori-desktop://instance/'));
  const csp = original.headers.get('content-security-policy');
  assert.ok(csp?.includes("default-src 'self'")); assert.ok(!csp.includes('unsafe-eval'));
  assert.match(await original.text(), /\/assets\/index-[\w-]+\.js/u);
  active(); console.log('Desktop hosted phase: private page fetched');
  await app.whenReady();
  active();
  const facade = { fetch: request => traced(request, value => transport.fetch(value)), socket: (...args) => transport.socket(...args), close: () => transport.close(),
    desktop: async request => {
      const at = Date.now(); note('desktop ' + request?.action + ' sent');
      try { const { reply } = await tell('desktop ' + Buffer.from(JSON.stringify(request)).toString('base64'), 'desktop'); note('desktop ' + request?.action + ' replied ' + (Date.now() - at) + 'ms'); return reply; }
      catch (error) { note('desktop ' + request?.action + ' refused ' + (Date.now() - at) + 'ms ' + String(error?.message ?? error)); throw error; }
    } };
  window = await createWindow(electron, facade, join(dirname(fileURLToPath(import.meta.url)), '../src/preload.cjs'));
  active(); console.log('Desktop hosted phase: window loaded');
  const evaluate = async code => { active(); const value = await window.webContents.executeJavaScript(code); active(); return value; };
  const security = await evaluate(`({ origin:location.origin, require:typeof require, process:typeof process, buffer:typeof Buffer, bridge:Object.keys(window.hataoriNative) })`);
  assert.equal(security.origin, 'hataori-desktop://instance');
  for (const name of ['require', 'process', 'buffer']) assert.equal(security[name], 'undefined');
  assert.deepEqual(security.bridge, ['discord', 'desktop', 'onQuit', 'connect']);
  const prefs = window.webContents.getLastWebPreferences();
  assert.equal(prefs.nodeIntegration, false); assert.equal(prefs.contextIsolation, true); assert.equal(prefs.sandbox, true); assert.equal(prefs.webSecurity, true);
  proof('existing-page-csp-and-sandbox');
  try { note(await rendererState()); } catch (error) { note('renderer diagnostic refused: ' + error.message); }
  // This is the actual compiled page and real local request helper/core. Only
  // the agent is the explicitly configured scratch fake; no provider/login.
  // Match display(): present the owned window before observing its first screen.
  window.show(); window.focus();
  let requestReady = false;
  for (let n = 0; n < 100; n++) {
    if (await evaluate(`!!document.querySelector('textarea:not([readonly])')`)) { requestReady = true; break; }
    await new Promise(resolve => setTimeout(resolve, 50));
  }
  assert.equal(await evaluate(`document.querySelector('h1')?.textContent`), 'What would you like help with?');
  assert.equal(requestReady, true, 'First request must become editable within the existing polling budget');
  assert.equal(await evaluate(`!!document.querySelector('input[type="password"], select')`), false);
  await evaluate(`{
    const input=document.querySelector('textarea');
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype,'value').set.call(input,'reply local desktop request finished');
    input.dispatchEvent(new Event('input',{bubbles:true}));
  }`);
  // Let React commit the edit; submit flushes its saved draft before Start.
  await new Promise(resolve => setTimeout(resolve, 100));
  await evaluate(`document.querySelector('form').requestSubmit()`);
  let selected;
  for (let n = 0; n < 150; n++) {
    selected = await evaluate(`fetch('/api/threads').then(r=>r.json()).then(xs=>xs.find(x=>x.scope==='desktop.local'))`);
    const rendered = await evaluate(`Array.from(document.querySelectorAll('form button')).some(button=>button.textContent==='New request')`);
    if (selected?.id && rendered) break;
    await new Promise(resolve => setTimeout(resolve, 50));
  }
  // No metadata read competes with the composer's serial Save/Start IPC.
  const accepted = await evaluate(`window.hataoriNative.desktop({action:'load'})`);
  assert.ok(accepted?.draft?.thread, 'URL-free request accepted');
  assert.equal(accepted.draft.thread, selected?.id);
  assert.equal(accepted.draft.repository, ''); assert.equal(accepted.draft.folder, '');
  let localTask;
  for (let n = 0; n < 150; n++) {
    localTask = await evaluate(`fetch('/api/thread?events=30&thread='+${accepted.draft.thread}).then(r=>r.json())`);
    if (localTask.events?.some(event => event.kind === 'turn_ended')) break;
    await new Promise(resolve => setTimeout(resolve, 50));
  }
  assert.equal(localTask.id, accepted.draft.thread);
  assert.ok(localTask.events?.some(event => event.kind === 'turn_ended'), 'real fake-agent turn finishes');
  proof('local-first-composer-url-free-real-core');
  console.log('Desktop hosted first-screen timeline:\n' + timeline.join('\n'));
  const owner = await evaluate(`fetch('/api/me').then(async r=>({status:r.status,body:await r.json()}))`);
  assert.equal(owner.status, 200); assert.equal(owner.body.way, 'native');
  const threads = await evaluate(`fetch('/api/threads').then(r=>r.json())`);
  assert.ok(threads.some(t => t.id === fixture.thread));
  for (const target of ['https://example.invalid/', 'http://localhost/api/me', 'file:///etc/passwd', '/api/session']) {
    const refused = await evaluate(`fetch(${JSON.stringify(target)}).then(()=>false,()=>true)`); assert.equal(refused, true);
  }
  assert.equal(await evaluate(`window.open('https://example.invalid/') === null`), true);
  await evaluate(`{ const a=document.createElement('a'); a.href='https://example.invalid/'; a.click(); }`);
  await new Promise(resolve => setTimeout(resolve, 100));
  assert.equal(window.webContents.getURL(), 'hataori-desktop://instance/');
  assert.equal(await evaluate(`(()=>{try{window.hataoriNative.connect('/api/session',()=>{});return false;}catch{return true;}})()`), true);
  proof('remote-navigation-and-unexpected-capability-refused');
  // Read an id-bearing SSE record, beyond the server's initial retry prelude,
  // using Chromium fetch, then cancel its producer.
  const first = async (path, after = '') => evaluate(`(async()=>{
    const response=await fetch(${JSON.stringify(path)},{headers:${JSON.stringify({ Accept: 'text/event-stream', ...(after ? { 'Last-Event-ID': after } : {}) })}});
    if(!response.ok) throw Error('stream refused: '+${JSON.stringify(path)}+' '+response.status); const reader=response.body.getReader(); let text='';
    const record=()=>text.split('\\n\\n').slice(0,-1).some(value=>/^id: [^\\n]+$/mu.test(value));
    try { while(!record()) { const part=await reader.read(); if(part.done) throw Error('stream ended before record'); text+=new TextDecoder().decode(part.value); if(text.length>1048576) throw Error('stream limit'); } return text; }
    finally { await reader.cancel(); }
  })()`);
  const events = await first('/api/events'); assert.match(events, /(?:id:|event: caught_up)/u);
  const terminal = await first('/api/terminal?thread=' + fixture.thread);
  const position = /id: ([0-9]+):([^\s]+)/u.exec(terminal); assert.ok(position, 'terminal stream position');
  proof('fetch-event-and-terminal-streams');
  const attach = async session => evaluate(`new Promise(async(resolve,reject)=>{
    let channel; const timer=setTimeout(()=>reject(Error('attach timeout')),15000);
    try { channel=await window.hataoriNative.connect('/api/attach',event=>{
      if(event.type==='open') channel.send(JSON.stringify({thread:${fixture.thread},session:${JSON.stringify(session)}})).catch(reject);
      if(event.type==='message') { const data=JSON.parse(event.data); if(data.attached) channel.send(JSON.stringify({end:true})).catch(reject); if(data.ended||data.refused){clearTimeout(timer);channel.close();resolve(data);} }
      if(event.type==='error'){clearTimeout(timer);reject(Error('attach failed'));}
    }); } catch(error) {clearTimeout(timer);reject(error);}
  })`);
  assert.equal((await attach('browser-token')).refused, 'not signed in');
  assert.equal((await attach('')).ended, 'ended'); proof('private-duplex-first-message-and-close');
  await tell('turn', 'turn');
  const replacement = await tell('restart', 'restarted');
  assert.equal(replacement.binding.Version, 'hataori ' + process.env.DESKTOP_PROOF_NEXT_VERSION);
  assert.notEqual(replacement.binding.Version, fixture.binding.Version);
  assert.equal(replacement.binding.Instance, fixture.binding.Instance);
  transport.close(); transport = new NativeTransport(process.env.DESKTOP_NEXT_TRANSPORT_BINARY, replacement.binding);
  const after = await first('/api/terminal?thread=' + fixture.thread, position[1] + ':' + position[2]);
  const resumed = /id: ([0-9]+):([^\s]+)/u.exec(after); assert.ok(resumed); assert.equal(resumed[2], position[2]); assert.ok(Number(resumed[1]) >= Number(position[1]));
  await tell('finish', 'finished');
  assert.equal((await attach('')).ended, 'ended');
  proof('daemon-only-held-fake-turn-host-and-offset-reconnect');
  proof('cross-version-staged-production-launcher-upgrade');
  await tell('persistent-stop', 'started');
  assert.equal((await attach('')).ended, 'ended');
  proof('persistent-stop-survives-launcher-restart-until-explicit-start');
  transport.close(); window.destroy(); window = null;
  intentionalExit = true;
  child.stdin.end(); await childDone;
  assert.match(childLog, /--- PASS: TestDesktopHostedFixture /u);
  assert.ok(!childLog.includes('--- SKIP:'));
  proof('fixture-graceful-cleanup-no-pid-lookup');
}
async function failed(error) {
  aborted = true;
  console.error('Desktop hosted proof failed:', String(error.stack || error).slice(0, 4096));
  // The fixture uses only synthetic data; emit bounded diagnostic context.
  if (childLog) console.error(childLog);
  const reportedLog = childLog;
  for (const read of [rendererState, lateHeading, rendererState]) {
    try { console.error(await read()); } catch (diagnosticError) { console.error('renderer diagnostic refused: ' + diagnosticError.message); }
  }
  console.error('Desktop hosted timeline:\n' + timeline.join('\n') + (dropped ? '\n(' + dropped + ' later entries dropped)' : ''));
  for (const p of pending.values()) p.reject(new Error('Hosted proof ended'));
  pending.clear(); intentionalExit = true;
  // One broken handle must not prevent the other owned cleanup attempts.
  for (const close of [() => transport?.close(), () => window?.destroy(), () => child?.stdin.end()]) {
    try { close(); } catch { console.error('Hosted owned-handle cleanup refused'); }
  }
  if (childDone) {
    try { await bounded(childDone.catch(() => {}), 30000, 'Fixture child did not join'); }
    catch (joinError) { console.error(joinError.message); }
  }
  if (childLog !== reportedLog) console.error('Fixture cleanup context:', childLog);
  app.exit(1);
}

async function execute() {
  try { await bounded(Promise.race([run(), fatal]), 150000, 'Hosted runtime deadline exceeded'); active(); app.exit(0); }
  catch (error) { await failed(error); }
}

// Electron calls appCodeLoaded only when this entry module finishes evaluating.
// Await pre-ready path/scheme initialization, then release module evaluation;
// awaiting the whole proof here would deadlock its app.whenReady() call.
try {
  await bounded(Promise.race([initialize(), fatal]), 15000, 'Hosted initialization deadline exceeded');
  void execute();
} catch (error) { void failed(error); }
