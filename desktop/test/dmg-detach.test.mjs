import assert from 'node:assert/strict';
import { test } from 'node:test';
import { mkdtemp, mkdir, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { detach, isMounted } from '../scripts/dmg-detach.mjs';

const busy = Object.assign(new Error('fake detach failure'), { status: 16 });
const captured = JSON.parse(await readFile(new URL('testdata/detach-busy-missing.json', import.meta.url), 'utf8'));
const [recordedBusy, missing] = captured.failures.map(fields => Object.assign(new Error('recorded detach failure'), fields));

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
    hdiutil: (...args) => { calls.push(args); throw calls.length === 1 ? recordedBusy : missing; },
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
  const calls = [];
  await detach('/fixture/mount', {
    hdiutil: (...args) => { calls.push(args); throw calls.length === 4 ? missing : recordedBusy; },
    mounted: async () => ++checks <= 3,
    sleep: async () => {},
  });
  assert.equal(checks, 4);
  assert.deepEqual(calls[3], ['detach', '-force', '/fixture/mount']);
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

test('any detach failure succeeds when the mount has disappeared', async () => {
  const failures = [missing, Object.assign(new Error('permission denied'), { status: 1 }),
    Object.assign(new Error('spawn failed'), { code: 'ENOENT' })];
  for (const failure of failures) {
    let calls = 0, checks = 0;
    await detach('/fixture/mount', {
      hdiutil: () => { calls++; throw failure; },
      mounted: async () => { checks++; return false; },
      sleep: () => assert.fail('already detached must not retry'),
    });
    assert.equal(calls, 1);
    assert.equal(checks, 1);
  }
});

test('a non-busy detach failure is immediate while the mount remains', async () => {
  const denied = Object.assign(new Error('permission denied'), { status: 1 });
  let calls = 0, checks = 0;
  await assert.rejects(detach('/fixture/mount', {
    hdiutil: () => { calls++; throw denied; },
    mounted: async () => { checks++; return true; },
    sleep: () => assert.fail('non-busy failure must not retry'),
  }), error => error === denied);
  assert.equal(calls, 1);
  assert.equal(checks, 1);
});

test('a non-busy forced detach failure propagates while the mount remains', async () => {
  let calls = 0, checks = 0;
  await assert.rejects(detach('/fixture/mount', {
    hdiutil: (...args) => {
      calls++;
      if (calls === 4) assert.deepEqual(args, ['detach', '-force', '/fixture/mount']);
      throw calls === 4 ? missing : recordedBusy;
    },
    mounted: async () => { checks++; return true; },
    sleep: async () => {},
    log: () => {},
  }), error => error === missing);
  assert.equal(calls, 4);
  assert.equal(checks, 4);
});
