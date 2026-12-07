import assert from 'node:assert/strict';
import { test } from 'node:test';
import { mkdtemp, mkdir, readFile, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { attachedDevice, detach, isAttached } from '../scripts/dmg-detach.mjs';

const busy = Object.assign(new Error('fake detach failure'), { status: 16 });
const captured = JSON.parse(await readFile(new URL('testdata/detach-eject-busy.json', import.meta.url), 'utf8'));
const device = attachedDevice(captured.attach.stdout, captured.mountpoint);

test('the captured attach output names the whole disk holding the mount point', () => {
  assert.equal(device, '/dev/disk2');
  assert.throws(() => attachedDevice(captured.attach.stdout, '/fixture/other'), /did not report one device/u);
  assert.throws(() => attachedDevice('', captured.mountpoint), /did not report one device/u);
  const twice = captured.attach.stdout + captured.attach.stdout.replaceAll('disk2', 'disk3');
  assert.throws(() => attachedDevice(twice, captured.mountpoint), /did not report one device/u);
});

test('an unmounted volume whose image failed to eject is not detached', async t => {
  // The captured failure: the volume is unmounted, so the mount point is an
  // ordinary directory, but the image's device is still attached.
  const root = await mkdtemp(path.join(tmpdir(), 'hataori-dmg-detach-'));
  t.after(() => rm(root, { recursive: true, force: true }));
  const mountpoint = path.join(root, 'mount');
  await mkdir(mountpoint);
  const ejectBusy = Object.assign(new Error('hdiutil detach failed (16)'), captured.detach);
  const calls = [], delays = [];
  await assert.rejects(detach(mountpoint, {
    device,
    hdiutil: (...args) => { calls.push(args); throw ejectBusy; },
    attached: async name => { assert.equal(name, device); return true; },
    sleep: async ms => { delays.push(ms); },
    log: () => {},
  }), error => error === ejectBusy);
  assert.deepEqual(calls, [
    ['detach', mountpoint],
    ['detach', device],
    ['detach', device],
    ['detach', '-force', device],
  ]);
  assert.deepEqual(delays, [1000, 2000, 3000]);
});

test('a busy detach succeeds once the attached device is gone', async () => {
  const calls = [];
  let attached = true;
  await detach('/fixture/mount', {
    device,
    hdiutil: (...args) => { calls.push(args); throw busy; },
    attached: async () => attached,
    sleep: async () => { attached = false; },
    log: () => {},
  });
  assert.deepEqual(calls, [['detach', '/fixture/mount'], ['detach', device]]);
});

test('a retry by device that succeeds ends the detach', async () => {
  const calls = [];
  await detach('/fixture/mount', {
    device,
    hdiutil: (...args) => { calls.push(args); if (calls.length === 1) throw busy; },
    attached: async () => true,
    sleep: async () => {},
    log: () => {},
  });
  assert.deepEqual(calls, [['detach', '/fixture/mount'], ['detach', device]]);
});

test('force detach may report failure after the device has gone', async () => {
  let checks = 0;
  await detach('/fixture/mount', {
    device,
    hdiutil: () => { throw busy; },
    attached: async () => ++checks <= 3,
    sleep: async () => {},
    log: () => {},
  });
  assert.equal(checks, 4);
});

test('device inspection refuses unknown state', async () => {
  assert.equal(await isAttached(device, async () => ({})), true);
  assert.equal(await isAttached(device, async () => { throw Object.assign(new Error('gone'), { code: 'ENOENT' }); }), false);
  const denied = Object.assign(new Error('fake permission failure'), { code: 'EACCES' });
  await assert.rejects(detach('/fixture/mount', {
    device,
    hdiutil: () => { throw busy; },
    attached: name => isAttached(name, async () => { throw denied; }),
    sleep: () => assert.fail('unknown state must fail'),
  }), error => error === denied);
});

test('detach refuses to run without the attached whole-disk device', async () => {
  for (const missing of [undefined, '', '/dev/disk2s1', 'disk2', '/fixture/mount']) {
    await assert.rejects(detach('/fixture/mount', {
      device: missing,
      hdiutil: () => assert.fail('detach must not run without a device'),
    }), /whole-disk device/u);
  }
});

test('successful detach needs no retry or device inspection', async () => {
  await detach('/fixture/mount', {
    device,
    hdiutil: (...args) => assert.deepEqual(args, ['detach', '/fixture/mount']),
    attached: () => assert.fail('successful detach needs no inspection'),
    sleep: () => assert.fail('successful detach needs no retry'),
  });
});

test('a non-busy detach failure is immediate even if the device has gone', async () => {
  const denied = Object.assign(new Error('permission denied'), { status: 1 });
  let calls = 0;
  await assert.rejects(detach('/fixture/mount', {
    device,
    hdiutil: () => { calls++; throw denied; },
    attached: () => assert.fail('non-busy failure must propagate without inspection'),
    sleep: () => assert.fail('non-busy failure must not retry'),
  }), error => error === denied);
  assert.equal(calls, 1);
});
