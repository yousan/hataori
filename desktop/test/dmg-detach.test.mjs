import assert from 'node:assert/strict';
import { test } from 'node:test';
import { mkdtemp, mkdir, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { detach, isMounted } from '../scripts/dmg-detach.mjs';

const busy = Object.assign(new Error('fake detach failure'), { status: 16 });

test('a missing mount point or an ordinary directory is already detached', async t => {
  const root = await mkdtemp(path.join(tmpdir(), 'hataori-dmg-detach-'));
  t.after(() => rm(root, { recursive: true, force: true }));
  const mountpoint = path.join(root, 'mount');
  for (const exists of [false, true]) {
    if (exists) await mkdir(mountpoint);
    let calls = 0;
    await detach(mountpoint, {
      hdiutil: () => { calls++; throw busy; },
      sleep: () => assert.fail('already detached must not retry'),
    });
    assert.equal(calls, 1);
  }
});

test('the recorded busy then missing sequence succeeds when the mount disappears', async () => {
  const calls = [];
  let mounted = true;
  await detach('/fixture/mount', {
    hdiutil: (...args) => { calls.push(args); throw busy; },
    mounted: async () => mounted,
    sleep: async () => { mounted = false; },
  });
  assert.deepEqual(calls, [['detach', '/fixture/mount'], ['detach', '/fixture/mount']]);
});

test('a mount still attached after every retry and force detach fails', async () => {
  const calls = [], delays = [];
  await assert.rejects(detach('/fixture/mount', {
    hdiutil: (...args) => { calls.push(args); throw busy; },
    mounted: async () => true,
    sleep: async ms => { delays.push(ms); },
  }), error => error === busy);
  assert.deepEqual(delays, [1000, 2000, 3000]);
  assert.deepEqual(calls, [
    ...Array.from({ length: 3 }, () => ['detach', '/fixture/mount']),
    ['detach', '-force', '/fixture/mount'],
  ]);
});

test('force detach may report failure after the mount has disappeared', async () => {
  let checks = 0;
  await detach('/fixture/mount', {
    hdiutil: () => { throw busy; },
    mounted: async () => ++checks <= 3,
    sleep: async () => {},
  });
  assert.equal(checks, 4);
});

test('mount inspection distinguishes device IDs and refuses unknown state', async () => {
  assert.equal(await isMounted('/fixture/mount', async name => ({ dev: name === '/fixture' ? 1 : 2 })), true);
  assert.equal(await isMounted('/fixture/mount', async () => ({ dev: 1 })), false);
  const denied = Object.assign(new Error('fake permission failure'), { code: 'EACCES' });
  await assert.rejects(detach('/fixture/mount', {
    hdiutil: () => { throw busy; },
    mounted: mountpoint => isMounted(mountpoint, async () => { throw denied; }),
    sleep: () => assert.fail('unknown state must fail'),
  }), error => error === denied);
});

test('successful detach needs no retry or mount inspection', async () => {
  await detach('/fixture/mount', {
    hdiutil: (...args) => assert.deepEqual(args, ['detach', '/fixture/mount']),
    mounted: () => assert.fail('successful detach needs no inspection'),
    sleep: () => assert.fail('successful detach needs no retry'),
  });
});

test('a non-busy detach failure is immediate even if the mount disappeared', async () => {
  const denied = Object.assign(new Error('permission denied'), { status: 1 });
  let calls = 0;
  await assert.rejects(detach('/fixture/mount', {
    hdiutil: () => { calls++; throw denied; },
    mounted: () => assert.fail('non-busy failure must propagate without inspection'),
    sleep: () => assert.fail('non-busy failure must not retry'),
  }), error => error === denied);
  assert.equal(calls, 1);
});
