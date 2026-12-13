import assert from 'node:assert/strict';
import { test } from 'node:test';
import { readFile } from 'node:fs/promises';
import { EventEmitter } from 'node:events';
import vm from 'node:vm';
import { createWindow } from '../src/window.mjs';

// Execute the driver's actual released boundary, not a second implementation.
// The renderer below is synthetic: load completion precedes its first commit,
// and it permits that commit only after the window is presented. This tests
// the missing display-order contract, not a capture/reproduction of macOS.
const driver = await readFile(new URL('./runtime-main.mjs', import.meta.url), 'utf8');
const begin = driver.indexOf('  // This is the actual compiled page');
const end = driver.indexOf('  await evaluate(`{', begin);
assert.ok(begin >= 0 && end > begin);
const firstScreen = new vm.Script(`(async () => { ${driver.slice(begin, end)} })()`);
const prompt = 'What would you like help with?';

async function fixture({ heading = prompt, editable = true, login = false, displayFailure, commitAt = 0 } = {}) {
  const calls = [];
  let visible = false, focused = false, loaded = false, committed = false, elapsed = 0, polls = 0;
  const session = Object.assign(new EventEmitter(), {
    setPermissionRequestHandler() {}, setPermissionCheckHandler() {}, setDevicePermissionHandler() {},
    webRequest: { onBeforeRequest() {} }, protocol: { async handle() {} },
  });
  class Window extends EventEmitter {
    constructor(options) {
      super();
      assert.equal(options.show, false); // The production factory starts hidden.
      this.webContents = Object.assign(new EventEmitter(), {
        mainFrame: { url: 'hataori-desktop://instance/' }, setWindowOpenHandler() {},
      });
    }
    async loadURL() { loaded = true; calls.push('loaded'); }
    show() { assert.ok(loaded); calls.push('show'); if (displayFailure) throw displayFailure; visible = true; }
    focus() { assert.ok(visible); calls.push('focus'); focused = true; }
  }
  const window = await createWindow({ BrowserWindow: Window, ipcMain: { handle() {}, removeHandler() {} },
    session: { fromPartition() { return session; } } }, { fetch() {}, close() {} }, '/fixture/preload.cjs');
  assert.equal(committed, false, 'loadURL must not pretend React has committed');
  const document = { querySelector(selector) {
    calls.push(selector);
    if (selector === 'textarea:not([readonly])') polls++;
    if (!committed) return null;
    if (selector === 'h1') return heading === null ? null : { textContent: heading };
    if (selector === 'textarea:not([readonly])') return editable ? {} : null;
    if (selector === 'input[type="password"], select') return login ? {} : null;
    throw new Error('Unexpected first-screen read');
  } };
  const evaluate = async code => {
    // Model an allowed delayed first commit, with no change to the deadline.
    if (visible && focused && elapsed >= commitAt) committed = true;
    return vm.runInNewContext(code, { document });
  };
  const pending = firstScreen.runInNewContext({ window, evaluate, assert, setTimeout(resolve, ms) {
    assert.equal(ms, 50); elapsed += ms; resolve();
  } });
  return { pending, calls, state: () => ({ visible, focused, committed, elapsed, polls }) };
}

test('hosted first screen presents its actual window before polling a deferred renderer', async () => {
  const f = await fixture({ commitAt: 100 });
  await f.pending;
  assert.deepEqual(f.calls.slice(0, 3), ['loaded', 'show', 'focus']);
  assert.equal(f.calls[3], 'textarea:not([readonly])');
  assert.deepEqual(f.state(), { visible: true, focused: true, committed: true, elapsed: 100, polls: 3 });
});

test('a missing heading still fails after the unchanged bounded polling budget', async () => {
  const f = await fixture({ commitAt: Infinity });
  await assert.rejects(f.pending, { code: 'ERR_ASSERTION', actual: undefined, expected: prompt });
  assert.equal(f.state().elapsed, 5000);
  assert.equal(f.state().polls, 100);
});

test('a heading without an editable request cannot pass the readiness boundary', async () => {
  const f = await fixture({ editable: false });
  await assert.rejects(f.pending, { code: 'ERR_ASSERTION', actual: false, expected: true });
  assert.equal(f.state().elapsed, 5000);
  assert.equal(f.state().polls, 100);
});

test('an editable request does not excuse a wrong heading or a login form', async () => {
  const missing = await fixture({ heading: null });
  await assert.rejects(missing.pending, { code: 'ERR_ASSERTION', actual: undefined, expected: prompt });
  const wrong = await fixture({ heading: 'Unexpected setup' });
  await assert.rejects(wrong.pending, { code: 'ERR_ASSERTION', actual: 'Unexpected setup', expected: prompt });
  const login = await fixture({ login: true });
  await assert.rejects(login.pending, { code: 'ERR_ASSERTION', actual: true, expected: false });
});

test('a failed display operation is not caught or relabelled as readiness', async () => {
  const displayFailure = new Error('Synthetic display refused');
  const f = await fixture({ displayFailure });
  await assert.rejects(f.pending, error => error === displayFailure);
  assert.equal(f.state().polls, 0);
});
