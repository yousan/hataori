import assert from 'node:assert/strict';
import { test } from 'node:test';
import { desktopAction } from '../src/policy.mjs';
import { openTaskFolder } from '../src/folder.mjs';
import { checkDraftTransition } from '../src/quit.mjs';

const dir = async () => ({ isDirectory: () => true, isSymbolicLink: () => false });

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
  const reply = await openTaskFolder(7, async thread => { assert.equal(thread, 7); return { path: '/synthetic/workspace', draft: {} }; }, async path => { opened.push(path); return ''; }, dir);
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
  await assert.rejects(openTaskFolder(7, async () => ({ path: '/synthetic/workspace' }), async () => 'failed', dir));
});

test('a path that is not a plain directory when it is opened is refused', async () => {
  const never = async () => { throw new Error('must not open'); };
  const ask = (path, stat) => openTaskFolder(7, async () => ({ path }), never, stat);
  await assert.rejects(ask('/synthetic/workspace', async () => ({ isDirectory: () => false, isSymbolicLink: () => false }))); // swapped for a file
  await assert.rejects(ask('/synthetic/workspace', async () => ({ isDirectory: () => true, isSymbolicLink: () => true }))); // swapped for a link
  await assert.rejects(ask('/synthetic/workspace', async () => { throw new Error('gone'); })); // removed
  for (const name of ['Tool.app', 'run.command', 'x.WORKFLOW']) await assert.rejects(ask(`/synthetic/${name}`, dir)); // a launchable bundle
});
