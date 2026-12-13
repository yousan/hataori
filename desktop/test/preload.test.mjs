import assert from 'node:assert/strict';
import { test } from 'node:test';
import { EventEmitter } from 'node:events';
import { readFileSync } from 'node:fs';
import { runInNewContext } from 'node:vm';
import { installQuitIPC, quitAfterSaving } from '../src/quit.mjs';
import { origin } from '../src/policy.mjs';

const source = readFileSync(new URL('../src/preload.cjs', import.meta.url), 'utf8');

// Runs the real preload against a fake renderer IPC wired to the real main-side quit gate.
function fixture() {
  const listeners = new Map(), handlers = new Map(), sent = [];
  let exposed;
  const contents = Object.assign(new EventEmitter(), { mainFrame: { url: origin + '/' }, isDestroyed: () => false,
    send: (channel, ...args) => { sent.push([channel, ...args]); listeners.get(channel)?.({}, ...args); } });
  const event = { sender: contents, senderFrame: contents.mainFrame };
  const ipcRenderer = {
    on: (channel, fn) => listeners.set(channel, fn),
    invoke: async (channel, ...args) => handlers.get(channel)(event, ...args),
  };
  const electron = { ipcRenderer, contextBridge: { exposeInMainWorld: (_key, api) => { exposed = api; } } };
  runInNewContext(source, { require: name => { assert.equal(name, 'electron'); return electron; } });
  const gate = installQuitIPC({ handle: (key, fn) => handlers.set(key, fn), removeHandler: key => handlers.delete(key) }, contents, 1000);
  const quit = () => {
    const result = { closed: false, quit: false, refused: false };
    result.ending = quitAfterSaving({ flush: gate.flush, join: async () => {}, check: gate.check,
      close: () => { result.closed = true; }, quit: () => { result.quit = true; }, refuse: () => { result.refused = true; gate.cancel(); } });
    return result;
  };
  return { native: exposed, gate, sent, quit };
}

test('Quit proceeds when the page never registered a quit handler', async () => {
  const f = fixture();
  const q = f.quit();
  assert.equal(await q.ending, true);
  assert.equal(q.refused, false); assert.equal(q.closed, true); assert.equal(q.quit, true);
  assert.equal(f.sent.some(value => value[0] === 'hataori:desktop:quit-cancelled'), false);
  f.gate.dispose();
});

test('Quit proceeds after a registered handler was unregistered', async () => {
  const f = fixture();
  f.native.onQuit(async () => assert.fail('unregistered handler called'))();
  const q = f.quit();
  assert.equal(await q.ending, true); assert.equal(q.quit, true);
  f.gate.dispose();
});

test('Quit waits for a registered handler and proceeds once it saved', async () => {
  const f = fixture();
  const phases = [];
  f.native.onQuit(async phase => { phases.push(phase); });
  const q = f.quit();
  assert.equal(await q.ending, true); assert.equal(q.quit, true);
  assert.deepEqual(phases, ['flush']);
  f.gate.dispose();
});

test('Quit is refused and the draft kept when a registered handler fails', async () => {
  const f = fixture();
  const phases = [];
  f.native.onQuit(async phase => { phases.push(phase); if (phase === 'flush') throw new Error('save refused'); });
  const q = f.quit();
  assert.equal(await q.ending, false);
  assert.equal(q.refused, true); assert.equal(q.closed, false); assert.equal(q.quit, false);
  assert.deepEqual(phases, ['flush', 'cancel']);
  f.gate.dispose();
});
