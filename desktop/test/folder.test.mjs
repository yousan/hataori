import assert from 'node:assert/strict';
import { test } from 'node:test';
import { EventEmitter } from 'node:events';
import { installIPC } from '../src/ipc.mjs';
import { origin } from '../src/policy.mjs';
import { desktopAction } from '../src/policy.mjs';
import { openTaskFolder } from '../src/folder.mjs';
import { checkDraftTransition } from '../src/quit.mjs';

const dir = async () => ({ dev: 1n, ino: 2n, isDirectory: () => true, isSymbolicLink: () => false });

test('the renderer can ask to open a folder only by task number', () => {
  assert.deepEqual(desktopAction({ action: 'open-folder', thread: 7 }), { action: 'open-folder', thread: 7 });
  for (const value of [
    { action: 'open-folder' }, { action: 'open-folder', thread: '7' }, { action: 'open-folder', thread: 0 },
    { action: 'open-folder', thread: 1.5 }, { action: 'open-folder', thread: -1 }, { action: 'open-folder', thread: 2 ** 60 },
    { action: 'open-folder', thread: 7, path: '/Users/someone/private' }, { action: 'open-folder', thread: 7, folder: '0'.repeat(32) },
    { action: 'open', thread: 7 }, { action: 'open-folder', thread: null },
  ]) assert.throws(() => desktopAction(value), JSON.stringify(value));
  assert.throws(() => checkDraftTransition('open-folder', true, false)); // not while the window is saving to quit
  assert.throws(() => checkDraftTransition('open-folder', false, true)); // nor while it reloads
});

test('the main process opens what the helper resolved for the task, and returns no path', async () => {
  const opened = [];
  const reply = await openTaskFolder(7, async thread => { assert.equal(thread, 7); return { device: '1', inode: '2', path: '/synthetic/workspace', draft: {} }; }, async path => { opened.push(path); return ''; }, () => true, dir);
  assert.deepEqual(reply, { opened: true });
  assert.deepEqual(opened, ['/synthetic/workspace']);
});

test('an unknown, unbound or unopenable folder is refused and nothing else is opened', async () => {
  const never = async () => { throw new Error('must not open'); };
  for (const bad of [undefined, null, {}, { path: '' }, { path: 'relative/path' }, { path: 7 }, { path: '/a\0b' }, 'path']) {
    await assert.rejects(openTaskFolder(7, async () => bad, never));
  }
  await assert.rejects(openTaskFolder(7, async () => { throw new Error('refused'); }, never));
  for (const thread of [0, -1, 1.5, '7', undefined]) await assert.rejects(openTaskFolder(thread, never, never));
  await assert.rejects(openTaskFolder(7, async () => ({ device: '1', inode: '2', path: '/synthetic/workspace' }), async () => 'failed', () => true, dir));
});

test('a path that is not a plain directory when it is opened is refused', async () => {
  const never = async () => { throw new Error('must not open'); };
  const ask = (path, stat) => openTaskFolder(7, async () => ({ path, device: '1', inode: '2' }), never, () => true, stat);
  await assert.rejects(ask('/synthetic/workspace', async () => ({ dev: 1n, ino: 2n, isDirectory: () => false, isSymbolicLink: () => false }))); // swapped for a file
  await assert.rejects(ask('/synthetic/workspace', async () => ({ dev: 1n, ino: 2n, isDirectory: () => true, isSymbolicLink: () => true }))); // swapped for a link
  await assert.rejects(ask('/synthetic/workspace', async () => { throw new Error('gone'); })); // removed
  for (const name of ['Tool.app', 'run.command', 'x.WORKFLOW']) await assert.rejects(ask(`/synthetic/${name}`, dir)); // a launchable bundle
});


test('folder opening requires a live IPC generation after helper and directory checks', async () => {
  for (const stage of ['helper', 'directory']) {
    for (const changed of ['navigation', 'frame', 'crash', 'dispose']) {
      const handlers = new Map();
      const contents = Object.assign(new EventEmitter(), { mainFrame: { url: origin + '/' }, isDestroyed: () => false });
      const event = { sender: contents, senderFrame: contents.mainFrame };
      let resume, opened = 0;
      const gate = new Promise(resolve => { resume = resolve; });
      const dispose = installIPC({ handle: (key, fn) => handlers.set(key, fn), removeHandler: key => handlers.delete(key) }, contents, {
        desktop: (_value, { valid }) => openTaskFolder(7, async () => {
          if (stage === 'helper') await gate;
          return { device: '1', inode: '2', path: '/synthetic/workspace' };
        }, async () => { opened++; return ''; }, valid, async () => {
          if (stage === 'directory') await gate;
          return dir();
        }),
      });
      const pending = handlers.get('hataori:desktop:request')(event, { action: 'open-folder', thread: 7 });
      if (stage === 'directory') await new Promise(resolve => setImmediate(resolve));
      if (changed === 'navigation') contents.emit('did-start-navigation', {}, origin + '/', false, true);
      if (changed === 'frame') contents.mainFrame = { url: origin + '/' };
      if (changed === 'crash') contents.emit('render-process-gone');
      if (changed === 'dispose') dispose();
      resume();
      await assert.rejects(pending, /frame changed/u, stage + ': ' + changed);
      assert.equal(opened, 0, stage + ': ' + changed);
      dispose();
    }
  }
});


test('a different directory or imprecise helper identity cannot be opened', async () => {
  let opened = 0;
  const open = async () => { opened++; return ''; };
  for (const identity of [{}, { device: 1, inode: 2 }, { device: '1', inode: '3' }, { device: '2', inode: '2' }, { device: '01', inode: '2' }, { device: '-1', inode: '2' }, { device: '18446744073709551616', inode: '2' }]) {
    await assert.rejects(openTaskFolder(7, async () => ({ path: '/synthetic/workspace', ...identity }), open, () => true, dir));
  }
  const large = { device: '18446744073709551615', inode: '9007199254740993' };
  await openTaskFolder(7, async () => ({ path: '/synthetic/workspace', ...large }), open, () => true, async (_path, options) => {
    assert.deepEqual(options, { bigint: true });
    return { ...await dir(), dev: BigInt.asIntN(64, BigInt(large.device)), ino: BigInt.asIntN(64, BigInt(large.inode)) };
  });
  assert.equal(opened, 1, 'only an exact full-width identity may open');
});
