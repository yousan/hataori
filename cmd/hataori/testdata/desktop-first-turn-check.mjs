// Execute the real driver functions with offline module/process doubles only.
// The sole source adaptation replaces its automatic boot with test exports.
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { EventEmitter } from 'node:events';
import * as vm from 'node:vm';
import * as util from 'node:util';
import * as path from 'node:path';

const source = await readFile(new URL('./desktop-first-turn.mjs', import.meta.url), 'utf8');
// Preserve the initial real capture (producer line 19) beside the capture
// after the parent check grew (line 21); neither is reconstructed from memory.
const captured = await readFile(new URL('./desktop-fixture-failure-1389-current.txt', import.meta.url), 'utf8');
for (const text of [captured, await readFile(new URL('./desktop-fixture-failure-1389.txt', import.meta.url), 'utf8')]) {
  assert.match(text, /--- FAIL: TestDesktopFixtureDiagnostics1389/u);
  assert.match(text, /INJECTED_FIXTURE_FAILURE_1389/u);
}
const freshStdout = process.argv[2] ? await readFile(process.argv[2], 'utf8') : captured;
const freshStderr = process.argv[3] ? await readFile(process.argv[3], 'utf8') : 'fixture stderr before injected failure\n';
const boot = '// Release ESM evaluation before waiting for Electron';
assert.equal(source.split(boot).length, 2);
const code = source.slice(0, source.indexOf(boot)) + '\nexport { initialize, run, finish, firstScreenState };';
async function fixture(kind) {
  const logs = [];
  const process = new EventEmitter();
  Object.assign(process, { platform: 'darwin', getuid: () => 501, env: {
    GITHUB_ACTIONS: 'true', RUNNER_ENVIRONMENT: 'github-hosted', FIRST_LOCAL_MODE: 'ready',
    RUNNER_TEMP: '/private-fixture', HOME: '/private-home', FIRST_LOCAL_BINARY: '/private-bin/test', FIRST_LOCAL_TRANSPORT: '/private-bin/transport',
  }});
  const child = new EventEmitter();
  child.stdout = new EventEmitter(); child.stdout.setEncoding = () => {};
  child.stderr = new EventEmitter(); child.stderr.setEncoding = () => {}; child.stdin = new EventEmitter();
  let endCount = 0;
  child.stdin.end = () => { endCount++; if (kind === 'clean' || kind === 'regression') child.emit('close', 0, null); };
  let exitCode;
  const app = new EventEmitter();
  Object.assign(app, { enableSandbox() {}, commandLine: { appendSwitch() {} }, setPath() {}, exit(code) { exitCode = code; } });
  const context = vm.createContext({ process, console: { log: x => logs.push(x), error: x => logs.push(x) }, Buffer, Error, URL, setTimeout, clearTimeout });
  const modules = {
    electron: { app, protocol: { registerSchemesAsPrivileged() {} } },
    'node:assert/strict': { default: assert },
    'node:child_process': { spawn: () => child },
    'node:fs/promises': { mkdtemp: async () => '/private-fixture/scratch', mkdir: async () => {} },
    'node:path': { join: path.join }, 'node:util': { inspect: util.inspect },
    './src/transport.mjs': { NativeTransport: class {} }, './src/window.mjs': { createWindow() {} },
  };
  const driver = new vm.SourceTextModule(code, { context });
  await driver.link(name => {
    assert.ok(modules[name], name);
    const values = modules[name];
    return new vm.SyntheticModule(Object.keys(values), function () { for (const [key, value] of Object.entries(values)) this.setExport(key, value); }, { context });
  });
  await driver.evaluate();
  await driver.namespace.initialize();
  if (kind === 'boolean-state') {
    const contents = new EventEmitter();
    contents.isDestroyed = () => false;
    contents.executeJavaScript = async code => {
      assert.doesNotMatch(code, /textContent|innerText|innerHTML|location|stack/u);
      // main.tsx sets the title; index.html's is empty. Compared, never returned.
      assert.match(code, /bundleExecuted: document\.title !== ''/u);
      return { documentComplete: true, headingPresent: 'PRIVATE_DRAFT', rootPresent: true, rootHasChildren: true, bundleExecuted: true, unexpected: 'PRIVATE_BINDING' };
    };
    const listeners = {};
    app.emit('session-created', { webRequest: { onCompleted(f) { listeners.completed = f; }, onErrorOccurred(f) { listeners.failed = f; } } });
    // Only the bundle request counts; the document, style sheet and API reads do not.
    listeners.completed({ url: 'hataori-desktop://instance/assets/index-x.css', statusCode: 200 });
    listeners.failed({ url: 'hataori-desktop://instance/api/thread?thread=1', error: 'PRIVATE_ERROR' });
    listeners.failed({ url: 'not a url' });
    let early = JSON.parse(await driver.namespace.firstScreenState());
    assert.equal(early.scriptRequestCompleted, false); assert.equal(early.scriptRequestFailed, false);
    listeners.failed({ url: 'hataori-desktop://instance/assets/index-x.js', error: 'net::ERR_FAILED' });
    early = JSON.parse(await driver.namespace.firstScreenState());
    assert.equal(early.scriptRequestCompleted, false); assert.equal(early.scriptRequestFailed, true);
    listeners.completed({ url: 'hataori-desktop://instance/assets/index-x.js', statusCode: 200 });
    app.emit('web-contents-created', {}, contents);
    contents.emit('dom-ready'); contents.emit('did-finish-load');
    app.emit('browser-window-created', {}, { isDestroyed: () => false, webContents: contents, destroy() {} });
    const state = JSON.parse(await driver.namespace.firstScreenState());
    assert.equal(state.headingPresent, false);
    assert.equal(state.documentComplete, true);
    assert.equal(state.domReady, true);
    assert.equal(state.loadFinished, true);
    assert.equal(state.snapshotRead, true);
    assert.equal(state.bundleExecuted, true);
    assert.equal(state.scriptRequestCompleted, true); assert.equal(state.scriptRequestFailed, true);
    assert.doesNotMatch(JSON.stringify(state), /PRIVATE|ERR_FAILED|instance|assets/u);
    assert.equal(state.unexpected, undefined);
    assert.ok(Object.values(state).every(value => typeof value === 'boolean'));
    contents.executeJavaScript = async () => { throw Error('PRIVATE_DRAFT'); };
    const refused = JSON.parse(await driver.namespace.firstScreenState());
    assert.equal(refused.snapshotRead, false); assert.equal(refused.bundleExecuted, false);
    assert.ok(Object.values(refused).every(value => typeof value === 'boolean'));
    contents.executeJavaScript = async () => ({ headingPresent: true });
  }
  const running = driver.namespace.run();
  running.catch(() => {});
  const stdout = text => child.stdout.emit('data', text);
  const stderr = text => child.stderr.emit('data', text);
  // Split protocol records across chunks to verify they never enter the log.
  stdout('FIRST_LOCAL_'); stdout('1194 {"binding":{"Root":"PRIVATE_BINDING"},"draft":"PRIVATE_DRAFT\u2028PRIVATE_AFTER_SEPARATOR\u2029PRIVATE_LAST"}\n');
  let failure;
  stdout('    echoed: FIRST_LOCAL_1194 {"draft":"PRIVATE_ECHO"}\r\n');
  if (kind === 'clean' || kind === 'regression') {
    stdout('FIRST_LOCAL_CLEANUP_1194: owned-session-closed; launcher-joined\n--- PASS: TestDesktopFirstLocal1194 (0.01s)\n');
  } else if (kind === 'exit' || kind === 'boolean-state') {
    stdout(freshStdout); stderr(freshStderr); stderr('stderr retained separately /private-fixture/scratch/error\n');
    child.emit('close', 17, null);
  } else if (kind === 'stdout-tail' || kind === 'stderr-tail') {
    // Stay below the capture limit, with short lines/chunks that the real
    // protocol reader accepts. Go reports its failure after earlier output.
    const write = kind === 'stdout-tail' ? stdout : stderr;
    for (let i = 0; i < 8; i++) write('fixture context\n'.repeat(700));
    stdout(freshStdout); stderr(freshStderr);
    child.emit('close', 1, null);
  } else if (kind === 'signal') {
    stdout('signal stdout without newline'); stderr('signal stderr without newline');
    child.emit('close', null, 'SIGTERM');
  } else if (kind === 'spawn') {
    child.emit('error', Error('spawn /private-bin/test ENOENT')); child.emit('close', -2, null);
  } else if (kind === 'limit') {
    stderr('bounded stderr\n'); stdout('x'.repeat(140 * 1024)); child.emit('close', 1, null);
  } else if (kind === 'uncaught') {
    process.emit('uncaughtException', Error('uncaught useful detail /private-home/secret')); child.emit('close', 1, null);
  } else if (kind.startsWith('rejection')) {
    const reason = kind === 'rejection-null' ? null : kind === 'rejection-object' ? { detail: 'rejected object detail' } : 'rejected string detail';
    process.emit('unhandledRejection', reason); child.emit('close', 1, null);
  } else if (kind === 'hostile-error') {
    const error = Error('hidden by throwing stack');
    Object.defineProperty(error, 'stack', { get() { throw Error('formatter refused'); } });
    process.emit('uncaughtException', error); child.emit('close', 1, null);
  } else if (kind === 'hostile-proxy') {
    process.emit('unhandledRejection', new Proxy({}, { getPrototypeOf() { throw Error('prototype refused'); } })); child.emit('close', 1, null);
  } else if (kind === 'stderr-limit') {
    stderr('x'.repeat(140 * 1024)); child.emit('close', 1, null);
  } else if (kind === 'assertion' || kind === 'assertion-public') {
    let error;
    try {
      if (kind === 'assertion') assert.deepEqual({text:'PRIVATE_ACTUAL', ended:1}, {text:'PRIVATE_EXPECTED', ended:1, nested:{text:'PRIVATE_EXPECTED'}});
      else assert.equal(undefined, 'What would you like help with?');
    } catch (caught) { error = caught; }
    process.emit('uncaughtException', error); child.emit('close', 1, null);
  } else if (kind === 'long-error' || kind === 'long-rejection') {
    const reason = 'long useful reason ' + 'x'.repeat(400 * 1024);
    for (let i = 0; i < 4; i++) process.emit(kind === 'long-error' ? 'uncaughtException' : 'unhandledRejection', kind === 'long-error' ? Error(reason) : reason);
    stdout(freshStdout); stderr(freshStderr);
    child.emit('close', 1, null);
  } else if (kind === 'input') {
    child.stdin.emit('error', Error('input useful EPIPE')); child.emit('close', 1, null);
  }
  if (kind !== 'clean' && kind !== 'regression') { try { await running; } catch (error) { failure = error; } }
  if (kind === 'regression') failure = Error('EXPECTED_UNTAKEABLE_READY_STILL_CREATING');
  await driver.namespace.finish(failure);
  await running.catch(() => {});
  const log = logs.join('\n');
  assert.equal(endCount, 1, 'owned stdin cleanup is preserved');
  assert.equal(exitCode, kind === 'clean' ? 0 : kind === 'regression' ? 1 : 2);
  assert.doesNotMatch(log, /PRIVATE_BINDING|PRIVATE_DRAFT|PRIVATE_ECHO|PRIVATE_ACTUAL|PRIVATE_EXPECTED|PRIVATE_AFTER_SEPARATOR|PRIVATE_LAST|\/private-fixture|\/private-home|\/private-bin/u);
  if (kind === 'clean' || kind === 'regression') assert.match(log, /PASS first-local-1194 owned-cleanup-joined; named-Go-test-PASS; no-skip/u);
  else {
    assert.match(log, /Private fixture stdout:/u); assert.match(log, /Private fixture stderr:/u);
    assert.doesNotMatch(log, /PASS first-local-1194 owned-cleanup-joined/u);
  }
  return log;
}
for (const kind of ['exit', 'boolean-state', 'stdout-tail', 'stderr-tail', 'signal', 'spawn', 'limit', 'uncaught', 'rejection', 'rejection-null', 'rejection-object', 'input', 'long-error', 'long-rejection', 'assertion', 'assertion-public', 'hostile-error', 'hostile-proxy', 'stderr-limit', 'regression', 'clean']) {
  const log = await fixture(kind);
  if (kind === 'exit' || kind === 'boolean-state') {
    assert.match(log, /exit code=17; signal=none/u);
    assert.match(log, /--- FAIL: TestDesktopFixtureDiagnostics1389/u);
    assert.match(log, /INJECTED_FIXTURE_FAILURE_1389/u);
    assert.match(log, /fixture stdout before injected failure/u);
    assert.match(log, /fixture stderr before injected failure/u);
    assert.match(log, /stderr retained separately/u);
    // Existing verbose Go CI logs contain the intentionally failed fixture text.
    console.log(log);
  }
  if (kind === 'signal') { assert.match(log, /exit code=null; signal=SIGTERM/u); assert.match(log, /signal stdout without newline/u); assert.match(log, /signal stderr without newline/u); }
  if (kind.endsWith('-tail')) {
    assert.ok(Buffer.byteLength(log) < 257 * 1024);
    assert.match(log, /fixture context/u);
    assert.match(log, /INJECTED_FIXTURE_FAILURE_1389/u);
    assert.match(log, /--- FAIL: TestDesktopFixtureDiagnostics1389/u);
    assert.match(log, /fixture stderr before injected failure/u);
  }
  if (kind === 'boolean-state') { assert.match(log, /First-local boolean failure snapshot:/u); assert.match(log, /"headingPresent":true/u); }
  if (kind === 'spawn') assert.match(log, /spawn .* ENOENT/u);
  if (kind === 'limit') { assert.match(log, /Private fixture output limit/u); assert.ok(log.length < 140 * 1024); assert.match(log, /bounded stderr/u); }
  if (kind === 'uncaught') assert.match(log, /uncaught useful detail/u);
  if (kind === 'rejection') assert.match(log, /rejected string detail/u);
  if (kind === 'rejection-null') assert.match(log, /Unhandled private proof failure: null/u);
  if (kind === 'rejection-object') assert.match(log, /rejected object detail/u);
  if (kind.startsWith('long-')) {
    assert.ok(Buffer.byteLength(log) < 257 * 1024);
    assert.match(log, /long useful reason/u);
    assert.match(log, /Private proof diagnostic log limit/u);
    assert.match(log, /exit code=1; signal=none/u);
    assert.match(log, /INJECTED_FIXTURE_FAILURE_1389/u);
    assert.match(log, /fixture stdout before injected failure/u);
    assert.match(log, /fixture stderr before injected failure/u);
  }
  if (kind.startsWith('hostile-')) assert.match(log, /unformattable private proof error/u);
  if (kind === 'stderr-limit') { assert.match(log, /Private fixture output limit/u); assert.ok(Buffer.byteLength(log) < 140*1024); }
  if (kind === 'clean' || kind === 'regression') assert.doesNotMatch(log, /Private fixture stdout:/u);
  if (kind === 'assertion') {
    assert.match(log, /AssertionError: Expected values to be strictly deep-equal:/u);
    assert.match(log, /Assertion at driver line \d+ \(deepStrictEqual\): expected \{ text: \[string omitted: 16 chars\], ended: 1, nested: \[object omitted\] \}; actual \{ text: \[string omitted: 14 chars\], ended: 1 \}/u);
  }
  if (kind === 'assertion-public') assert.match(log, /AssertionError: Expected values to be strictly equal:\n {2}Assertion at driver line \d+ \(strictEqual\): expected "What would you like help with\?"; actual undefined/u);
  if (kind === 'regression') assert.match(log, /^EXPECTED_UNTAKEABLE_READY_STILL_CREATING$/mu);
  if (kind === 'input') assert.match(log, /input useful EPIPE/u);
  console.log('PASS offline fixture-driver ' + kind);
}
