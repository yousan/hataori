import assert from 'node:assert/strict';
import { test } from 'node:test';
import { EventEmitter } from 'node:events';
import { installQuitIPC, quitAfterSaving, protectDraftWindow, reloadAfterSaving, checkDraftTransition } from '../src/quit.mjs';
import { origin } from '../src/policy.mjs';
import { DesktopDraftWriter } from '../../web/src/desktop-home.ts';

function fixture(timeout = 1000) {
  const handlers = new Map(), sent = [];
  const contents = Object.assign(new EventEmitter(), { mainFrame: { url: origin + '/' }, isDestroyed: () => false,
    send: (...value) => sent.push(value) });
  const ipc = { handle: (key, fn) => handlers.set(key, fn), removeHandler: key => handlers.delete(key) };
  const gate = installQuitIPC(ipc, contents, timeout);
  const event = { sender: contents, senderFrame: contents.mainFrame };
  return { gate, contents, sent, event, ack: (...args) => handlers.get('hataori:desktop:flushed')(...args) };
}

test('Quit flush saves latest not-yet-enqueued edit after held save, joins helper and then closes', async () => {
  const f = fixture();
  let release, stored, calls = 0;
  const held = new Promise(resolve => { release = resolve; });
  const writer = new DesktopDraftWriter(async request => { if (++calls === 1) await held; stored = request.text; return {}; });
  const draft = { key: 'a'.repeat(32), text: 'A', folder: '', repository: '' };
  const first = writer.save(draft);
  writer.save({ ...draft, text: 'B' });
  // C is the synchronous UI ref, newer than its pending React autosave.
  const latest = { ...draft, text: 'C' };
  let closed = false, quit = false, joined = false;
  let flushing = true, hidden = false, destroyed = false;
  const window = Object.assign(new EventEmitter(), { hide() { hidden = true; } });
  protectDraftWindow(window, () => quit, () => flushing);
  const ending = quitAfterSaving({ flush: () => f.gate.flush(), join: async () => { joined = true; }, check: f.gate.check,
    close: () => { assert.equal(stored, 'C'); assert.equal(joined, true); closed = true; }, quit: () => { quit = true; }, refuse: () => assert.fail('flush refused') });
  const nonce = f.sent[0][1];
  assert.throws(() => f.ack({ sender: f.contents, senderFrame: { url: origin + '/' } }, nonce, true));
  assert.throws(() => f.ack(f.event, 'wrong', true));
  const flushed = writer.save(latest).then(() => f.ack(f.event, nonce, true));
  const closeWindow = () => { let prevented = false; window.emit('close', { preventDefault() { prevented = true; } }); if (!prevented) destroyed = true; };
  closeWindow(); assert.equal(destroyed, false); assert.equal(hidden, false);
  assert.equal(closed, false); release(); await first; await flushed;
  assert.equal(await ending, true); assert.equal(quit, true); assert.equal(stored, 'C');
  flushing = false; closeWindow(); assert.equal(destroyed, true);
  assert.throws(() => f.ack(f.event, nonce, true)); f.gate.dispose();
});

test('failed, timed-out or changed-frame flush keeps the window and draft, without execution replay', async () => {
  for (const failure of ['save', 'timeout', 'navigation']) {
    const f = fixture(10); let closed = false, quit = false, refused = false;
    const text = 'unsaved request retained in renderer';
    const ending = quitAfterSaving({ flush: f.gate.flush, join: async () => {}, check: f.gate.check,
      close: () => { closed = true; }, quit: () => { quit = true; }, refuse: () => { refused = true; f.gate.cancel(); } });
    const nonce = f.sent[0][1];
    if (failure === 'save') f.ack(f.event, nonce, false);
    if (failure === 'navigation') f.contents.emit('did-start-navigation', {}, origin + '/', false, true);
    assert.equal(await ending, false); assert.equal(refused, true); assert.equal(closed, false); assert.equal(quit, false);
    assert.equal(text, 'unsaved request retained in renderer');
    assert.equal(f.sent.some(value => value[0] === 'hataori:desktop:quit-cancelled'), true);
    f.gate.dispose();
  }
});

test('navigation or owned-helper failure after acknowledgement still refuses teardown', async () => {
  for (const failure of ['navigation', 'helper']) {
    const f = fixture(); let closed = false, quit = false, refused = false;
    const ending = quitAfterSaving({ flush: f.gate.flush,
      join: async () => { if (failure === 'helper') throw new Error('joined helper refused'); f.contents.emit('did-start-navigation', {}, origin + '/', false, true); },
      check: f.gate.check, close: () => { closed = true; }, quit: () => { quit = true; }, refuse: () => { refused = true; f.gate.cancel(); } });
    f.ack(f.event, f.sent[0][1], true);
    assert.equal(await ending, false); assert.equal(refused, true); assert.equal(closed, false); assert.equal(quit, false);
    f.gate.dispose();
  }
});

test('Quit waits for accepted folder B and never flushes the earlier folder A', async () => {
  for (const fails of [false, true]) {
    let release, stored, attempts = 0;
    const held = new Promise(resolve => { release = resolve; });
    const writer = new DesktopDraftWriter(async request => { attempts++; await held; if (fails) throw new Error('save refused'); stored = request.folder; return {}; });
    let latest = { key: 'a'.repeat(32), text: 'request', folder: 'a'.repeat(32), repository: '' };
    const action = (async () => {
      latest = { ...latest, folder: 'b'.repeat(32) }; // accept synchronously
      try { await writer.save(latest); } catch { /* UI keeps B and reports failure */ }
    })();
    const flushing = writer.flush(() => latest, action);
    assert.equal(stored, undefined); release();
    if (fails) await assert.rejects(flushing); else { await flushing; assert.equal(stored, 'b'.repeat(32)); }
    assert.equal(latest.folder, 'b'.repeat(32)); assert.equal(attempts, 2);
  }
});

test('Start/update reload saves latest edit and joins before replacing transport; refusal keeps the old frame', async () => {
  for (const fails of [false, true]) {
    const f = fixture();
    let release, stored, joined = false, replaced = false, cancelled = false;
    const held = new Promise(resolve => { release = resolve; });
    const writer = new DesktopDraftWriter(async request => { await held; if (fails) throw new Error('save refused'); stored = request.text; return {}; });
    const draft = { key: 'a'.repeat(32), text: 'A', folder: '', repository: '' };
    const first = writer.save(draft); first.catch(() => {});
    const latest = { ...draft, text: 'B' };
    const reloading = reloadAfterSaving({ flush: f.gate.flush, join: async () => { joined = true; }, check: f.gate.check,
      reload: async () => { assert.equal(stored, 'B'); assert.equal(joined, true); replaced = true; },
      refuse: () => { cancelled = true; f.gate.cancel(); } });
    // The old transport/frame must remain available while the real save is held.
    assert.equal(replaced, false);
    const nonce = f.sent[0][1];
    const ack = writer.flush(() => latest).then(() => f.ack(f.event, nonce, true), () => f.ack(f.event, nonce, false));
    release(); await ack;
    if (fails) { await assert.rejects(reloading); assert.equal(replaced, false); assert.equal(cancelled, true); }
    else { await reloading; assert.equal(replaced, true); assert.equal(cancelled, false); }
    f.gate.dispose();
  }
});

test('replacement document can load its draft before loadURL completes while mutations remain frozen', async () => {
  for (const early of [true, false]) {
    let reloading = true, read = false;
    const load = () => { checkDraftTransition('load', false, reloading); read = true; };
    const reload = async () => {
      if (early) load();
      for (const action of ['new', 'start', 'choose-folder']) assert.throws(() => checkDraftTransition(action, false, reloading));
      checkDraftTransition('save', false, reloading);
    };
    await reloadAfterSaving({ flush: async () => {}, join: async () => {}, check: () => {}, reload, refuse: () => assert.fail('bootstrap refused') });
    reloading = false;
    if (!early) load();
    assert.equal(read, true);
    assert.throws(() => checkDraftTransition('load', true, false));
  }
});

test('Quit after the renderer is gone quits without a refusal; the next document must flush again', async () => {
  for (const frameURL of [origin + '/', '']) {
    const f = fixture(10);
    f.contents.emit('render-process-gone', {}, { reason: 'crashed' });
    f.contents.mainFrame.url = frameURL;
    for (let attempt = 0; attempt < 3; attempt++) {
      let quitApproved = false, appQuit = false, dialogs = 0, closed = false;
      const ended = await quitAfterSaving({ flush: f.gate.flush, join: async () => {}, check: f.gate.check,
        close: () => { closed = true; }, quit: () => { quitApproved = true; appQuit = true; },
        refuse: () => { dialogs++; f.gate.cancel(); } });
      assert.equal(ended, true); assert.equal(closed, true);
      assert.equal(appQuit, true); assert.equal(quitApproved, true); assert.equal(dialogs, 0);
      assert.equal(f.sent.some(value => value[0] === 'hataori:desktop:flush'), false);
      f.gate.cancel(); // macOS may cancel the approved quit; a later Quit starts over
    }
    // Reloading the gone window is not refused, and the replacement document
    // is a live renderer that must acknowledge its own flush again.
    let reloaded = false;
    await reloadAfterSaving({ flush: f.gate.flush, join: async () => {}, check: f.gate.check,
      reload: async () => { f.contents.mainFrame.url = origin + '/'; f.contents.emit('did-start-navigation', {}, origin + '/', false, true); reloaded = true; },
      refuse: () => assert.fail('reload refused') });
    assert.equal(reloaded, true);
    let refused = false;
    const ending = quitAfterSaving({ flush: f.gate.flush, join: async () => {}, check: f.gate.check,
      close: () => {}, quit: () => assert.fail('quit without the new document saving'), refuse: () => { refused = true; f.gate.cancel(); } });
    assert.equal(f.sent.filter(value => value[0] === 'hataori:desktop:flush').length, 1);
    assert.equal(await ending, false); assert.equal(refused, true);
    f.gate.dispose();
  }
});
